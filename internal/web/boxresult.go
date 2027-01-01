package web

import (
	"context"
	"log"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// leadResult is what a Box's task row shows under Result: the result page, else its first pull request, comment or
// issue, and nothing, with no link, when it has produced none.
func leadResult(it domain.TaskListing) (text, href string) {
	if it.Page > 0 {
		return cmpText(it.Result.Counts, "Result page"), "/tasks/" + string(it.Task.ID) + "/" + partResult
	}
	best, rank := "", len(pillOrder)
	for _, o := range it.Outputs {
		kind, label := "", ""
		switch o.Kind {
		case domain.OutputPullRequest:
			kind, label = "pr", "PR"
			if o.Draft {
				label = "Draft PR"
			}
		case domain.OutputComment:
			kind, label = "comment", "Comment"
		case domain.OutputIssue:
			kind, label = "issue", "Issue"
		case domain.OutputBranchPush:
		}
		if i := slices.Index(pillOrder, kind); kind != "" && i < rank {
			best, rank, text = o.URL, i, hashed(label, o.URL)
		}
	}
	return text, best
}

func cmpText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// listingsOf reads the listings of tasks in one call, so each row can name its result. A page with no task reader, or
// a failed read, shows its rows without results.
func (s *server) listingsOf(ctx context.Context, tasks []domain.Task) map[domain.TaskID]domain.TaskListing {
	if len(tasks) == 0 || s.deps.Tasks == nil {
		return nil
	}
	ids := make([]domain.TaskID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{IDs: ids, Sight: sightOf(ctx), Limit: len(ids)})
	if err != nil {
		log.Printf("results of the tasks in a Box: %v", err)
		return nil
	}
	made := make(map[domain.TaskID]domain.TaskListing, len(list.Items))
	for _, l := range list.Items {
		made[l.Task.ID] = l
	}
	return made
}
