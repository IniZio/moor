package domain

import (
	"errors"
	"slices"
	"testing"
)

func TestTheVerdictIsTheResultLinesPassOrFailAndElseTheState(t *testing.T) {
	for _, c := range []struct {
		state State
		line  string
		want  string
	}{
		{Done, "Pass: the quick check printed nothing", "pass"},
		{Done, "fail. bash -n broke on deploy.sh", "fail"},
		{Done, "Ran the check", "done"},
		{Running, "", "running"},
	} {
		if got := Verdict(c.state, c.line); got != c.want {
			t.Errorf("Verdict(%s, %q) = %q, want %q", c.state, c.line, got, c.want)
		}
	}
}

func TestTheDeltaComparesTheArmsOnTheRowsThatHaveNumbers(t *testing.T) {
	row := func(arm TryArm, verdict string, tokens int64, minutes float64) TryRow {
		r := TryRow{TryTask: TryTask{Arm: arm}, Verdict: verdict, Minutes: minutes}
		if tokens > 0 {
			r.Usage = &Usage{Tokens: tokens}
		}
		return r
	}
	rows := []TryRow{
		row(ArmCand, "pass", 180_000, 6), row(ArmBase, "fail", 240_000, 8),
		row(ArmCand, "pass", 0, 4), row(ArmBase, "pass", 0, 6),
		row(ArmCand, "running", 0, -1), row(ArmBase, "pass", 0, -1),
	}
	if got, want := TryDelta(rows), "pass +0/3, tokens -25%, minutes -29%"; got != want {
		t.Errorf("delta %q, want %q", got, want)
	}
	if got, want := TryDelta(rows[2:4]), "pass +0/1, minutes -33%"; got != want {
		t.Errorf("delta with no tokens %q, want %q", got, want)
	}
}

func TestATryNeedsASpecAChangeAndABoundedBatch(t *testing.T) {
	ok := TryStart{Spec: "quick check", Cases: []string{"acme/shop"}, Change: HomeRefs{Ref: "drop-skill"}, N: 2}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	home := HomeRefs{Ref: "x"}
	for _, bad := range []TryStart{
		{Cases: ok.Cases, Change: home, N: 1},
		{Spec: "s", Cases: ok.Cases, N: 1},
		{Spec: "s", Cases: ok.Cases, Change: HomeRefs{}, N: 1},
		{Spec: "s", Change: home, N: 1},
		{Spec: "s", Cases: ok.Cases, Change: home, N: 9},
	} {
		if bad.Check() == nil {
			t.Errorf("%+v passed the check", bad)
		}
	}
	refs := ok.Change.(HomeRefs)
	if refs.At(ArmBase) != "" || refs.At(ArmCand) != "drop-skill" {
		t.Errorf("refs %q %q", refs.At(ArmCand), refs.At(ArmBase))
	}
	two := TryStart{Cases: []string{"a", "b"}, N: 2}
	want := []TryTask{{Arm: ArmCand, Case: "a"}, {Arm: ArmBase, Case: "a"}, {Arm: ArmCand, Case: "b"}, {Arm: ArmBase, Case: "b"}}
	if got := two.Plan(); !slices.Equal(got, append(want, want...)) {
		t.Errorf("plan %+v, want each run of each case on both arms, the candidate first", got)
	}
}

func TestATryChangesTheSpecOrTheHomeRefNeverBoth(t *testing.T) {
	for _, c := range []struct {
		in   TryFields
		want TryChange
	}{
		{TryFields{HomeRef: "drop-skill", BaseRef: "main"}, HomeRefs{Ref: "drop-skill", BaseRef: "main"}},
		{TryFields{SpecText: "name: x\n"}, SpecVersions{Text: "name: x\n"}},
		{TryFields{SpecVersion: 4, BaseVersion: 2}, SpecVersions{Version: 4, Base: 2}},
	} {
		if got, err := c.in.Change(); err != nil || got != c.want {
			t.Errorf("%+v read as %#v, %v, want %#v", c.in, got, err, c.want)
		}
	}
	for _, mixed := range []TryFields{{HomeRef: "x", SpecVersion: 2}, {BaseRef: "main", SpecText: "name: x\n"}, {HomeRef: "x", BaseVersion: 1}} {
		_, err := mixed.Change()
		var bad *BadTryError
		if !errors.As(err, &bad) || bad.Why != "a Try changes the home ref or the saved task, not both" {
			t.Errorf("%+v gave %v, want the one sentence", mixed, err)
		}
	}
}

func TestASpecTryHasOneCandidateAndAnotherBaseline(t *testing.T) {
	start := func(c SpecVersions) TryStart {
		return TryStart{Spec: "quick check", Cases: []string{"acme/shop"}, Change: c, N: 1}
	}
	for _, good := range []SpecVersions{{Text: "name: x\n"}, {Version: 3}, {Version: 3, Base: 2}, {Text: "name: x\n", Base: 1}} {
		if err := start(good).Check(); err != nil {
			t.Errorf("%+v: %v", good, err)
		}
	}
	for _, bad := range []SpecVersions{{}, {Text: "name: x\n", Version: 3}, {Version: 2, Base: 2}, {Version: -1}, {Version: 2, Base: -3}} {
		if start(bad).Check() == nil {
			t.Errorf("%+v passed the check", bad)
		}
	}
}

func TestASpecTryRunsAgainstTheLiveVersionUnlessItNamesABaseline(t *testing.T) {
	if got, err := (SpecVersions{Version: 3}).Over(5); err != nil || got.Base != 5 {
		t.Errorf("no baseline ran against v%d, %v, want the live v5", got.Base, err)
	}
	if got, err := (SpecVersions{Text: "name: x\n", Base: 2}).Over(5); err != nil || got.Base != 2 || got.Text != "name: x\n" {
		t.Errorf("a named baseline became %+v, %v", got, err)
	}
	var bad *BadTryError
	if _, err := (SpecVersions{Version: 5}).Over(5); !errors.As(err, &bad) {
		t.Errorf("the live version tried against itself gave %v", err)
	}
}
