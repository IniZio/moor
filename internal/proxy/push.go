package proxy

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/elazarl/goproxy"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"

	"github.com/IniZio/moor/internal/domain"
)

// receivePack ends the path of a push over git's smart HTTP.
const receivePack = "/git-receive-pack"

// maxCommands caps the command section the proxy holds while it reads it. The pack after it is never held.
const maxCommands = 1 << 20

// The refusals of the push guard, which no rule can allow.
const (
	pushDefault = "pushing to the default branch is not allowed from a task"
	pushUnread  = pushDefault + ": the default branch could not be read, so main and master are refused"
	pushDelete  = "deleting a branch is not allowed from a task"
	pushTag     = "pushing tags is not allowed from a task"
	pushOther   = "another ref of this push is not allowed from a task"
	pushGarbled = "a push whose commands cannot be read is not allowed from a task"
)

const maxShownBranch = 100

// refused is why a command may not go: the deny reason it is reported with, and the text git prints.
type refused struct {
	reason domain.DenyReason
	detail string
}

var errNoFlush = errors.New("the command list has no flush")

// reportStatusV2 is the report-status git asks for when the server offers it. Its rejected lines read the same.
const reportStatusV2 = capability.Capability("report-status-v2")

// guardPush reads the commands of a push and refuses it when one of them is off limits. A push that passes goes
// on with the commands as read and the rest of its body streamed untouched, and gives them, none for git's probe.
func (p *Proxy) guardPush(r *http.Request, pol *domain.Policy, host string, port int, path string, v verdict) (*http.Response, *packp.ReferenceUpdateRequest) {
	rule := *v.pass
	refuse := func(list ...refused) {
		for _, f := range list {
			go p.report(host, port, domain.Method(r.Method), path, verdict{reason: f.reason, detail: f.detail, rule: rule.Name})
		}
	}
	garbled := refused{domain.DenyPush, pushGarbled}
	body, err := plainBody(r)
	if err != nil {
		refuse(garbled)
		return deny(r, r.Method, host, port, verdict{reason: garbled.reason, detail: garbled.detail}), nil
	}
	section, req, err := readCommands(body)
	if err != nil {
		refuse(garbled)
		return deny(r, r.Method, host, port, verdict{reason: garbled.reason, detail: garbled.detail}), nil
	}
	if req == nil {
		r.Body = io.NopCloser(bytes.NewReader(section))
		r.ContentLength = int64(len(section))
		return nil, nil
	}
	body, statuses, list := p.judgeCommands(r, pol, v, path, req, body)
	if len(list) > 0 {
		refuse(list...)
		return pushRefused(r, req, statuses, list, host, port), nil
	}
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(section), body), r.Body}
	return nil, req
}

// judgeCommands judges the commands of a push: the status line of each and the refusals, none when the push may go.
// The body goes back as it is left, for a judgement that read from it.
func (p *Proxy) judgeCommands(r *http.Request, pol *domain.Policy, v verdict, path string, req *packp.ReferenceUpdateRequest, body io.Reader) (io.Reader, []string, []refused) {
	defaultBranch := defaultBranchOf(pol, path)
	grant, granted := grantedDefault(pol, path)
	statuses, list := ungranted(req.Commands, pol, pushed("POST", path))
	if len(list) == 0 {
		statuses, list = judgePush(req.Commands, pol, defaultBranch, grant, granted)
	}
	ruled := ruledCommands(req.Commands, defaultBranch, grant, granted)
	if len(list) > 0 || len(ruled) == 0 {
		return body, statuses, list
	}
	body, f, at, no := p.judgeRuled(r, p.authorizer(pol, *v.pass, v.bound), grant, ruled, body)
	if no {
		return body, otherwise(len(req.Commands), at, f.detail), []refused{f}
	}
	return body, statuses, list
}

// plainBody is the request's body with any gzip undone. The request then goes on without the encoding.
func plainBody(r *http.Request) (io.Reader, error) {
	if r.Body == nil {
		return bytes.NewReader(nil), nil
	}
	if !strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		return r.Body, nil
	}
	z, err := gzip.NewReader(r.Body)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	r.Header.Del("Content-Encoding")
	r.Header.Del("Content-Length")
	r.ContentLength = -1
	return z, nil
}

// readCommands reads the pkt-lines of the command section, up to and with its flush, and decodes them with
// go-git. A lone flush with nothing after it is git's probe before a large push: it gives no request.
func readCommands(body io.Reader) ([]byte, *packp.ReferenceUpdateRequest, error) {
	var section bytes.Buffer
	s := pktline.NewScanner(io.TeeReader(io.LimitReader(body, maxCommands), &section))
	flushed, lines := false, 0
	for !flushed && s.Scan() {
		flushed, lines = len(s.Bytes()) == 0, lines+1
	}
	if !flushed {
		return nil, nil, errors.Join(errNoFlush, s.Err())
	}
	if lines == 1 {
		if n, _ := body.Read(make([]byte, 1)); n != 0 {
			return nil, nil, errors.New("a probe has nothing after its flush")
		}
		return section.Bytes(), nil, nil
	}
	req := packp.NewReferenceUpdateRequest()
	if err := req.Decode(bytes.NewReader(section.Bytes())); err != nil {
		return nil, nil, fmt.Errorf("decode the commands: %w", err)
	}
	return section.Bytes(), req, nil
}

// judgePush gives the status git prints for each command, empty when it may go, and the distinct refusals in
// order. When any command is refused the whole push is, so the others say so.
func judgePush(cmds []*packp.Command, pol *domain.Policy, defaultBranch string, grant domain.DefaultPush, granted bool) ([]string, []refused) {
	statuses := make([]string, len(cmds))
	var list []refused
	for i, c := range cmds {
		f, no := refusal(c, pol, defaultBranch, grant, granted)
		statuses[i] = f.detail
		if no && !slices.Contains(list, f) {
			list = append(list, f)
		}
	}
	if len(list) > 0 {
		for i := range statuses {
			if statuses[i] == "" {
				statuses[i] = pushOther
			}
		}
	}
	return statuses, list
}

// ungranted refuses each command of a push to repo, owner/name, when the task's grants name it and give no push there.
func ungranted(cmds []*packp.Command, pol *domain.Policy, repo string) ([]string, []refused) {
	if repo == "" || pol.PushGranted(repo) {
		return nil, nil
	}
	statuses := make([]string, len(cmds))
	var list []refused
	for i, c := range cmds {
		f := refused{domain.DenyPush, fmt.Sprintf("pushing to %s is not allowed: this task's GitHub access on %s has no push, so add push under permissions.forge for %s", shown(c.Name.Short()), shown(repo), shown(repo))}
		statuses[i] = f.detail
		if !slices.Contains(list, f) {
			list = append(list, f)
		}
	}
	return statuses, list
}

// defaultBranchOf is the default branch of the repository path pushes to: a push target's own, else the task's.
func defaultBranchOf(pol *domain.Policy, path string) string {
	if t, ok := pol.Pushable(pushed("POST", path)); ok {
		return t.DefaultBranch
	}
	return pol.DefaultBranch
}

// refusal says why one command may not go, and false when it may, with defaultBranch as the pushed repository's. An
// update of a branch that a rule of grant names goes on to checkRuled. Ref names compare without case, as some forges
// fold it.
func refusal(c *packp.Command, pol *domain.Policy, defaultBranch string, grant domain.DefaultPush, granted bool) (refused, bool) {
	_, named := scopeOf(c, defaultBranch, grant, granted)
	switch {
	case c.Name.IsTag():
		return refused{domain.DenyPush, pushTag}, true
	case c.Name.IsBranch() && c.Action() == packp.Delete:
		return refused{domain.DenyPush, pushDelete}, true
	case named && !toDefault(c, defaultBranch) && protectedAt(pol, c.Name.Short()) >= 0:
		branch := c.Name.Short()
		return refused{domain.DenyProtected, protectedMessage(branch, pol.ProtectedBranches[protectedAt(pol, branch)])}, true
	case named && c.Action() == packp.Update:
		return refused{}, false
	case toDefault(c, defaultBranch):
		return refused{domain.DenyPush, pushDefault}, true
	case named:
		return refused{domain.DenyPush, fmt.Sprintf("pushing to %s is allowed by this task's push rule on %s only as an update of a branch that exists", shown(c.Name.Short()), grant.Repo.Path)}, true
	case granted && grant.Only:
		return refused{domain.DenyPush, fmt.Sprintf("pushing to %s is not allowed: this task's push rules on %s allow only %s, so add the branch under push in permissions.forge for %s", shown(c.Name.Short()), grant.Repo.Path, shown(strings.Join(grant.Names(), ", ")), grant.Repo.Path)}, true
	case defaultBranch == "" && (strings.EqualFold(c.Name.String(), "refs/heads/main") || strings.EqualFold(c.Name.String(), "refs/heads/master")):
		return refused{domain.DenyPush, pushUnread}, true
	case c.Name.IsBranch():
		branch := c.Name.Short()
		if i := protectedAt(pol, branch); i >= 0 {
			return refused{domain.DenyProtected, protectedMessage(branch, pol.ProtectedBranches[i])}, true
		}
	}
	return refused{}, false
}

// toDefault is true for a command on defaultBranch, the pushed repository's default branch when it could be read.
func toDefault(c *packp.Command, defaultBranch string) bool {
	return defaultBranch != "" && strings.EqualFold(c.Name.String(), plumbing.NewBranchReferenceName(defaultBranch).String())
}

// protectedAt is the index of the first pattern of the settings' protected_branches that branch matches, or -1.
func protectedAt(pol *domain.Policy, branch string) int {
	return slices.IndexFunc(pol.ProtectedBranches, func(p domain.BranchPattern) bool { return branchMatches(p, branch) })
}

// protectedMessage names the branch and the pattern.
func protectedMessage(branch string, pattern domain.BranchPattern) string {
	return fmt.Sprintf("pushing to %s is not allowed from a task: it matches %q in protected_branches of the settings", shown(branch), pattern)
}

// shown is the task's own text as a refusal quotes it: cut short, control characters as ?.
func shown(s string) string {
	out := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s))
	if len(out) > maxShownBranch {
		out = append(out[:maxShownBranch], '…')
	}
	return string(out)
}

// pushRefused answers the way git's receive-pack does, a report-status with each ref rejected for its reason, so
// git prints the reason beside the ref. A push that asked for no report-status gets the plain 403.
func pushRefused(r *http.Request, req *packp.ReferenceUpdateRequest, statuses []string, list []refused, host string, port int) *http.Response {
	if !req.Capabilities.Supports(capability.ReportStatus) && !req.Capabilities.Supports(reportStatusV2) {
		details := make([]string, len(list))
		for i, f := range list {
			details[i] = f.detail
		}
		return deny(r, r.Method, host, port, verdict{reason: list[0].reason, detail: strings.Join(details, "; ")})
	}
	rs := packp.NewReportStatus()
	rs.UnpackStatus = "ok"
	for i, c := range req.Commands {
		rs.CommandStatuses = append(rs.CommandStatuses, &packp.CommandStatus{ReferenceName: c.Name, Status: statuses[i]})
	}
	var out bytes.Buffer
	var w io.Writer = &out
	band := bandOf(req.Capabilities)
	if band != 0 {
		w = sideband.NewMuxer(band, &out)
	}
	// Writes to a bytes.Buffer do not fail, and the statuses are short pkt-lines.
	_ = rs.Encode(w)
	if band != 0 {
		_ = pktline.NewEncoder(&out).Flush()
	}
	resp := goproxy.NewResponse(r, "application/x-git-receive-pack-result", http.StatusOK, out.String())
	resp.Header.Set("X-Deny-Reason", string(list[0].reason))
	return resp
}

// bandOf is the side-band the push asked its report in, or 0 for none.
func bandOf(caps *capability.List) sideband.Type {
	switch {
	case caps.Supports(capability.Sideband64k):
		return sideband.Sideband64k
	case caps.Supports(capability.Sideband):
		return sideband.Sideband
	}
	return 0
}
