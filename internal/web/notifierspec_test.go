package web

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type pushedBodies struct{ bodies []string }

func (l *pushedBodies) Send(_ context.Context, _ domain.Person, m PushMessage) error {
	l.bodies = append(l.bodies, m.Body)
	return nil
}

func TestThePushForAProposalNamesTheDocumentAndTheFirstLineOfItsText(t *testing.T) {
	t.Parallel()
	task := domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-api"}, StartedBy: "github.com/1", State: domain.Waiting}
	tests := []struct {
		name string
		file string
		want string
	}{
		{"the organisation settings", domain.SettingsDoc, "organisation settings change for you: Open the files host"},
		{"a repository spec", "", "repository settings change for you: Open the files host"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log := &pushedBodies{}
			n := NewNotifier(Deps{Notify: watchNotify{}}, log)
			ask := domain.Ask{ID: 1, Task: "7", Kind: domain.AskPropose, Text: "Open the files host\nso the probe can read it", Spec: &domain.SpecChange{File: tc.file, Base: 3, Text: "x"}}
			n.tellAsk(context.Background(), task, ask)
			if len(log.bodies) != 1 || log.bodies[0] != tc.want {
				t.Errorf("pushed %q, want one push reading %q", log.bodies, tc.want)
			}
		})
	}
}
