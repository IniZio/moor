package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/elazarl/goproxy"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// maxAnswer caps the answer kept to read an output from. A longer one reaches the client whole and records nothing.
const maxAnswer = 256 << 10

// reading reads the outputs a write made from the forge's answer to it.
type reading func(answer []byte) []domain.OutputData

// watch has the outputs of a write read from the forge's answer and reported, once the client has read the answer.
// Only an accepted write, a 2xx with a body the proxy can read as sent, can have made something.
func (p *Proxy) watch(ctx *goproxy.ProxyCtx, read reading) {
	next := ctx.RoundTripper
	ctx.RoundTripper = goproxy.RoundTripperFunc(func(r *http.Request, c *goproxy.ProxyCtx) (*http.Response, error) {
		resp, err := next.RoundTrip(r, c)
		if err != nil || resp.StatusCode/100 != 2 || resp.Header.Get("Content-Encoding") != "" {
			return resp, err //nolint:wrapcheck // the round trip's own answer, which goproxy handles as before
		}
		resp.Body = &capture{ReadCloser: resp.Body, done: func(answer []byte) {
			for _, d := range read(answer) {
				go p.reportOutput(d)
			}
		}}
		return resp, nil
	})
}

func (p *Proxy) watchIf(ctx *goproxy.ProxyCtx, read reading) {
	if read != nil {
		p.watch(ctx, read)
	}
}

// capture keeps up to maxAnswer bytes of a body as the client reads it, and hands them on at its end.
type capture struct {
	io.ReadCloser
	buf  bytes.Buffer
	over bool
	once sync.Once
	done func([]byte)
}

func (c *capture) Read(b []byte) (int, error) {
	n, err := c.ReadCloser.Read(b)
	if !c.over && c.buf.Len()+n > maxAnswer {
		c.over, c.buf = true, bytes.Buffer{}
	} else if !c.over {
		c.buf.Write(b[:n])
	}
	if errors.Is(err, io.EOF) {
		c.finish()
	}
	return n, err //nolint:wrapcheck // the body's own error, as the client would read it
}

func (c *capture) Close() error {
	err := c.ReadCloser.Close()
	c.finish()
	return err //nolint:wrapcheck // the body's own error, as the client would read it
}

func (c *capture) finish() {
	c.once.Do(func() {
		if !c.over {
			c.done(c.buf.Bytes())
		}
	})
}

func (p *Proxy) reportOutput(d domain.OutputData) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	in := wire.OutputReport{Kind: string(d.Kind), URL: d.URL, Title: d.Title, Draft: d.Draft}
	if err := p.call(ctx, http.MethodPost, "/internal/tasks/"+url.PathEscape(p.cfg.Task)+"/outputs", in, nil); err != nil {
		p.cfg.Log.Warn("report output", "url", d.URL, "err", err)
	}
}

// remember keeps a pull request the task made under its node id and its address, so a later answer that names it by
// either can mark it ready or draft again.
func (p *Proxy) remember(id string, d domain.OutputData) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.made[d.URL] = d
	if id != "" {
		p.made[id] = d
	}
}

func (p *Proxy) madeBy(key string) (domain.OutputData, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, ok := p.made[key]
	return d, ok
}

// redrafted is the pull request the task made, named by id or address, with its draft flag as the answer says.
func (p *Proxy) redrafted(id, address string, draft bool) []domain.OutputData {
	d, ok := p.madeBy(id)
	if !ok {
		d, ok = p.madeBy(address)
	}
	if !ok {
		return nil
	}
	d.Draft = draft
	p.remember(id, d)
	return []domain.OutputData{d}
}

// restReading reads GitHub's REST answers to the writes that make an output. A pull request edit counts only for one
// the task made, as when it marks its own draft ready.
func (p *Proxy) restReading(method, path string) reading {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "repos" {
		return nil
	}
	tail := strings.Join(append([]string{method}, parts[3:]...), " ")
	switch {
	case tail == "POST pulls":
		return p.restPull(false)
	case method == http.MethodPatch && len(parts) == 5 && parts[3] == "pulls":
		return p.restPull(true)
	case tail == "POST issues":
		return restOne(domain.OutputIssue)
	case method == http.MethodPost && len(parts) == 6 && parts[3] == "issues" && parts[5] == "comments":
		return restOne(domain.OutputComment)
	}
	return nil
}

type restAnswer struct {
	HTMLURL string `json:"html_url"`
	NodeID  string `json:"node_id"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Draft   bool   `json:"draft"`
}

func (p *Proxy) restPull(edit bool) reading {
	return func(answer []byte) []domain.OutputData {
		var a restAnswer
		if json.Unmarshal(answer, &a) != nil || a.HTMLURL == "" {
			return nil
		}
		if edit {
			return p.redrafted(a.NodeID, a.HTMLURL, a.Draft)
		}
		d := domain.OutputData{Kind: domain.OutputPullRequest, URL: a.HTMLURL, Title: a.Title, Draft: a.Draft}
		p.remember(a.NodeID, d)
		return []domain.OutputData{d}
	}
}

func restOne(kind domain.OutputKind) reading {
	return func(answer []byte) []domain.OutputData {
		var a restAnswer
		if json.Unmarshal(answer, &a) != nil || a.HTMLURL == "" {
			return nil
		}
		title := a.Title
		if kind == domain.OutputComment {
			title = firstLine(a.Body)
		}
		return []domain.OutputData{{Kind: kind, URL: a.HTMLURL, Title: title}}
	}
}

// firstLine is a comment's label: its first line that has text, cut short.
func firstLine(body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if r := []rune(line); len(r) > 80 {
				return string(r[:79]) + "…"
			}
			return line
		}
	}
	return ""
}

// branchesPushed reads the branches push made, none for no push or one the Try's shadow took, whose branches have
// no page to link.
func branchesPushed(r *http.Request, push *packp.ReferenceUpdateRequest, shadow bool) reading {
	if push == nil || shadow {
		return nil
	}
	return pushReading(r, bandOf(push.Capabilities))
}

// pushReading reads git's report-status, from inside the side-band when the push asked for one, and gives each branch
// the forge took as an output that links the branch's page on the forge.
func pushReading(r *http.Request, band sideband.Type) reading {
	repo := strings.TrimSuffix(strings.TrimSuffix(r.URL.EscapedPath(), receivePack), ".git")
	base := r.URL.Scheme + "://" + r.URL.Host + repo + "/tree/"
	return func(answer []byte) []domain.OutputData {
		var in io.Reader = bytes.NewReader(answer)
		if band != 0 {
			in = sideband.NewDemuxer(band, in)
		}
		rs := packp.NewReportStatus()
		if rs.Decode(in) != nil || rs.UnpackStatus != "ok" {
			return nil
		}
		return takenBranches(rs.CommandStatuses, base)
	}
}

func takenBranches(list []*packp.CommandStatus, base string) []domain.OutputData {
	var out []domain.OutputData
	for _, s := range list {
		if s.Status == "ok" && s.ReferenceName.IsBranch() {
			branch := s.ReferenceName.Short()
			out = append(out, domain.OutputData{Kind: domain.OutputBranchPush, URL: base + escapeSegments(branch), Title: branch})
		}
	}
	return out
}

func escapeSegments(path string) string {
	parts := strings.Split(path, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
