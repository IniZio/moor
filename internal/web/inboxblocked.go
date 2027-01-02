package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// blockedChoice is one Allow choice of a blocked card. Says, on a host's row only, is what it grants there and for whom.
type blockedChoice struct {
	Action, Label, Says string
	Primary             bool
}

// blockedRow is one refused host on a blocked card: ID is its newest request, Request that request, More how many
// others the host has, Tasks how many tasks it was refused in when more than one, and Choices its menu's Allow choices.
type blockedRow struct {
	ID, Name, Request, More, Tasks string
	Choices                        []blockedChoice
	// Repo names the task's repository in the Don't notify group.
	Repo string
}

// menu is the row's Allow menu, the task page's, whose items settle the host's requests on the card c.
func (h blockedRow) menu(c inboxCard) allowMenuView {
	m := allowMenuView{ID: "allow-" + h.ID, Title: "Allow " + h.Name, Post: inboxURL(c, "/blocked/"+h.ID), Swap: "none", Include: "#inbox-next"}
	if c.TaskID != "" {
		m.Quiet = quietChoices(h.Repo)
	}
	for _, o := range h.Choices {
		m.Allow = append(m.Allow, menuChoice{Label: o.Label, Says: o.Says, Vals: blockedVals(o.Action, false)})
	}
	return m
}

// shownHostRows is how many hosts a card lists before it folds the rest.
const shownHostRows = 6

// blockedScope is an Allow choice of a blocked card: where it allows, the requests it takes, and whether a host
// refused in that many tasks may use it.
type blockedScope struct {
	// label names the scope in a row's menu, name in Allow all.
	action, label, name string
	takes               func(domain.BlockedRequest) bool
	fits                func(tasks int) bool
}

// fillBlocked sets the card of a scope's refused hosts: a row per host with its own choices, and the choices that
// settle every listed host at once. The Box is a choice of a card of one task, to maker of that task's Box, and the
// saved task one of a card whose runs started from a version kept in moor.
func fillBlocked(ctx context.Context, c *inboxCard, it domain.InboxItem, org orgRuleOf, maker bool) {
	t, hosts := it.Task, it.Hosts()
	c.Act, c.BlockedID = actBlocked, strconv.FormatInt(int64(it.Blocked[0].ID), 10)
	c.Head, c.Source = "Blocked requests", ""
	if sightOf(ctx).Refusal(t.Repo) != "" {
		for _, h := range hosts {
			c.addHost(blockedHostRow(h, t, nil))
		}
		return
	}
	uncovered := func(b domain.BlockedRequest) bool { return org.of(b.Host, b.Port) == "" }
	written := slices.ContainsFunc(it.On(), func(t domain.Task) bool { return t.SpecVersion > 0 })
	scopes := []blockedScope{
		{"allow_task", "This task", "this task", domain.BlockedRequest.AllowsForTask, func(n int) bool { return n == 1 }},
		{"allow_box", "This Box", "this Box", func(b domain.BlockedRequest) bool { return b.AllowsForBox() && uncovered(b) }, func(n int) bool { return n == 1 && maker && len(it.On()) == 1 }},
		{"allow_task_spec", "This saved task", specName(t), domain.BlockedRequest.AllowsForBox, func(int) bool { return t.Spec != nil && written }},
		{"allow_repo", "This repository", t.Repo.Name(), func(b domain.BlockedRequest) bool { return b.AllowsForRepo() && uncovered(b) }, func(int) bool { return true }},
	}
	offered := map[string]bool{}
	for _, h := range hosts {
		row := blockedHostRow(h, t, scopes)
		for _, o := range row.Choices {
			offered[o.Action] = true
		}
		c.addHost(row)
	}
	c.Choices = blockedFoot(scopes, offered)
}

func heldBoxHref(b domain.Box) string { return "/boxes/" + url.PathEscape(string(b.Name)) }

// boxCardOf draws the refused requests of a held Box its maker made, refused while no task worked in it, which only
// this Box's lines allow.
func (s *server) boxCardOf(ctx context.Context, it domain.InboxItem, now time.Time) inboxCard {
	b, tag := it.Box, inboxTags[it.Kind]
	c := inboxCard{
		Key: itemKey(it), Kind: it.Kind, Title: string(b.Name), Glyph: "needs", At: hhmm(it.At), Tag: tag.Word, Class: tag.Class,
		Repo: string(b.Repo.Path), Age: ago(now, it.At), Why: it.Why, Href: heldBoxHref(*b), Open: "Open Box",
		Act: actBlocked, BlockedID: strconv.FormatInt(int64(it.Blocked[0].ID), 10), Head: "Blocked requests",
	}
	n := 0
	for _, r := range it.Blocked {
		n += r.Count
	}
	c.Body = "Refused " + plural(n, "time") + " while no task worked in " + string(b.Name) + "."
	org := s.orgRules(ctx)
	scopes := []blockedScope{{"allow_box", "This Box", "this Box", func(r domain.BlockedRequest) bool { return r.AllowsForBox() && org.of(r.Host, r.Port) == "" }, func(int) bool { return true }}}
	offered := map[string]bool{}
	for _, h := range it.Hosts() {
		row := blockedHostRow(h, domain.Task{Repo: b.Repo}, scopes)
		for _, o := range row.Choices {
			offered[o.Action] = true
		}
		c.addHost(row)
	}
	c.Choices = blockedFoot(scopes, offered)
	return c
}

// blockedFoot is Dismiss all, then Allow all for each scope a row offers, the narrowest last as the primary. Allow for
// this task stays on its row, as it is never one choice for a whole scope.
func blockedFoot(scopes []blockedScope, offered map[string]bool) []blockedChoice {
	out := []blockedChoice{{Action: "dismiss", Label: "Dismiss all"}}
	for _, o := range slices.Backward(scopes) {
		if o.action != "allow_task" && offered[o.action] {
			out = append(out, blockedChoice{Action: o.action, Label: "Allow all for " + o.name})
		}
	}
	out[len(out)-1].Primary = len(out) > 1
	return out
}

func (c *inboxCard) addHost(row blockedRow) {
	if len(c.Hosts) < shownHostRows {
		c.Hosts = append(c.Hosts, row)
	} else {
		c.MoreHosts = append(c.MoreHosts, row)
	}
}

// blockedHostRow is h's row of t's card with each of scopes one of its requests takes, saying what it grants over the
// requests it takes, as the row's Allow decides every one of them.
func blockedHostRow(h domain.BlockedHost, t domain.Task, scopes []blockedScope) blockedRow {
	last := h.Entries[0]
	row := blockedRow{ID: strconv.FormatInt(int64(last.ID), 10), Name: h.Name(), Request: strings.TrimSpace(string(last.Method) + " " + last.Path), Repo: t.Repo.Name()}
	if n := distinct(h.Entries) - 1; n > 0 {
		row.More = "and " + strconv.Itoa(n) + " more"
	}
	tasks := hostTasks(h)
	if tasks > 1 {
		row.Tasks = plural(tasks, "task")
	}
	for _, o := range scopes {
		taken := slices.DeleteFunc(slices.Clone(h.Entries), func(b domain.BlockedRequest) bool { return !o.takes(b) })
		if o.fits(tasks) && len(taken) > 0 {
			row.Choices = append(row.Choices, blockedChoice{Action: o.action, Label: o.label, Says: grantSays(o.action, h.Name(), taken, t)})
		}
	}
	// The widest comes first, as on the task page.
	slices.SortStableFunc(row.Choices, func(a, b blockedChoice) int { return cmp.Compare(widest[a.Action], widest[b.Action]) })
	return row
}

// widest ranks the Allow choices by how far they reach.
var widest = map[string]int{"allow_repo": 0, "allow_task_spec": 1, "allow_box": 2, "allow_task": 3}

func hostTasks(h domain.BlockedHost) int {
	var ids []domain.TaskID
	for _, b := range h.Entries {
		if !slices.Contains(ids, b.Task) {
			ids = append(ids, b.Task)
		}
	}
	return len(ids)
}

// specName names the spec t runs from as a scope: its saved task, or the task itself when it has none.
func specName(t domain.Task) string {
	if t.Spec == nil {
		return "this task"
	}
	return string(t.Spec.Name)
}

// capture records the answer of a handler that writes JSON, so the Inbox can word its own.
type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) Write(p []byte) (int, error) {
	c.body.Write(p)
	return len(p), nil
}
func (c *capture) WriteHeader(status int) { c.status = status }

var inboxDecisions = map[domain.Decision]string{
	domain.AllowedForTask: "Allowed for this task.", domain.AllowedRepo: "Allowed for the repository.",
	domain.AllowedTaskSpec: "Allowed for the saved task.", domain.AllowedBox: "Allowed for this Box.", domain.Dismissed: "Dismissed.",
	domain.DismissedRepo: "Dismissed for the repository.",
}

// inboxBlocked decides, through the task page's choices so the rules stay the same, the requests of the card holding
// bid: every listed host's with all, else those of bid's host, each only where the choice takes it.
func (s *server) inboxBlocked(w http.ResponseWriter, r *http.Request) {
	bid, _ := strconv.ParseInt(chi.URLParam(r, "bid"), 10, 64)
	box, _, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	key, card, ids := groupOf(box, domain.BlockedID(bid), r.FormValue("all") != "", r.FormValue("action"))
	if len(ids) == 0 || s.deps.Blocked == nil {
		inboxRefused(w, r, http.StatusConflict, "That request is not there any more.")
		return
	}
	rec := &capture{header: http.Header{}, status: http.StatusOK}
	plain := r.Clone(r.Context())
	plain.Header.Del("HX-Request")
	s.decideAll(rec, plain, ids)
	var got struct {
		Error    string `json:"error"`
		Decision string `json:"decision"`
	}
	_ = json.Unmarshal(rec.body.Bytes(), &got)
	if rec.status != http.StatusOK {
		inboxRefused(w, r, http.StatusConflict, cmp.Or(got.Error, "That request is not there any more."))
		return
	}
	msg := cmp.Or(inboxDecisions[domain.Decision(got.Decision)], "Done.")
	holds := func(it domain.InboxItem) bool {
		return it.Kind == domain.InboxBlocked && slices.ContainsFunc(it.Blocked, func(b domain.BlockedRequest) bool { return slices.Contains(card, b.ID) })
	}
	s.inboxSettled(w, r, holds, inboxSettle{Key: key, Line: strings.TrimSuffix(msg, "."), Msg: msg})
}

// groupOf is the key of the item holding id, every request of its card, and those of them the action decides: all of
// them with all, else those to id's host, each only where the action's choice takes it.
func groupOf(box domain.Inbox, id domain.BlockedID, all bool, action string) (key string, card, ids []domain.BlockedID) {
	takes := func(domain.BlockedRequest) bool { return true }
	if i := slices.IndexFunc(allowOptions, func(c allowOption) bool { return c.Action == action }); i >= 0 {
		takes = allowOptions[i].offers
	}
	for _, it := range box.Waiting {
		if at := slices.IndexFunc(it.Blocked, func(b domain.BlockedRequest) bool { return b.ID == id }); at >= 0 {
			card, ids = pick(it.Blocked, it.Blocked[at], all, takes)
			return itemKey(it), card, ids
		}
	}
	return "", nil, nil
}

func pick(rows []domain.BlockedRequest, on domain.BlockedRequest, all bool, takes func(domain.BlockedRequest) bool) (card, ids []domain.BlockedID) {
	for _, b := range rows {
		card = append(card, b.ID)
		if takes(b) && (all || b.Host == on.Host && b.Port == on.Port) {
			ids = append(ids, b.ID)
		}
	}
	return card, ids
}

// blockedVals are a choice's form values: the action, and all when it settles every listed host.
func blockedVals(action string, all bool) string {
	vals := map[string]string{"action": action}
	if all {
		vals["all"] = "1"
	}
	b, _ := json.Marshal(vals)
	return string(b)
}
