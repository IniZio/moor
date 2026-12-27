package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const leftOutWords = "left out protobuf-c/protobuf-c, ThrowTheSwitch/Unity (public, not covered by the GitHub App)"

// leftOutRows is perRepoRows with shop-web's checkout note as the script writes it when a public submodule was left out.
func leftOutRows(what string) []domain.EventRow {
	return (&script{id: "150"}).state(0, 0, domain.Queued, "started").
		state(sec(12), domain.Starting, domain.Running, "desk and proxy up").
		note(sec(20), domain.PhaseCheckout, "shop-web: "+what).rows
}

func checkoutStep(t *testing.T, v runView) stepView {
	t.Helper()
	for _, s := range partOf(t, v, partSetup).Steps {
		if s.Name == "Check out example-org/shop-web" {
			return s
		}
	}
	t.Fatal("no Check out step for shop-web")
	return stepView{}
}

func TestACheckoutThatLeftOutSubmodulesGivesTheCommitAloneAndTheLeftOutWordsAsTheirOwnLine(t *testing.T) {
	rows := leftOutRows("main at c249b53befcf, " + leftOutWords)
	v := buildRun(perRepoTask(), rows, start.Add(time.Minute))
	if v.Facts.Ref != "main" || v.Facts.Commit != "c249b53befcf" {
		t.Errorf("the facts say %q at %q, want main at c249b53befcf alone", v.Facts.Ref, v.Facts.Commit)
	}
	if got, want := strings.Join(checkoutStep(t, v).Log, "|"), "main|at c249b53befcf|"+leftOutWords; got != want {
		t.Errorf("the checkout step logs %q, want %q", got, want)
	}
	if got := checkoutLine(v.Facts); got != "main at c249b53befcf" {
		t.Errorf("the bar says %q, want the ref and the hash alone", got)
	}
	if got := quietFacts(v); strings.Contains(got, "left out") {
		t.Errorf("the quiet line is %q, want no left-out words in it", got)
	}
	var html strings.Builder
	if err := runBody(v, "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	page := html.String()
	if !strings.Contains(page, `<span class="mo-mono">c249b53befcf</span>`) {
		t.Error("the Checked out fact does not hold the hash alone in its commit span")
	}
	if strings.Contains(page, "c249b53befcf, left out") || !strings.Contains(page, leftOutWords) {
		t.Error("the Checked out fact does not show the left-out words as a line of their own")
	}
}

func TestTheRunAPIGivesTheCommitAloneAndTheLeftOutNamesUnderTheirOwnKey(t *testing.T) {
	rows := leftOutRows("main at c249b53befcf, " + leftOutWords)
	for _, r := range jsonRepositoriesOf(perRepoTask(), rows) {
		if r.Repository != "github.com/example-org/shop-web" {
			continue
		}
		b, err := json.Marshal(r.Checkout)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"ref":"main","commit":"c249b53befcf","left_out":"protobuf-c/protobuf-c, ThrowTheSwitch/Unity"}`
		if string(b) != want {
			t.Errorf("the checkout is %s, want %s", b, want)
		}
		return
	}
	t.Fatal("no shop-web in the API")
}

func TestACheckoutThatLeftNothingOutDrawsAsItDid(t *testing.T) {
	v := buildRun(perRepoTask(), leftOutRows("main at c249b53befcf"), start.Add(time.Minute))
	if got, want := strings.Join(checkoutStep(t, v).Log, "|"), "main|at c249b53befcf"; got != want {
		t.Errorf("the checkout step logs %q, want %q", got, want)
	}
	var html strings.Builder
	if err := runBody(v, "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html.String(), "left out") {
		t.Error("a checkout that left nothing out shows left-out words")
	}
	for _, r := range jsonRepositoriesOf(perRepoTask(), leftOutRows("main at c249b53befcf")) {
		if b, _ := json.Marshal(r.Checkout); r.Checkout != nil && strings.Contains(string(b), "left_out") {
			t.Errorf("the checkout is %s, want no left_out key", b)
		}
	}
}

func TestAFailedCheckoutIsUnchangedByTheLeftOutWords(t *testing.T) {
	rows := (&script{id: "150"}).state(0, 0, domain.Queued, "started").
		note(sec(20), domain.PhaseCheckoutFailed, "shop-web: fatal: 403 at the door, left out of it").rows
	v := buildRun(perRepoTask(), rows, start.Add(time.Minute))
	if v.Facts.Failed != "fatal: 403 at the door, left out of it" || v.Facts.Commit != "" {
		t.Errorf("the facts are %+v, want the checkout failed with git's whole reason", v.Facts)
	}
}
