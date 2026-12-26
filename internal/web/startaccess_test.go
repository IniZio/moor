package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// promptAccess is a repository whose settings let a prompt push, at version 7.
func promptAccess(_ context.Context, _ domain.Repo) ([]domain.ForgeGrant, int, error) {
	return []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}, 7, nil
}

func (g *personRig) withPromptSettings(read func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error)) {
	g.svc = task.New(g.mem, tasktest.NewClock(epoch), task.Config{PromptForge: read})
}

func grantedOn(t *testing.T, g *personRig, id domain.TaskID) []domain.ForgeAction {
	t.Helper()
	got, err := g.mem.Load(context.Background(), id)
	if err != nil || len(got.Repos) != 1 {
		t.Fatalf("task %s: %+v, %v", id, got.Repos, err)
	}
	out := slices.Clone(got.Repos[0].Actions)
	slices.Sort(out)
	return out
}

func TestAStartWithNoAccessPickedTakesTheRepositoryPromptSettings(t *testing.T) {
	g := newPersonRig()
	g.withPromptSettings(promptAccess)
	srv := g.portal(t)
	// 41 and 42 pick nothing, by the tool and by the API. 43 picks read, and 44 picks none.
	asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "by the tool"})
	if code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"by the API"}`); code/100 != 2 {
		t.Fatalf("the API start: %d %s", code, body)
	}
	asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "read", "forge": []any{"read"}})
	asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "none", "forge": []any{}})
	push := []domain.ForgeAction{domain.ForgePush, domain.ForgeRead}
	for id, want := range map[domain.TaskID][]domain.ForgeAction{"41": push, "42": push, "43": {domain.ForgeRead}, "44": nil} {
		if got := grantedOn(t, g, id); !slices.Equal(got, want) {
			t.Errorf("task %s may %v, want %v", id, got, want)
		}
	}
}

func TestAStartWhoseRepositorySettingsDoNotReadIsRefusedInTheSameWordsByTheToolAndTheAPI(t *testing.T) {
	g := newPersonRig()
	bad := &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 4, Message: "unknown key \"x\""}}}
	g.withPromptSettings(func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) { return nil, 0, bad })
	srv := g.portal(t)
	want := "example-org/shop-web's settings do not read (line 4: unknown key \"x\"). Fix them on Repositories, then start again."
	args := map[string]any{"repository": "example-org/shop-web", "prompt": "go"}
	text, isErr := asPerson(t, srv, "mia.session", "task_start", args)
	body, _ := json.Marshal(args)
	code, httpBody := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", string(body))
	var sent struct{ Error string }
	_ = json.Unmarshal([]byte(httpBody), &sent)
	if !isErr || text != want+"\n" || code < 400 || code >= 500 || sent.Error != want {
		t.Errorf("tool %v %q, API %d %q, want %q", isErr, text, code, sent.Error, want)
	}
	if n := len(g.mem.Tasks()); n != 0 {
		t.Errorf("%d tasks made, want none", n)
	}
}

// The tool tells the agent what leaving the access out does, since an agent that leaves it out gets more than read.
func TestTheStartToolSaysAStartThatNamesNoAccessTakesTheRepositorySettings(t *testing.T) {
	cs := agent(t, newPersonRig().portal(t), "mia.session")
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "task_start" })
	if i < 0 {
		t.Fatal("no task_start tool")
	}
	raw, _ := json.Marshal(tools.Tools[i].InputSchema)
	for what, text := range map[string]string{"description": tools.Tools[i].Description, "access argument": string(raw)} {
		if !strings.Contains(text, "the repository's settings give prompts") || strings.Contains(strings.ToLower(text), "left out, read;") {
			t.Errorf("the %s does not say a start with no access named takes the repository's settings: %s", what, text)
		}
	}
}

func TestAStartWhoseSettingsCannotBeReadAtAllIsAServerError(t *testing.T) {
	g := newPersonRig()
	g.withPromptSettings(func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) {
		return nil, 0, errors.New("the database is down")
	})
	code, _ := status(t, http.MethodPost, g.portal(t).URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go"}`)
	if code < 500 || len(g.mem.Tasks()) != 0 {
		t.Errorf("status %d with %d tasks, want a server error and none", code, len(g.mem.Tasks()))
	}
}
