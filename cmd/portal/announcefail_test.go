package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// failRig is an announcement whose failures are noted on the task, in a task store held in memory.
type failRig struct {
	*announceSetup
	mem *tasktest.Memory
}

func newFailRig(t *testing.T, task domain.Task, versions ...string) *failRig {
	t.Helper()
	r := &failRig{announceSetup: newAnnounceSetup(t), mem: tasktest.NewMemory()}
	r.run(&task, versions...)
	if _, err := r.mem.Save(context.Background(), domain.TaskWrite{Task: task, Create: true}); err != nil {
		t.Fatal(err)
	}
	return r
}

// end tells the announcer that t ended, as the notifier does once it claims the end.
func (r *failRig) end(t domain.Task) error {
	err := answer.NewAnnouncer(answer.AnnounceDeps{
		Reads:   r.reads,
		Spec:    func(context.Context, domain.Task) (domain.TaskSpec, error) { return sweep, nil },
		Channel: func(context.Context, domain.SettingsRepo) (string, error) { return r.channel, nil },
		Post: &slack.Client{API: r.slack.srv.URL + "/", HTTP: r.slack.srv.Client(), Token: func(context.Context) (string, error) {
			if r.token == "" {
				return "", domain.ErrNotFound
			}
			return r.token, nil
		}},
		Notes:     task.New(r.mem, tasktest.NewClock(time.Date(2026, 12, 20, 1, 30, 0, 0, time.UTC)), task.Config{}),
		PublicURL: "https://moor.example",
	}).Ended(context.Background(), t)
	if err != nil {
		return fmt.Errorf("ended: %w", err)
	}
	return nil
}

// slackNotes are the texts of the task's notes that its Slack post failed.
func (r *failRig) slackNotes(id domain.TaskID) []string {
	var out []string
	for _, row := range r.mem.Events(id) {
		var d domain.NoteData
		if row.Kind == domain.KindNote && json.Unmarshal(row.Data, &d) == nil {
			if phase, _ := domain.NotePhase(d.Text); phase == domain.PhaseSlackFailed {
				out = append(out, d.Text)
			}
		}
	}
	return out
}

func TestSlackRefusingThePostNotesItsReasonOnTheTask(t *testing.T) {
	t.Parallel()
	ended := sweepTask("41", 1, domain.Done)
	r := newFailRig(t, ended, reportHead+viteRow)
	r.slack.reply = `{"ok":false,"error":"channel_not_found"}`
	if err := r.end(ended); err == nil {
		t.Fatal("a refused post returned no error")
	}
	want := []string{"Slack not posted: Slack answered channel_not_found"}
	if got := r.slackNotes(ended.ID); !slices.Equal(got, want) {
		t.Errorf("notes %q, want %q", got, want)
	}
}

func TestAMissingSlackSecretIsNotedOnTheTaskByName(t *testing.T) {
	t.Parallel()
	ended := sweepTask("41", 1, domain.Done)
	r := newFailRig(t, ended, reportHead+viteRow)
	r.token = ""
	_ = r.end(ended)
	got := r.slackNotes(ended.ID)
	if len(got) != 1 || !strings.Contains(got[0], "no secret named slack") {
		t.Errorf("notes %q, want one that names the secret slack", got)
	}
}

func TestASuccessfulSlackPostNotesNothing(t *testing.T) {
	t.Parallel()
	ended := sweepTask("41", 1, domain.Done)
	r := newFailRig(t, ended, reportHead+viteRow)
	if err := r.end(ended); err != nil {
		t.Fatal(err)
	}
	if got := r.slackNotes(ended.ID); len(got) != 0 {
		t.Errorf("notes %q after a post Slack took, want none", got)
	}
}

func TestAFailedSlackPostIsNotedOnceHoweverOftenItIsTold(t *testing.T) {
	t.Parallel()
	ended := sweepTask("41", 1, domain.Done)
	r := newFailRig(t, ended, reportHead+viteRow)
	r.slack.reply = `{"ok":false,"error":"not_in_channel"}`
	_ = r.end(ended)
	r.slack.reply = `{"ok":false,"error":"channel_not_found"}`
	_ = r.end(ended)
	want := []string{"Slack not posted: Slack answered not_in_channel"}
	if got := r.slackNotes(ended.ID); !slices.Equal(got, want) {
		t.Errorf("notes %q, want the first reason alone %q", got, want)
	}
}

func TestTheSlackTokenNeverShowsInTheNote(t *testing.T) {
	t.Parallel()
	ended := sweepTask("41", 1, domain.Done)
	r := newFailRig(t, ended, reportHead+viteRow)
	r.slack.reply = `not json`
	_ = r.end(ended)
	got := r.slackNotes(ended.ID)
	if len(got) != 1 || strings.Contains(got[0], r.token) {
		t.Errorf("notes %q, want one that leaves out the token", got)
	}
}
