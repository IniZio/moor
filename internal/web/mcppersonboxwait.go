package web

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// boxBrief is a Box as box_list tells it to an agent, which pays for every character on each call.
type boxBrief struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	Host       string `json:"host"`
	SSH        string `json:"ssh,omitempty"`
	Repository string `json:"repository,omitempty"`
	Owner      string `json:"owner,omitempty"`
	Note       string `json:"note,omitempty"`
}

type boxBriefs struct {
	Boxes  []boxBrief `json:"boxes"`
	Others int        `json:"others,omitempty"`
}

// briefList is the rows in asks for: me's own, or everyone's with each owner named, and how many of others it left out.
func briefList(rows []boxRowView, me domain.Person, in boxListArgs) boxBriefs {
	out := boxBriefs{Boxes: []boxBrief{}}
	for _, v := range rows {
		switch {
		case !strings.Contains(v.Name, strings.TrimSpace(in.Name)):
			continue
		case v.Key != me && !in.Everyone:
			out.Others++
			continue
		}
		b := boxBrief{Name: v.Name, State: v.State, Host: v.Host, SSH: v.SSH(), Repository: v.Repo}
		if v.ID != 0 && !v.Runs() {
			b.Note = oneLine(v.Note)
		}
		if in.Everyone {
			b.Owner = v.By
		}
		out.Boxes = append(out.Boxes, b)
	}
	return out
}

// boxWaitOf is how long box_new and box_start wait, and why the call is refused when its wait is out of bounds. With no
// wait given it is as long as a task's box_start and task_wait wait, since a repository's setup takes minutes.
func (s *server) boxWaitOf(wait *int) (time.Duration, string) {
	if wait == nil {
		return cmp.Or(s.cfg.BoxWait, 4*time.Minute), ""
	}
	secs, why := execWaitOf(wait)
	return time.Duration(secs) * time.Second, why
}

// heldBoxWhere is the first held Box that is and that is not deleted, else domain.ErrNotFound.
func (s *server) heldBoxWhere(ctx context.Context, is func(domain.Box) bool) (domain.Box, error) {
	all, err := s.deps.HeldBoxes.AllBoxes(ctx)
	if err != nil {
		return domain.Box{}, fmt.Errorf("read the held Boxes: %w", err)
	}
	i := slices.IndexFunc(all, func(b domain.Box) bool { return b.State != domain.HeldBoxDeleted && is(b) })
	if i < 0 {
		return domain.Box{}, domain.ErrNotFound
	}
	return all[i], nil
}

// ownHeld is the signed-in person's held Box ref names, by its name or its id.
func (s *server) ownHeld(ctx context.Context, ref string) (domain.Box, error) {
	return s.heldBoxWhere(ctx, func(b domain.Box) bool {
		return b.Owner == personOf(ctx) && (string(b.Name) == ref || strconv.FormatInt(b.ID, 10) == ref)
	})
}

// heldUp waits until the held Box b is no longer being made, for at most wait, and answers how it stands then.
func (s *server) heldUp(ctx context.Context, req *mcp.CallToolRequest, b domain.Box, wait time.Duration) (*mcp.CallToolResult, any, error) {
	timed, stopTimer := context.WithTimeout(ctx, wait)
	defer stopTimer()
	waited, stop := s.untilStopping(timed)
	defer stop()
	name, began := string(b.Name), time.Now()
	var err error
	tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), "Box "+name+" starting", func() {
		err = pumpEvery(waited, cmp.Or(s.cfg.Poll, pollEvery), func(context.Context) error {
			now, err := s.heldBoxWhere(ctx, func(x domain.Box) bool { return x.Key == b.Key })
			if err != nil {
				return err
			}
			if b = now; b.State != domain.HeldBoxCreating {
				stop()
			}
			return nil
		}, func(context.Context) error { return nil })
	})
	if err != nil {
		return boxAnswer(err, name, "")
	}
	return heldStands(b, s.hostNames(ctx), time.Since(began)), nil, nil
}

// heldStands is how the held Box b stands after a wait of took, as the agent that made or started it reads it.
func heldStands(b domain.Box, hosts map[domain.RunnerID]string, took time.Duration) *mcp.CallToolResult {
	switch b.State {
	case domain.HeldBoxRunning:
		with := ""
		if b.Repo != (domain.Repo{}) {
			with = " with " + string(b.Repo.Path) + " set up"
		}
		return toolText(fmt.Sprintf("Box %s runs on %s%s. box_exec takes the name %s.\n", b.Name, cmp.Or(hosts[b.Host], string(b.Host)), with, b.Name))
	case domain.HeldBoxCreating:
		return toolText(fmt.Sprintf("Box %s is still being made after %ds. Call box_start with the name %s to wait for it.\n", b.Name, int(took.Seconds()), b.Name))
	case domain.HeldBoxFailed:
		return toolRefusal(fmt.Sprintf("Box %s failed and keeps its name until you box_delete it. Why:\n%s\n", b.Name, strings.TrimRight(b.Reason, "\n")))
	case domain.HeldBoxAsleep, domain.HeldBoxStopped, domain.HeldBoxDeleted:
	}
	why := ""
	if b.Reason != "" {
		why = ": " + strings.TrimRight(b.Reason, "\n")
	}
	return toolRefusal(fmt.Sprintf("Box %s is %s%s\n", b.Name, b.State, why))
}
