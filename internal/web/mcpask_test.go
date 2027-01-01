package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type asksIface = Asks

// proposals keeps task 7's proposals as the portal does: one ask per key, whatever the call.
type proposals struct {
	asksIface
	mu     sync.Mutex
	byKey  map[string]domain.Ask
	sent   []domain.Ask
	files  [][]domain.ProposedFile
	tokens []string
	err    error
	kept   bool
	spec   domain.SettingsVersion
	own    domain.StoredSpec
}

func (p *proposals) Propose(_ context.Context, _ domain.TaskID, token string, in domain.Ask, files []domain.ProposedFile) (domain.Ask, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens, p.sent, p.files = append(p.tokens, token), append(p.sent, in), append(p.files, files)
	if got, ok := p.byKey[in.Key]; ok {
		return got, nil
	}
	if p.err != nil {
		return domain.Ask{}, p.err
	}
	if p.kept {
		return domain.KeptProposal{Task: "7", Key: in.Key, Text: in.Text}.Answer(), nil
	}
	if p.byKey == nil {
		p.byKey = map[string]domain.Ask{}
	}
	in.ID = int64(len(p.byKey) + 1)
	if in.Spec != nil {
		in.Spec = &domain.SpecChange{Base: p.spec.N, Text: in.Spec.Text}
	} else {
		in.Branch, in.Change = "moor/task-7-"+in.Key[:8], fmt.Sprintf("https://example.test/pull/%d", in.ID)
	}
	p.byKey[in.Key] = in
	return in, nil
}

func (p *proposals) RepoSpec(context.Context, domain.TaskID, string) (domain.SettingsVersion, error) {
	return p.spec, p.err
}

func (p *proposals) TaskSpec(context.Context, domain.TaskID, string) (domain.StoredSpec, error) {
	return p.own, p.err
}

func (p *proposals) ProposeTaskSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask, nobody func() (bool, error)) (domain.Ask, error) {
	if none, err := nobody(); err != nil || none {
		if err == nil {
			err = domain.ErrNobodyDecides
		}
		return domain.Ask{}, err
	}
	got, err := p.Propose(ctx, id, token, in, nil)
	if got.Spec != nil {
		got.Spec = &domain.SpecChange{File: p.own.File, Base: p.own.N, Text: got.Spec.Text}
	}
	return got, err
}

func proposePortal(t *testing.T, a Asks) *httptest.Server {
	t.Helper()
	return proposePortalOf(t, a, domain.Task{ID: "7", State: domain.Running, StartedBy: miaPerson}, knownNotify{}, nil)
}

// proposePortalOf is the portal task 7's agent calls, the task as it stands, with its notifier and its organisation
// settings, either left nil for none.
func proposePortalOf(t *testing.T, a Asks, task domain.Task, notify Notify, org SettingsService) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		TaskTokens: taskTokens{"7": "task.seven", "8": "task.eight"}, Blocked: noBlocked{}, Asks: a,
		Terms: holderTerms{}, Tasks: oneTask{t: task}, Notify: notify, Settings: org,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Config = HTTPServer(h, t.Context(), RequestDeadline)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func newProposals() *proposals {
	return &proposals{
		spec: domain.SettingsVersion{N: 3, Text: "hosts:\n  - download.redis.io\n"},
		own:  domain.StoredSpec{File: "task/7", SettingsVersion: domain.SettingsVersion{N: 2, Text: "name: p\non:\n  workflow_dispatch:\npermissions:\n  forge:\n    \".\": [read]\nprompt: p\n"}},
	}
}

var noteFiles = []any{
	map[string]any{"path": "repos/github.com/example-org/shop-web/AGENTS.md", "text": "- Teacher login t1.\n"},
	map[string]any{"path": "README", "text": "x"},
}

func TestProposeOpensTheHomeChangeOncePerProposal(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	args := map[string]any{"why": "Note the seed login\n\nTasks keep asking for it.", "files": noteFiles}
	want := "Proposed https://example.test/pull/1 on branch moor/task-7-"
	for range 2 {
		text, isErr := callTool(t, srv, "propose", args)
		if isErr || !strings.HasPrefix(text, want) || !strings.HasSuffix(text, ". A person merges or drops it there; carry on with the task.\n") {
			t.Fatalf("error %v, text %q, want it to start %q", isErr, text, want)
		}
	}
	if len(p.byKey) != 1 || len(p.sent) != 2 || p.sent[0].Key != p.sent[1].Key || len(p.sent[0].Key) != 16 {
		t.Fatalf("%d asks kept for keys %q and %q", len(p.byKey), p.sent[0].Key, p.sent[len(p.sent)-1].Key)
	}
	if p.tokens[0] != "task.seven" || p.sent[0].Kind != domain.AskPropose || p.sent[0].Text != args["why"] || p.sent[0].Spec != nil {
		t.Errorf("proposed %+v with token %q", p.sent[0], p.tokens[0])
	}
	if f := p.files[0]; len(f) != 2 || f[0].Path != "repos/github.com/example-org/shop-web/AGENTS.md" || f[0].Text != "- Teacher login t1.\n" || f[1].Path != "README" {
		t.Errorf("files %+v, want each with its path and text", f)
	}
}

func TestProposeWithAnotherWhyIsAnotherProposal(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	args := map[string]any{"why": "Note the seed login", "files": noteFiles}
	callTool(t, srv, "propose", args)
	args["why"] = "Note the seed login, again"
	callTool(t, srv, "propose", args)
	if len(p.byKey) != 2 || p.sent[0].Key == p.sent[1].Key {
		t.Errorf("%d asks for keys %q and %q, want 2", len(p.byKey), p.sent[0].Key, p.sent[1].Key)
	}
}

func TestProposeOfARepoSpecKeepsOneAskOverTheNewestVersion(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	spec := "hosts:\n  - download.redis.io\n  - fonts.example.com\n"
	for range 2 {
		text, isErr := callTool(t, srv, "propose", map[string]any{"why": "Allow fonts.example.com", "repo_spec": spec})
		if isErr || text != "Proposed a change to this repository's settings over v3. A person applies or drops it on the task page or, when the task has a Slack thread, on its card there; the decision arrives as a message that starts \"moor answer to ask 1:\". End your turn to wait for it, or carry on with work that does not need it.\n" {
			t.Fatalf("error %v, text %q", isErr, text)
		}
	}
	if len(p.byKey) != 1 || p.sent[0].Spec == nil || p.sent[0].Spec.Text != spec || p.files[0] != nil || p.tokens[1] != "task.seven" {
		t.Errorf("%d asks, sent %+v, files %v", len(p.byKey), p.sent[0], p.files[0])
	}
}

func TestProposeOfTheTasksSpecKeepsOneAskOverItsNewestVersion(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	spec := p.own.Text + "    \"example-org/docs\": [read]\n"
	for range 2 {
		text, isErr := callTool(t, srv, "propose", map[string]any{"why": "Read the docs", "task_spec": spec})
		if isErr || text != "Proposed a change to this task's stored prompt over v2. A person applies or drops it on the task page or, when the task has a Slack thread, on its card there; the decision arrives as a message that starts \"moor answer to ask 1:\". End your turn to wait for it, or carry on with work that does not need it.\n" {
			t.Fatalf("error %v, text %q", isErr, text)
		}
	}
	if len(p.byKey) != 1 || p.sent[0].Spec == nil || p.sent[0].Spec.Text != spec || p.tokens[1] != "task.seven" {
		t.Errorf("%d asks, sent %+v", len(p.byKey), p.sent[0])
	}
	if text, isErr := callTool(t, srv, "propose", map[string]any{"why": "Both", "task_spec": spec, "files": noteFiles[:1]}); !isErr || text != "give one target: home with files, or repo_spec, task_spec or settings with edits or text\n" {
		t.Errorf("files and a task spec: error %v, text %q", isErr, text)
	}
}

func TestReadingTheSpecsEndsWithTheTasksOwnSpecAndItsVersion(t *testing.T) {
	p := newProposals()
	text, isErr := callTool(t, proposePortal(t, p), "propose", nil)
	if want := "v2 of this task's stored prompt follows. To change it, call propose again with why, target task_spec and edits, each a key and its whole new value as YAML, such as edits: [{\"key\": \"permissions.hosts\", \"value\": \"[api.example.com]\"}]. Give text only to rewrite the whole document.\n```yaml\n" + p.own.Text + "```\n"; isErr || !strings.HasSuffix(text, want) {
		t.Errorf("error %v, text %q, want it to end with %q", isErr, text, want)
	}
}

func TestProposeWithNeitherFilesNorASpecGivesTheRepoSpecAndProposesNothing(t *testing.T) {
	p := newProposals()
	text, isErr := callTool(t, proposePortal(t, p), "propose", nil)
	if isErr || !strings.Contains(text, "v3 of this repository's settings follows.") || !strings.Contains(text, "\n```yaml\nhosts:\n  - download.redis.io\n```\n") || len(p.sent) != 0 {
		t.Errorf("error %v, text %q, proposed %d", isErr, text, len(p.sent))
	}
	p.err = fmt.Errorf("%w: this portal keeps no repository settings", domain.ErrRefused)
	if text, isErr := callTool(t, proposePortal(t, p), "propose", nil); !isErr || !strings.Contains(text, "this portal keeps no repository settings") {
		t.Errorf("a portal with no specs: error %v, text %q", isErr, text)
	}
}

func TestReadingTheRepoSpecEndsWithEveryKeyTheParserTakes(t *testing.T) {
	for name, spec := range map[string]string{"an empty spec": "", "a spec with a host": "hosts:\n  - download.redis.io\n"} {
		p := newProposals()
		p.spec.Text = spec
		text, isErr := callTool(t, proposePortal(t, p), "propose", nil)
		_, tail, _ := strings.Cut(text, "\n```yaml\n"+spec)
		if isErr || tail == "" {
			t.Fatalf("%s: error %v, text %q, want the spec and then its keys", name, isErr, text)
		}
		for _, k := range domain.RepoSpecKeys() {
			if !strings.Contains(tail, "\n"+k.Name+": "+k.Form) {
				t.Errorf("%s: after the spec, no line for %s: %q", name, k.Name, tail)
			}
		}
	}
}

func TestProposeRefusesWhatTheRouteRefusesAsAToolError(t *testing.T) {
	good := map[string]any{"path": "a/b.md", "text": "x"}
	cases := map[string]struct {
		args map[string]any
		err  error
		want string
	}{
		"a path out of the home":   {map[string]any{"why": "w", "files": []any{map[string]any{"path": "../etc/passwd", "text": "x"}}}, nil, "each a clean path from the root of the home"},
		"an absolute path":         {map[string]any{"why": "w", "files": []any{map[string]any{"path": "/etc/passwd", "text": "x"}}}, nil, "each a clean path from the root of the home"},
		"an unclean path":          {map[string]any{"why": "w", "files": []any{good, map[string]any{"path": "a//b", "text": "x"}}}, nil, "each a clean path from the root of the home"},
		"files with no why":        {map[string]any{"files": []any{good}}, nil, "a proposal needs its why"},
		"files and a spec":         {map[string]any{"why": "w", "files": []any{good}, "repo_spec": "x"}, nil, "give one target"},
		"a target with no text":    {map[string]any{"why": "w", "target": "task_spec"}, nil, "give edits or text"},
		"home with no files":       {map[string]any{"why": "w", "target": "home"}, nil, "give files"},
		"a target moor lacks":      {map[string]any{"why": "w", "target": "wiki", "text": "x"}, nil, "give one target"},
		"text with no target":      {map[string]any{"why": "w", "text": "x"}, nil, "give one target"},
		"more than the cap":        {map[string]any{"why": "w", "files": []any{map[string]any{"path": "big", "text": strings.Repeat("x", maxProposal)}}}, nil, "at most 1 MiB"},
		"a home with no forge":     {map[string]any{"why": "w", "files": []any{good}}, fmt.Errorf("%w: the organisation home is not on GitHub, so it takes no proposed change", domain.ErrRefused), "not on GitHub"},
		"a spec that has problems": {map[string]any{"why": "w", "target": "repo_spec", "text": "bad"}, fmt.Errorf("%w: the proposed text has problems: line 1: nope", domain.ErrRefused), "line 1: nope"},
		"a file that moved on":     {map[string]any{"why": "w", "files": []any{good}}, fmt.Errorf("%w: %w", domain.ErrRefused, domain.ErrConflict), "changed since it was read"},
	}
	for name, c := range cases {
		p := newProposals()
		p.err = c.err
		text, isErr := callTool(t, proposePortal(t, p), "propose", c.args)
		if !isErr || !strings.Contains(text, c.want) || strings.HasPrefix(text, domain.ErrRefused.Error()) || !strings.HasSuffix(text, "\n") {
			t.Errorf("%s: error %v, text %q, want %q", name, isErr, text, c.want)
		}
		if c.err == nil && len(p.sent) != 0 {
			t.Errorf("%s reached the portal's proposals", name)
		}
	}
}

func TestProposeOfATaskATryMeasuresGivesTheSentenceOfAKeptProposal(t *testing.T) {
	p := newProposals()
	p.kept = true
	srv := proposePortalOf(t, p, domain.Task{ID: "7", State: domain.Running, ArmRun: "7"}, nil, nil)
	for _, args := range []map[string]any{
		{"why": "w", "files": []any{map[string]any{"path": "a/b.md", "text": "x"}}},
		{"why": "w", "target": "task_spec", "text": "name: p\n"},
	} {
		if text, isErr := callTool(t, srv, "propose", args); isErr || strings.TrimSpace(text) != domain.KeptAnswer {
			t.Errorf("error %v, text %q, want the sentence of a kept proposal", isErr, text)
		}
	}
}

func TestOnlyTheTasksOwnTokenReachesItsProposeTool(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	call := `"propose","arguments":{"why":"w","files":[{"path":"a.md","text":"x"}]}`
	for name, token := range map[string]string{"no token": "", "another task's token": "task.eight"} {
		if code := rawCall(t, srv, token, call); code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, code)
		}
	}
	if len(p.sent) != 0 {
		t.Errorf("a proposal was kept without the task's token: %v", p.sent)
	}
}
