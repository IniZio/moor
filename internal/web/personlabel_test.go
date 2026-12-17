package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAPersonShowsAsTheNameBeforeTheAtOfTheirEmail(t *testing.T) {
	t.Parallel()
	n := personNames{"github.com/7": "zed"}
	for who, want := range map[domain.Person]string{
		"newman@example.com":      "newman",
		"newman@example.com,1001": "newman",
		"Mia":                     "Mia",
		"github.com/7":            "zed",
		"@odd":                    "@odd",
	} {
		if got := n.label(who); got != want {
			t.Errorf("label(%q) = %q, want %q", who, got, want)
		}
	}
}

func TestAKeyRowShowsTheShortNameWithTheFullEmailInTheTitleAndTheDateAloneWithoutAPerson(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	v := connectionsView{secretsView: secretsView{Names: personNames{}}, now: at}
	render := func(by domain.Person) string {
		var out strings.Builder
		k := keyRow{Key: "anthropic/value", Name: "anthropic", Chip: domain.SecretChip{Name: "anthropic/value", SetBy: by, SetAt: at}}
		if err := keyRowView(v, k).Render(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	got := render("newman@example.com")
	for _, want := range []string{"<span>newman</span>", "Stored by newman@example.com, ", "· 28 Nov"} {
		if !strings.Contains(got, want) {
			t.Errorf("the row lacks %q: %s", want, got)
		}
	}
	if strings.Contains(got, "<span>newman@example.com</span>") {
		t.Errorf("the row draws the full email: %s", got)
	}
	none := render("")
	if !strings.Contains(none, ">28 Nov<") || strings.Contains(none, "· 28 Nov") {
		t.Errorf("a row with no person should show the date alone: %s", none)
	}
}

func TestAMachineRowShowsTheShortNameThenTheYouMarkAndTheRunnerBuildInFull(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	rows := []machineRowView{{ID: "m1", Name: "host-a", Joined: true, Class: "online", State: "Online", Build: "1.0.0-nightly.1151", By: "newman", ByFull: "newman@example.com", You: true}}
	if err := machineRows(rows).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"<span>newman</span>", "(you)", `title="newman@example.com"`, ">1.0.0-nightly.1151<"} {
		if !strings.Contains(got, want) {
			t.Errorf("the row lacks %q: %s", want, got)
		}
	}
}
