package answer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Poster is how one source takes an answer: where it goes, what it says, and the Writer that makes and changes it.
type Poster interface {
	Target(ev domain.Event) (domain.DeliveryTarget, bool)
	Body(d domain.Delivery) string
	Writer(ctx context.Context) (Writer, error)
}

// Writer makes and changes an answer. Find looks the made answer up again by what it says, for when its id was lost.
type Writer interface {
	Find(ctx context.Context, t domain.DeliveryTarget) (externalID string, found bool, err error)
	Post(ctx context.Context, t domain.DeliveryTarget, body string) (externalID string, err error)
	Edit(ctx context.Context, t domain.DeliveryTarget, externalID, body string) error
}

// PictureStore is a Writer that can show a summary's pictures in its answer: it stores them where the answer can
// show them from, as one saved task's set for the place, and gives each one's address by its path.
type PictureStore interface {
	StorePictures(ctx context.Context, t domain.DeliveryTarget, spec domain.SpecName, files []domain.PictureFile) (map[string]string, error)
}

// Deliveries stores the delivery of a place. Locked runs fn with it while no other caller holds the place.
type Deliveries interface {
	Locked(ctx context.Context, kind, ref string, fn func(domain.Delivery) (domain.Delivery, error)) error
}

// Tasks is the task service's side of an answer.
type Tasks interface {
	Publish(ctx context.Context, id domain.TaskID, in task.PublishInput) (task.Outcome, error)
	Delivered(ctx context.Context, id domain.TaskID, in task.DeliveredInput) (task.Outcome, error)
	AnswerFailed(ctx context.Context, id domain.TaskID, version int, reason string) (task.Outcome, error)
	OwedDelivery(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	Repost(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	CheckFailed(ctx context.Context, id domain.TaskID, reason string) (task.Outcome, error)
	PicturesFailed(ctx context.Context, id domain.TaskID, reason string) (task.Outcome, error)
}

// Asks reads a task's asks, so an unanswered task can quote its question.
type Asks interface {
	Asks(ctx context.Context, task domain.TaskID) ([]domain.Ask, error)
}

// Specs lists the saved tasks, so a comment keeps only the sections of those that still start on its pull request.
type Specs interface {
	TaskSpecs(ctx context.Context) ([]domain.SpecFile, error)
}

// Deps with a PublicURL add the run page link to the comment of a task that failed. Without one, the comment leaves it out.
// Blobs holds the files of results published as files; without it, a summary's pictures show as links.
type Deps struct {
	Tasks      Tasks
	Reads      task.Store
	Deliveries Deliveries
	Posters    map[domain.EventSource]Poster
	Checkers   map[domain.EventSource]Checker
	Clock      task.Clock
	Asks       Asks
	Specs      Specs
	PublicURL  string
	// BoxRows reads the rows that tell where a task's Boxes are. Without it a comment links no Screen, since whether the
	// task has a Box to watch is not known.
	BoxRows func(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error)
	Blobs   domain.BlobStore
	// TaskSpec reads the spec version a task runs under: its result words and the outputs it declares. Without it every
	// task has the zero spec, so domain.DefaultResultWords and nothing declared.
	TaskSpec func(ctx context.Context, t domain.Task) (domain.TaskSpec, error)
}

type Service struct {
	d          Deps
	answerable map[domain.EventSource]bool
	// trying holds the tasks whose delivery this process is making.
	trying sync.Map
}

func New(d Deps) *Service {
	s := &Service{d: d, answerable: map[domain.EventSource]bool{}}
	for source := range d.Posters {
		s.answerable[source] = true
	}
	return s
}

// ResultWords are the words the case tables of task id use: those of the check column when its spec declares one, else
// its results, else the defaults.
func (s *Service) ResultWords(ctx context.Context, id domain.TaskID) (domain.ResultWords, error) {
	spec, err := s.specOfTask(ctx, id)
	if err != nil {
		return nil, err
	}
	return spec.Words(), nil
}

// Outputs are the outputs the saved task of task id declares, none when it declares none.
func (s *Service) Outputs(ctx context.Context, id domain.TaskID) (domain.Declared, error) {
	spec, err := s.specOfTask(ctx, id)
	if err != nil {
		return domain.Declared{}, err
	}
	return spec.Outputs, nil
}

// PublishRules are the rules the publish tool shows the agent of task id: those of the outputs its spec declares, else
// those of a case table in the words it uses.
func (s *Service) PublishRules(ctx context.Context, id domain.TaskID) (string, error) {
	spec, err := s.specOfTask(ctx, id)
	if err != nil {
		return "", err
	}
	if spec.Outputs.None() {
		return domain.CaseTableRules(spec.Words()), nil
	}
	return spec.Outputs.Rules(), nil
}

func (s *Service) specOfTask(ctx context.Context, id domain.TaskID) (domain.TaskSpec, error) {
	t, err := s.d.Reads.Load(ctx, id)
	if err != nil {
		return domain.TaskSpec{}, fmt.Errorf("load task %s: %w", id, err)
	}
	return s.specOf(ctx, t)
}

func (s *Service) specOf(ctx context.Context, t domain.Task) (domain.TaskSpec, error) {
	if s.d.TaskSpec == nil {
		return domain.TaskSpec{}, nil
	}
	return s.d.TaskSpec(ctx, t)
}

// Publish records a result version and, side by side, shows its verdict on the task's check and makes the delivery the
// task then owes. A failed delivery is recorded on the task and returned, and the version stays published. The
// delivery goes on when the caller hangs up, since it may outlast the caller's patience.
func (s *Service) Publish(ctx context.Context, id domain.TaskID, in task.PublishInput) (task.Outcome, error) {
	spec, err := s.specOfTask(ctx, id)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("publish: %w", err)
	}
	in.Words, in.Declared = spec.Words(), spec.Outputs
	out, err := s.d.Tasks.Publish(ctx, id, in)
	if err != nil {
		return out, fmt.Errorf("publish: %w", err)
	}
	var check sync.WaitGroup
	check.Go(func() { s.Reconcile(ctx, id) })
	for _, fx := range out.Effects {
		if fx.Kind != task.Deliver {
			continue
		}
		if err := s.deliver(context.WithoutCancel(ctx), fx); err != nil {
			check.Wait()
			s.Reconcile(ctx, id)
			return out, err
		}
	}
	check.Wait()
	return out, nil
}

var errNoPoster = errors.New("the event's source has nowhere to answer")

// stored holds the addresses of a delivery's pictures once a try stored them, so a later try writes the comment
// without pushing the same pictures again.
type stored struct {
	done  bool
	shown map[string]string
}

func (p *stored) once(store func() (map[string]string, error)) (map[string]string, error) {
	if !p.done {
		shown, err := store()
		if err != nil {
			return nil, err
		}
		p.shown, p.done = shown, true
	}
	return p.shown, nil
}

// post posts the version once. It reads the task again at each try, so one ended meanwhile posts nothing.
func (s *Service) post(ctx context.Context, fx task.Effect, left tries, pics *stored) error {
	t, err := s.d.Reads.Load(ctx, fx.Task)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	if t.State == domain.Superseded || t.State == domain.Cancelled {
		return fmt.Errorf("%w: the task is %s", domain.ErrRefused, t.State)
	}
	versions, err := s.d.Reads.Versions(ctx, fx.Task)
	if err != nil || fx.Version < 1 || fx.Version > len(versions) {
		return fmt.Errorf("load version %d: %w", fx.Version, errors.Join(err, domain.ErrNotFound))
	}
	poster, target, ok := s.target(t)
	if !ok {
		return errNoPoster
	}
	w, err := poster.Writer(ctx)
	if err != nil {
		return fmt.Errorf("write the delivery: %w", err)
	}
	v := versions[fx.Version-1]
	shown, err := pics.once(func() (map[string]string, error) { return s.pictures(ctx, t, w, target, v, left) })
	if err != nil {
		return err
	}
	section := domain.Section{Task: t.ID, Rev: t.Event.Rev, Version: fx.Version, Line: v.Line, Summary: v.Summary, URL: v.EntryURL, Watch: s.watchOf(ctx, t), Pictures: shown}
	externalID, err := s.put(ctx, t, poster, w, target, section)
	if err != nil {
		return err
	}
	_, err = s.d.Tasks.Delivered(ctx, t.ID, task.DeliveredInput{Target: target.Label, ExternalID: externalID, Version: fx.Version, URL: target.AnswerURL(externalID)})
	if err != nil {
		return fmt.Errorf("mark delivered: %w", err)
	}
	return nil
}

// put sets the task's section of the delivery and writes the comment.
func (s *Service) put(ctx context.Context, t domain.Task, poster Poster, w Writer, target domain.DeliveryTarget, section domain.Section) (string, error) {
	// The lock holds a connection, so the writer and the saved tasks are read from the database before it.
	live, judged := s.liveSpecs(ctx, t)
	var externalID string
	err := s.d.Deliveries.Locked(ctx, target.Kind, target.Ref, func(d domain.Delivery) (domain.Delivery, error) {
		if d.Sections == nil {
			d.Sections = map[domain.SpecName]domain.Section{}
		}
		if judged {
			dropStale(live, d.Sections, t)
		}
		section := section.Over(d.Sections[t.Spec.Name])
		if t.State == domain.Cancelled && section.Last == nil {
			return d, nil
		}
		d.Sections[t.Spec.Name] = section
		d.UpdatedAt = s.d.Clock.Now()
		var err error
		d.ExternalID, err = s.write(ctx, w, target, d.ExternalID, poster.Body(d))
		externalID = d.ExternalID
		return d, err
	})
	if err != nil {
		return "", fmt.Errorf("write the delivery: %w", err)
	}
	return externalID, nil
}

// watchOf is the address of t's Screen tab while domain.ScreenShown says the tab shows, and empty otherwise. A failed
// read leaves the link out, since a link to a tab the page does not show would lead nowhere.
func (s *Service) watchOf(ctx context.Context, t domain.Task) string {
	if s.d.PublicURL == "" || s.d.BoxRows == nil {
		return ""
	}
	shown, err := domain.ScreenShown(t, func() ([]domain.EventRow, error) { return s.d.BoxRows(ctx, t.ID) })
	if err != nil {
		slog.Warn("leave the Screen link out of the comment, the Boxes could not be read", "task", t.ID, "error", err)
		return ""
	}
	if !shown {
		return ""
	}
	return strings.TrimRight(s.d.PublicURL, "/") + domain.ScreenPath(url.PathEscape(string(t.ID)))
}

// unwatch takes the Screen link out of the section t wrote once t ended, and writes the comment again.
func (s *Service) unwatch(ctx context.Context, t domain.Task) error {
	poster, target, ok := s.target(t)
	if !ok {
		return nil
	}
	w, err := poster.Writer(ctx)
	if err != nil {
		return fmt.Errorf("write the delivery: %w", err)
	}
	err = s.d.Deliveries.Locked(ctx, target.Kind, target.Ref, func(d domain.Delivery) (domain.Delivery, error) {
		section, found := d.Sections[t.Spec.Name]
		if !found || section.Task != t.ID || section.Watch == "" {
			return d, nil
		}
		section.Watch = ""
		d.Sections[t.Spec.Name] = section
		d.UpdatedAt = s.d.Clock.Now()
		var err error
		d.ExternalID, err = s.write(ctx, w, target, d.ExternalID, poster.Body(d))
		return d, err
	})
	if err != nil {
		return fmt.Errorf("take the Screen link out of the comment: %w", err)
	}
	return nil
}

// liveSpecs reads the saved tasks. It reports false when there is nothing to judge sections by: no Specs, or a list
// that could not be read, so every section stays and the next write tries again.
func (s *Service) liveSpecs(ctx context.Context, t domain.Task) ([]domain.SpecFile, bool) {
	if s.d.Specs == nil {
		return nil, false
	}
	files, err := s.d.Specs.TaskSpecs(ctx)
	if err != nil {
		slog.Warn("keep every section of the comment, the saved tasks could not be read", "task", t.ID, "error", err)
		return nil, false
	}
	return files, true
}

// dropStale takes out of the delivery's sections those of saved tasks that no longer start on pull requests of the
// task's repository, whether the saved task changed its repositories or events or was deleted. The task being written
// is not dropped here, since its section is set right after.
func dropStale(files []domain.SpecFile, sections map[domain.SpecName]domain.Section, t domain.Task) {
	for name := range sections {
		if name != t.Spec.Name && !startsOnPullRequestsOf(files, name, t.Repo) {
			delete(sections, name)
		}
	}
}

func startsOnPullRequestsOf(files []domain.SpecFile, name domain.SpecName, repo domain.Repo) bool {
	return slices.ContainsFunc(files, func(f domain.SpecFile) bool {
		return f.Valid() && f.Spec.Name == name && f.Spec.StartsOnPullRequestsOf(repo)
	})
}

// maxFailure caps the failure reason in the comment.
const maxFailure = 200

// Failed puts a failed task's reason in the comment of its pull request, as the task's section, for a task that
// failed with nothing published. A task whose agent had started also gets the run page link, since it ran. A task from before that gets the reason only. A task with a published version keeps its answer. An
// unanswered task says nobody answered, and quotes its open question. A task a person stopped shows only over an
// earlier report, which would otherwise pass for one of the newest commit.
func (s *Service) Failed(ctx context.Context, t domain.Task, from domain.State) error {
	poster, target, ok := s.target(t)
	if !ok || (t.State != domain.Failed && t.State != domain.Unanswered && t.State != domain.Cancelled) {
		return nil
	}
	versions, err := s.d.Reads.Versions(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	if len(versions) > 0 {
		return nil
	}
	section := domain.Section{Task: t.ID, Rev: t.Event.Rev, Failure: failureText(s.reason(ctx, t))}
	if from != domain.Queued && from != domain.Starting {
		section.RunURL = s.runURL(t.ID)
	}
	w, err := poster.Writer(ctx)
	if err == nil {
		_, err = s.put(ctx, t, poster, w, target, section)
	}
	if err != nil {
		return fmt.Errorf("answer the failure of task %s: %w", t.ID, err)
	}
	return nil
}

// reason is why the task ended: for an unanswered one, the question nobody answered, when the asks can be read.
func (s *Service) reason(ctx context.Context, t domain.Task) string {
	if t.State == domain.Cancelled {
		return "a person stopped it"
	}
	if t.State != domain.Unanswered || s.d.Asks == nil {
		return t.Failure
	}
	asks, err := s.d.Asks.Asks(ctx, t.ID)
	if err != nil {
		return t.Failure
	}
	for _, a := range slices.Backward(asks) {
		if a.Open() {
			return fmt.Sprintf("nobody answered %q", a.Text)
		}
	}
	return t.Failure
}

// failureText is the reason made safe to post, on one line and not long.
func failureText(reason string) string {
	head, _ := domain.ReasonHead(reason)
	clean, err := domain.CleanSummary(domain.UnfoldSummary(head))
	text := strings.Join(strings.Fields(clean), " ")
	if err != nil || text == "" {
		return "the task failed"
	}
	if r := []rune(text); len(r) > maxFailure {
		text = string(r[:maxFailure]) + "..."
	}
	return text
}

func (s *Service) target(t domain.Task) (Poster, domain.DeliveryTarget, bool) {
	if t.Spec == nil || !t.Answers(s.answerable) {
		return nil, domain.DeliveryTarget{}, false
	}
	p, ok := s.d.Posters[t.Event.Source]
	if !ok {
		return nil, domain.DeliveryTarget{}, false
	}
	target, ok := p.Target(*t.Event)
	return p, target, ok
}

// write creates the answer, or edits it when it exists, and gives its id. An answer the store lost the id of is
// found again by what it says, rather than made twice.
func (s *Service) write(ctx context.Context, w Writer, target domain.DeliveryTarget, externalID, body string) (string, error) {
	if externalID == "" {
		id, found, err := w.Find(ctx, target)
		if err != nil {
			return "", fmt.Errorf("look for an earlier answer: %w", err)
		}
		externalID = id
		if !found {
			made, err := w.Post(ctx, target, body)
			if err != nil {
				return "", fmt.Errorf("post the answer on %s: %w", target.Label, err)
			}
			return made, nil
		}
	}
	if err := w.Edit(ctx, target, externalID, body); err != nil {
		return "", fmt.Errorf("edit the answer on %s: %w", target.Label, err)
	}
	return externalID, nil
}
