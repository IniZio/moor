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

func TestATryChangesTheHomeRefTheSavedTaskOrBothAtOnce(t *testing.T) {
	both := SpecVersions{Text: "name: x\n", Base: 2, AtHome: HomeRefs{Ref: "cases-json", BaseRef: "main"}}
	for _, c := range []struct {
		in   TryFields
		want TryChange
	}{
		{TryFields{HomeRef: "drop-skill", BaseRef: "main"}, HomeRefs{Ref: "drop-skill", BaseRef: "main"}},
		{TryFields{SpecText: "name: x\n"}, SpecVersions{Text: "name: x\n"}},
		{TryFields{SpecVersion: 4, BaseVersion: 2}, SpecVersions{Version: 4, Base: 2}},
		{TryFields{HomeRef: "cases-json", BaseRef: "main", SpecText: "name: x\n", BaseVersion: 2}, both},
		{TryFields{HomeRef: "x", SpecVersion: 2}, SpecVersions{Version: 2, AtHome: HomeRefs{Ref: "x"}}},
	} {
		if got := c.in.Change(); got != c.want {
			t.Errorf("%+v read as %#v, want %#v", c.in, got, c.want)
		}
	}
}

func TestAReaderAsksATryChangeWhatItChangesNotWhichTypeItIs(t *testing.T) {
	for name, c := range map[string]struct {
		change     TryChange
		home, spec bool
	}{
		"home refs":   {HomeRefs{Ref: "x"}, true, false},
		"a draft":     {SpecVersions{Text: "name: x\n"}, false, true},
		"a version":   {SpecVersions{Version: 3, Base: 2}, false, true},
		"both":        {SpecVersions{Version: 3, AtHome: HomeRefs{Ref: "x", BaseRef: "main"}}, true, true},
		"a base only": {SpecVersions{Version: 3, AtHome: HomeRefs{BaseRef: "main"}}, true, true},
	} {
		_, home := c.change.HomeChange()
		_, spec := c.change.SavedChange()
		if home != c.home || spec != c.spec {
			t.Errorf("%s: changes the home %v and the saved task %v, want %v and %v", name, home, spec, c.home, c.spec)
		}
	}
}

func TestATryOfASavedTaskAndAHomeRefStartsAndNamesWhatIsMissing(t *testing.T) {
	start := func(c TryChange) TryStart {
		return TryStart{Spec: "quick check", Cases: []string{"acme/shop"}, Change: c, N: 1}
	}
	for _, good := range []SpecVersions{
		{Text: "name: x\n", AtHome: HomeRefs{Ref: "cases-json"}},
		{Version: 3, Base: 2, AtHome: HomeRefs{Ref: "cases-json", BaseRef: "main"}},
	} {
		if err := start(good).Check(); err != nil {
			t.Errorf("%+v: %v", good, err)
		}
	}
	for name, c := range map[string]struct {
		change   TryChange
		arg, why string
	}{
		"a base ref and no ref":   {SpecVersions{Text: "name: x\n", AtHome: HomeRefs{BaseRef: "main"}}, "home_ref", "name the home ref to try"},
		"a ref and no saved task": {HomeRefs{}, "home_ref", "name the home ref to try"},
		"a ref, text and version": {SpecVersions{Text: "name: x\n", Version: 3, AtHome: HomeRefs{Ref: "x"}}, "spec_text", "give the candidate saved task as text or as a saved version, one of the two"},
	} {
		var bad *BadTryError
		if err := start(c.change).Check(); !errors.As(err, &bad) || bad.Arg != c.arg || bad.Why != c.why {
			t.Errorf("%s: %v, want %s: %s", name, err, c.arg, c.why)
		}
	}
}

// A start sent again with a key is the same Try only when its digest is the same, so a saved task Try that names no
// home must keep the digest it had before a Try could name both.
func TestTheDigestOfATryThatNamesNoHomeIsWhatItWasBeforeATryCouldNameBoth(t *testing.T) {
	s := TryStart{Spec: "quick check", Cases: []string{"acme/shop"}, Change: SpecVersions{Text: "name: x\n", Base: 2}, N: 1, Inputs: map[string]string{"a": "b"}}
	if got, want := s.Digest(), "487768d3b1770df2a6ac8776c06781b66f61c7ad5169d13d2a7b7c21abafb733"; got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
	h := TryStart{Spec: "quick check", Cases: []string{"acme/shop"}, Change: HomeRefs{Ref: "r", BaseRef: "main"}, N: 1}
	if got, want := h.Digest(), "6750bcf60b9d7ea69a27c6b3ea5ad28af0240d1fa53aad814525164b65945f03"; got != want {
		t.Errorf("home digest %s, want %s", got, want)
	}
	s.Change = SpecVersions{Text: "name: x\n", Base: 2, AtHome: HomeRefs{Ref: "r"}}
	if s.Digest() == "487768d3b1770df2a6ac8776c06781b66f61c7ad5169d13d2a7b7c21abafb733" {
		t.Error("naming a home ref left the digest as it was, so a key could start a different Try")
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
