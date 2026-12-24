package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// claimedOnce hands out its notices at the first claim and none after, as the store's claim does.
type claimedOnce struct {
	watchNotify
	notices []domain.Notice
	claims  int
}

func (c *claimedOnce) ClaimNotices(context.Context) ([]domain.Notice, error) {
	c.claims++
	if c.claims > 1 {
		return nil, nil
	}
	return c.notices, nil
}

type pushedTo struct {
	got map[domain.Person][]PushMessage
}

func (l *pushedTo) Send(_ context.Context, p domain.Person, m PushMessage) error {
	if l.got == nil {
		l.got = map[domain.Person][]PushMessage{}
	}
	l.got[p] = append(l.got[p], m)
	return nil
}

func (l *pushedTo) people() []domain.Person {
	var out []domain.Person
	for p := range l.got {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// savedTaskHistory is a saved task saved by savers.
type savedTaskHistory struct {
	TaskSpecService
	savers []domain.Person
}

func (h savedTaskHistory) History(context.Context, string) ([]domain.SettingsEntry, error) {
	var out []domain.SettingsEntry
	for _, p := range h.savers {
		out = append(out, domain.SettingsEntry{SettingsVersion: domain.SettingsVersion{SavedBy: p}})
	}
	return out, nil
}

type noTask struct{ TaskReader }

func (noTask) Load(context.Context, domain.TaskID) (domain.Task, error) {
	return domain.Task{}, errors.New("no such task")
}

func tasklessAsk(id int64, file string) domain.Ask {
	return domain.Ask{
		ID: id, Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Open the files host\nso the probe can read it",
		Spec: &domain.SpecChange{File: file, Base: 3, Text: "x"},
	}
}

func tasklessDeps(n Notify, savers ...domain.Person) Deps {
	return Deps{Notify: n, Tasks: noTask{}, Settings: orgSettings{savers: savers}, TaskSpecs: savedTaskHistory{savers: savers}}
}

func TestAProposalOfTheSettingsWithNoTaskIsPushedToWhoSavedThemWithTheCardsTitleAndLink(t *testing.T) {
	t.Parallel()
	ask := tasklessAsk(5, domain.SettingsDoc)
	notify := &claimedOnce{notices: []domain.Notice{{Ask: &ask}}}
	log := &pushedTo{}
	svc := domain.ServicePerson("nightly")
	deps := tasklessDeps(notify, "Ken", "Mia", svc, "agent")
	if err := NewNotifier(deps, log).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := PushMessage{Title: "Organisation settings", Body: "organisation settings change for you: Open the files host", URL: "/inbox?item=ask-5"}
	if got := log.people(); !slices.Equal(got, []domain.Person{"Ken", "Mia"}) {
		t.Fatalf("pushed to %v, want Ken and Mia, who saved the settings, and no service or agent", got)
	}
	for _, p := range []domain.Person{"Ken", "Mia"} {
		if got := log.got[p]; len(got) != 1 || got[0] != want {
			t.Errorf("%s was pushed %+v, want one %+v", p, got, want)
		}
	}
	t.Logf("message: title %q, body %q, url %q", want.Title, want.Body, want.URL)
}

func TestAProposalOfASavedTaskWithNoTaskIsPushedToItsWatchersAndNotToWhoElseSavedIt(t *testing.T) {
	t.Parallel()
	ask := tasklessAsk(6, "tasks/pr-evidence.yaml")
	notify := &claimedOnce{notices: []domain.Notice{{Ask: &ask}}, watchNotify: watchNotify{watches: map[domain.Person]domain.Watches{
		"Mia": {domain.SpecScope("pr-evidence"): true}, "Zed": {domain.SpecScope("other"): true},
	}}}
	log := &pushedTo{}
	if err := NewNotifier(tasklessDeps(notify, "Ken"), log).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := PushMessage{Title: "pr-evidence", Body: "saved task change for you: Open the files host", URL: "/inbox?item=ask-6"}
	if got := log.people(); !slices.Equal(got, []domain.Person{"Mia"}) || log.got["Mia"][0] != want {
		t.Errorf("pushed %+v, want %+v to Mia alone, who watches the saved task; not Ken, who only saved it, nor Zed", log.got, want)
	}
}

func TestAProposalWithNoTaskIsPushedToNobodyItsInboxWouldNotShowItTo(t *testing.T) {
	t.Parallel()
	open, answered := tasklessAsk(8, domain.SettingsDoc), tasklessAsk(7, domain.SettingsDoc)
	answered.Answered, answered.Answer = true, domain.ApplyAnswer
	notify := &claimedOnce{notices: []domain.Notice{{Ask: &answered}, {Ask: &open}}}
	log := &pushedTo{}
	if err := NewNotifier(tasklessDeps(notify, "Ken"), log).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := log.got["Ken"]; len(got) != 1 || got[0].URL != "/inbox?item=ask-8" {
		t.Errorf("Ken was pushed %+v, want one push for the open proposal 8 and none for the decided proposal 7", got)
	}
	nobody := &pushedTo{}
	notify = &claimedOnce{notices: []domain.Notice{{Ask: &open}}}
	if err := NewNotifier(tasklessDeps(notify), nobody).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(nobody.got) != 0 {
		t.Errorf("a proposal that reaches nobody was pushed to %v, want nobody", nobody.people())
	}
}

func TestAProposalWithNoTaskIsPushedOnceHoweverOftenTheNotifierRuns(t *testing.T) {
	t.Parallel()
	ask := tasklessAsk(9, domain.SettingsDoc)
	notify := &claimedOnce{notices: []domain.Notice{{Ask: &ask}}}
	log := &pushedTo{}
	n := NewNotifier(tasklessDeps(notify, "Ken"), log)
	for range 3 {
		if err := n.Once(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(log.got["Ken"]); got != 1 {
		t.Errorf("Ken was pushed %d times over three runs, want once", got)
	}
}

func TestAnAskOfATaskIsStillPushedThroughTheNotifierAndOneOfAnUnknownTaskIsSkipped(t *testing.T) {
	t.Parallel()
	task := domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-api"}, StartedBy: "Ana", State: domain.Waiting}
	withTask := domain.Ask{ID: 1, Task: "7", Kind: domain.AskQuestion, Text: "Which version should the lock file pin?"}
	unknown := domain.Ask{ID: 2, Task: "99", Kind: domain.AskQuestion, Text: "Which version should the lock file pin?"}
	notify := &claimedOnce{notices: []domain.Notice{{Ask: &withTask, Task: "7"}}}
	log := &pushedTo{}
	deps := Deps{Notify: notify, Tasks: loadOnly{tasks: map[domain.TaskID]domain.Task{"7": task}}}
	if err := NewNotifier(deps, log).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := log.got["Ana"]; len(got) != 1 || got[0].URL != "/tasks/7#ask-1" {
		t.Errorf("an ask of a task was pushed as %+v, want one push to Ana linking /tasks/7#ask-1", got)
	}
	proposal := domain.Ask{
		ID: 3, Task: "7", Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Open the files host\nso the probe can read it",
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 3, Text: "x"},
	}
	proposed := &pushedTo{}
	deps = Deps{Notify: &claimedOnce{notices: []domain.Notice{{Ask: &proposal, Task: "7"}}}, Tasks: loadOnly{tasks: map[domain.TaskID]domain.Task{"7": task}}}
	if err := NewNotifier(deps, proposed).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := proposed.got["Ana"]; len(got) != 1 || got[0].URL != "/tasks/7#ask-3" {
		t.Errorf("a settings proposal of a task was pushed as %+v, want one push to Ana linking /tasks/7#ask-3", proposed.got)
	}
	skipped := &pushedTo{}
	deps = Deps{Notify: &claimedOnce{notices: []domain.Notice{{Ask: &unknown, Task: "99"}}}, Tasks: noTask{}}
	if err := NewNotifier(deps, skipped).Once(context.Background()); err != nil || len(skipped.got) != 0 {
		t.Errorf("an ask of a task that does not load: err %v, pushed %v; want the notice skipped", err, fmt.Sprint(skipped.got))
	}
}

type failsFor struct {
	pushedTo
	who domain.Person
}

func (f *failsFor) Send(ctx context.Context, p domain.Person, m PushMessage) error {
	if p == f.who {
		return errors.New("the push service refused")
	}
	return f.pushedTo.Send(ctx, p, m)
}

func TestAFailedPushOfAProposalWithNoTaskDoesNotStopThePushToTheOtherPerson(t *testing.T) {
	t.Parallel()
	for failing, other := range map[domain.Person]domain.Person{"Ken": "Mia", "Mia": "Ken"} {
		ask := tasklessAsk(8, domain.SettingsDoc)
		notify := &claimedOnce{notices: []domain.Notice{{Ask: &ask}}}
		log := &failsFor{who: failing}
		if err := NewNotifier(tasklessDeps(notify, "Ken", "Mia"), log).Once(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := log.people(); !slices.Equal(got, []domain.Person{other}) {
			t.Errorf("with the push to %s failing, pushed to %v, want %s", failing, got, other)
		}
	}
}
