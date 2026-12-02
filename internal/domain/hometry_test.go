package domain

import (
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

func TestATryNeedsASpecARefAndABoundedBatch(t *testing.T) {
	ok := TryStart{Spec: "quick check", Cases: []string{"acme/shop"}, HomeRef: "drop-skill", N: 2}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []TryStart{{Cases: ok.Cases, HomeRef: "x", N: 1}, {Spec: "s", Cases: ok.Cases, N: 1}, {Spec: "s", HomeRef: "x", N: 1}, {Spec: "s", Cases: ok.Cases, HomeRef: "x", N: 9}} {
		if bad.Check() == nil {
			t.Errorf("%+v passed the check", bad)
		}
	}
	if ok.Ref(ArmBase) != "" || ok.Ref(ArmCand) != "drop-skill" {
		t.Errorf("refs %q %q", ok.Ref(ArmCand), ok.Ref(ArmBase))
	}
	two := TryStart{Cases: []string{"a", "b"}, N: 2}
	want := []TryTask{{Arm: ArmCand, Case: "a"}, {Arm: ArmBase, Case: "a"}, {Arm: ArmCand, Case: "b"}, {Arm: ArmBase, Case: "b"}}
	if got := two.Plan(); !slices.Equal(got, append(want, want...)) {
		t.Errorf("plan %+v, want each run of each case on both arms, the candidate first", got)
	}
}
