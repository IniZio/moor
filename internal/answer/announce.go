package answer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Channel tells a channel of a repository what a task found.
type Channel interface {
	Announce(ctx context.Context, channel string, a domain.Announcement) error
}

// AnnounceReads reads the tasks of a saved task and their result versions.
type AnnounceReads interface {
	Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error)
	ListTasks(ctx context.Context, f domain.TaskFilter) (domain.TaskList, error)
}

// SlackNotes notes on a task that its Slack post failed.
type SlackNotes interface {
	SlackFailed(ctx context.Context, id domain.TaskID, reason string) (task.Outcome, error)
}

// AnnounceDeps: Spec reads the spec version a task ran under, and Channel the channel its settings repository names,
// empty for none. Notes, when set, keeps a failed post's reason on the task. PublicURL is the portal's address, which the task's link starts with.
type AnnounceDeps struct {
	Reads     AnnounceReads
	Spec      func(ctx context.Context, t domain.Task) (domain.TaskSpec, error)
	Channel   func(ctx context.Context, sr domain.SettingsRepo) (string, error)
	Post      Channel
	Notes     SlackNotes
	PublicURL string
}

// Announcer tells a repository's channel, once a task of a saved task that notifies ends, the rows to act on that the
// repository's run before did not raise, or why the task failed with no result.
type Announcer struct{ d AnnounceDeps }

func NewAnnouncer(d AnnounceDeps) *Announcer { return &Announcer{d: d} }

// previousRuns bounds the runs of a saved task read for the run before on the same repository.
const previousRuns = 50

// Ended posts what the ended task t has to tell, at most one message. The caller calls it once per task.
func (a *Announcer) Ended(ctx context.Context, t domain.Task) error {
	if t.Spec == nil || t.Event == nil || t.DraftOf != "" || t.Measured() || !t.Ended() {
		return nil
	}
	spec, err := a.d.Spec(ctx, t)
	if err != nil {
		return fmt.Errorf("the spec of task %s: %w", t.ID, err)
	}
	if !slices.Contains(spec.Notify, domain.NotifySlack) {
		return nil
	}
	channel, err := a.d.Channel(ctx, t.SettingsRepo())
	if err != nil || channel == "" {
		return err
	}
	out, ok, err := a.announcement(ctx, t, spec)
	if err != nil || !ok {
		return err
	}
	return a.post(ctx, t.ID, channel, out)
}

// post sends out to channel, and keeps the reason on task id when it fails.
func (a *Announcer) post(ctx context.Context, id domain.TaskID, channel string, out domain.Announcement) error {
	err := a.d.Post.Announce(ctx, channel, out)
	if err == nil {
		return nil
	}
	if a.d.Notes != nil {
		if _, noteErr := a.d.Notes.SlackFailed(ctx, id, domain.SourceReason(err)); noteErr != nil {
			err = errors.Join(err, noteErr)
		}
	}
	return fmt.Errorf("announce task %s: %w", id, err)
}

// announcement is what t tells: the untold rows of the case table its spec reads from its standing result, or its
// failure when it has none.
func (a *Announcer) announcement(ctx context.Context, t domain.Task, spec domain.TaskSpec) (domain.Announcement, bool, error) {
	out := domain.Announcement{Repo: t.Repo, Spec: t.Spec.Name, URL: strings.TrimSuffix(a.d.PublicURL, "/") + "/tasks/" + string(t.ID)}
	now, ok, err := a.standing(ctx, t.ID, spec)
	if err != nil {
		return out, false, err
	}
	if !ok {
		out.Failure = failureText(t.Failure)
		return out, t.State == domain.Failed || t.State == domain.Unanswered, nil
	}
	before, err := a.before(ctx, t)
	if err != nil {
		return out, false, err
	}
	out.Header, out.Rows = now.Header, domain.Untold(now.Rows, before)
	return out, len(out.Rows) > 0, nil
}

// standing is the case table spec reads from the standing result of task id, false when it has none.
func (a *Announcer) standing(ctx context.Context, id domain.TaskID, spec domain.TaskSpec) (domain.CaseTable, bool, error) {
	versions, err := a.d.Reads.Versions(ctx, id)
	if err != nil {
		return domain.CaseTable{}, false, fmt.Errorf("results of task %s: %w", id, err)
	}
	table, ok := spec.StandingCases(versions)
	return table, ok, nil
}

// before reads the rows of the newest ended run of t's saved task on t's repository that started before t and stands
// with a result. A run that failed with none is passed over, so a failed day does not tell its rows again.
func (a *Announcer) before(ctx context.Context, t domain.Task) ([]domain.TableRow, error) {
	list, err := a.d.Reads.ListTasks(ctx, domain.TaskFilter{Spec: t.Spec.Name, Limit: previousRuns})
	if err != nil {
		return nil, fmt.Errorf("runs of %s: %w", t.Spec.Name, err)
	}
	for _, l := range list.Items {
		p := l.Task
		if !ranBefore(p, t) {
			continue
		}
		spec, err := a.d.Spec(ctx, p)
		if err != nil {
			return nil, fmt.Errorf("the spec of task %s: %w", p.ID, err)
		}
		table, ok, err := a.standing(ctx, p.ID, spec)
		if err != nil {
			return nil, err
		}
		if ok {
			return table.Rows, nil
		}
	}
	return nil, nil
}

// ranBefore says p is an ended run of the same repository as t that started before it and told its channel.
func ranBefore(p, t domain.Task) bool {
	return p.ID != t.ID && p.Repo == t.Repo && p.Ended() && p.CreatedAt.Before(t.CreatedAt) && p.DraftOf == "" && !p.Measured()
}
