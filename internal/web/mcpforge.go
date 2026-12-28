package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Forge checks out a repository a task is granted beside its session, on the replica that holds its link.
type Forge interface {
	ForgeClone(ctx context.Context, id domain.TaskID, repo domain.Repo, ref string) (wire.ForgeCloneReply, error)
}

type forgeCloneArgs struct {
	Repo string `json:"repo" jsonschema:"the repository: owner/name, host/owner/name, or . for this task's own; this task's GitHub access must include read on it"`
	Ref  string `json:"ref,omitempty" jsonschema:"a branch, tag or commit of it; the commit this task recorded for it, or the default branch's tip, when not given"`
}

func (t taskScope) addForgeClone(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "forge_clone", Description: "Check out a repository this task's GitHub access lets it read at /workspace/<name>, " +
		"with no Box. A repository this task's start checked out is there already. A task that started with no checkout, " +
		"such as a thread with no repository of its own, checks out here each repository its work needs."},
		func(ctx context.Context, req *mcp.CallToolRequest, in forgeCloneArgs) (*mcp.CallToolResult, any, error) {
			task, why, err := s.runningTask(ctx, t.task)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			ask, refusal := cloneAskOf(task, in)
			if refusal != nil {
				return refusal, nil, nil
			}
			var got wire.ForgeCloneReply
			var answer *mcp.CallToolResult
			tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), "checking out "+ask.repo().String(), func() {
				got, answer, err = s.cloneOp(ctx, task.ID, ask)
			})
			if answer != nil || err != nil {
				return answer, nil, err
			}
			return toolText(fmt.Sprintf("%s is checked out at %s at commit %s; read its AGENTS.md there if it has one.\n",
				ask.repo(), domain.Tree(got.Dir), got.Commit[:min(len(got.Commit), 12)])), nil, nil
		})
}

type cloneAsk struct {
	Host string `json:"host"`
	Repo string `json:"repo"`
	Ref  string `json:"ref,omitempty"`
}

func (a cloneAsk) repo() domain.Repo {
	return domain.Repo{Host: domain.RepoHost(a.Host), Path: domain.RepoPath(a.Repo)}
}

// cloneAskOf is the clone the agent asks for, or the answer that says why its repository or ref is not one. Whether the
// task may read it is the runner link's to say, as for its start.
func cloneAskOf(task domain.Task, in forgeCloneArgs) (cloneAsk, *mcp.CallToolResult) {
	repo, err := cloneRepoOf(task, in.Repo)
	if err != nil {
		return cloneAsk{}, toolRefusal("forge_clone: " + err.Error() + "\n")
	}
	if in.Ref != "" {
		if _, err := domain.ParseForgeRef(in.Ref); err != nil {
			return cloneAsk{}, toolRefusal("forge_clone: " + strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ") + "\n")
		}
	}
	return cloneAsk{Host: string(repo.Host), Repo: string(repo.Path), Ref: in.Ref}, nil
}

// cloneRepoOf reads the repository the agent named: . for the task's own, the directory name or owner/name of one the
// task names, or any owner/name or host/owner/name.
func cloneRepoOf(task domain.Task, arg string) (domain.Repo, error) {
	arg = strings.TrimSpace(arg)
	switch arg {
	case "":
		return domain.Repo{}, errors.New("name the repository to check out as owner/name")
	case ".":
		return task.Repo, nil
	}
	for _, r := range task.Repos {
		if strings.EqualFold(string(r.Repo.Path), arg) || strings.EqualFold(r.Repo.Name(), arg) || strings.EqualFold(r.Repo.String(), arg) {
			return r.Repo, nil
		}
	}
	repo, err := domain.ParseRepo(arg)
	if err != nil {
		return domain.Repo{}, fmt.Errorf("%q is not a repository this task knows: name it owner/name", arg)
	}
	return repo, nil
}

// cloneRolling is the answer of a replica of an earlier release, which has no clone route.
const cloneRolling = "the portal is being updated and the replica that holds this task's link cannot clone yet. Call forge_clone again in a minute.\n"

func (s *server) cloneOp(ctx context.Context, id domain.TaskID, a cloneAsk) (wire.ForgeCloneReply, *mcp.CallToolResult, error) {
	var reply wire.ForgeCloneReply
	ask, err := json.Marshal(a)
	if err != nil {
		return reply, nil, fmt.Errorf("write the clone ask: %w", err)
	}
	path := "/internal/forge/" + string(id) + "/clone"
	body, why, cut, code := s.atLinkCode(ctx, id, boxAsk{method: http.MethodPost, path: path, body: ask, here: s.forgeCloneHere})
	switch {
	case code == http.StatusNotFound || code == http.StatusMethodNotAllowed:
		return reply, toolRefusal(cloneRolling), nil
	case why != "":
		return reply, toolRefusal(cutLine(strings.TrimSuffix(why, "\n")+"\n", cut, "Call forge_clone again.\n")), nil
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return reply, nil, fmt.Errorf("read the clone's answer: %w", err)
	}
	return reply, nil, nil
}

const maxCloneAsk = 1 << 12

// forgeCloneHere runs a clone on the replica that holds the task's link, past the server's timeouts, as a clone takes
// as long as the checkout does.
func (s *server) forgeCloneHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	var a cloneAsk
	if err := json.NewDecoder(io.LimitReader(r.Body, maxCloneAsk)).Decode(&a); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": faultWords(r.Context(), err, "moor could not read the clone ask", "clone ask not read", "task", id)})
		return
	}
	out, err := s.deps.Forge.ForgeClone(r.Context(), id, a.repo(), a.Ref)
	var refused *wire.Error
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, domain.ErrOldRunner):
		repo := a.repo()
		writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("this task's runner is a release older and cannot check out a repository for it, so clone %s in a Box, whose proxy lets git fetch it, with box_exec: git clone https://%s.git %s",
			repo, repo, domain.Tree(repo.Name()))})
	case errors.As(err, &refused) && (refused.Code == wire.CodeRefused || refused.Code == wire.CodeBadRequest):
		writeJSON(w, http.StatusConflict, map[string]string{"error": refused.Msg})
	case errors.Is(err, domain.ErrRefused):
		_, why, _ := strings.Cut(err.Error(), domain.ErrRefused.Error()+": ")
		writeJSON(w, http.StatusConflict, map[string]string{"error": why})
	case errors.Is(err, domain.ErrNoSession):
		w.Header().Set(relinkHeader, "1")
		s.boxError(w, r, id, err)
	case errors.As(err, &refused) && refused.Code == wire.CodeBusy:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the clone did not start, as the task's machine is busy: " + refused.Msg})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": faultWords(r.Context(), err, "the clone did not finish", "clone did not finish", "task", id)})
	}
}
