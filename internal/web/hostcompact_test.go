package web

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var detailsBlock = regexp.MustCompile(`(?s)<details.*?</details>`)

// splitCan is a host row's html cut into what sits inside its details element and what sits outside it.
func splitCan(row string) (inside, outside string) {
	inside = strings.Join(detailsBlock.FindAllString(row, -1), "\n")
	return inside, detailsBlock.ReplaceAllString(row, "")
}

func canRow(t *testing.T, f domain.HostFacts) (inside, outside string) {
	t.Helper()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	m := domain.Machine{ID: "h1", Name: "devbox", PubKey: []byte("k"), Holder: "r", HeardAt: now, Can: &f}
	return splitCan(hostRowHTML(t, m, now))
}

var healthyFacts = domain.HostFacts{KVM: true, Tun: true, Processors: 4, CPUFloor: 2, UserManager: true, Linger: true}

func TestAHealthyHostRowSaysOnceInMutedWordsThatItLacksNothingAndShowsNoYesLineUntilOpened(t *testing.T) {
	t.Parallel()
	inside, outside := canRow(t, healthyFacts)
	if !strings.Contains(inside, `<summary class="mo-st-note mo-sv-muted">It can run tasks and lacks nothing the check reads.</summary>`) {
		t.Errorf("the details lack the muted summary sentence: %s", inside)
	}
	for _, line := range []string{"Docker answers for this user", "yes", "linger is on"} {
		if !strings.Contains(inside, line) {
			t.Errorf("the opened list lacks %q: %s", line, inside)
		}
		if strings.Contains(outside, line) {
			t.Errorf("a yes line %q shows outside the details: %s", line, outside)
		}
	}
	if strings.Contains(outside, "no</span>") || strings.Contains(outside, "mo-st-warn") {
		t.Errorf("a healthy host shows a lack outside the details: %s", outside)
	}
}

func TestAHostThatCannotRunATaskShowsItsStoppingLackOutsideTheDetailsInTheWarningColour(t *testing.T) {
	t.Parallel()
	f := healthyFacts
	f.KVM = false
	inside, outside := canRow(t, f)
	if !strings.Contains(inside, `<summary class="mo-st-note mo-st-warn">It cannot run a task: it lacks /dev/kvm.</summary>`) {
		t.Errorf("the summary does not say it cannot run a task in the warning colour: %s", inside)
	}
	if !strings.Contains(outside, "/dev/kvm is missing, and every Box is given it: turn on KVM") || !strings.Contains(outside, "mo-st-warn") {
		t.Errorf("the lack and its advice are not outside the details in the warning colour: %s", outside)
	}
	if strings.Contains(outside, "Docker answers") || strings.Contains(outside, "yes") {
		t.Errorf("a yes line shows outside the details: %s", outside)
	}
	if !strings.Contains(inside, "Docker answers for this user") {
		t.Errorf("the opened list lacks the yes lines: %s", inside)
	}
}

func TestAHostShortOfSomethingSaysSoMutedAndShowsOnlyThatLackOutsideTheDetails(t *testing.T) {
	t.Parallel()
	f := healthyFacts
	f.Linger = false
	inside, outside := canRow(t, f)
	if !strings.Contains(inside, `<summary class="mo-st-note mo-sv-muted">It can run tasks, short of linger.</summary>`) {
		t.Errorf("the summary is not the muted short sentence: %s", inside)
	}
	if !strings.Contains(outside, "linger is off: the runner stops when you log out") || strings.Contains(outside, "processors") {
		t.Errorf("outside the details is not just the lack of linger: %s", outside)
	}
}

func TestTheOpenListOfAHostRowKeepsItsOwnIdSoARedrawMatchesItAndStartsClosed(t *testing.T) {
	t.Parallel()
	inside, _ := canRow(t, healthyFacts)
	if !strings.Contains(inside, `<details id="can-h1"`) || regexp.MustCompile(`<details[^>]* open`).MatchString(inside) {
		t.Errorf("the details have no stable id or start open: %s", inside)
	}
}

func TestAHostWhoseRunnerReportsNothingHasTheOlderRunnerSentenceAndNoDetails(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	row := hostRowHTML(t, domain.Machine{ID: "h1", Name: "old", PubKey: []byte("k"), Holder: "r", HeardAt: now}, now)
	if !strings.Contains(row, olderRunner) || strings.Contains(row, "<details") {
		t.Errorf("an older runner's row: %s", row)
	}
}
