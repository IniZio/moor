package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestParseBoxName(t *testing.T) {
	for in, want := range map[string]domain.BoxName{"": domain.MainBox, "main": domain.MainBox, "web": "web", "api-2": "api-2", "a": "a", "abcdefghij0123456789": "abcdefghij0123456789"} {
		if got, err := domain.ParseBoxName(in); err != nil || got != want {
			t.Errorf("ParseBoxName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"Web", "1web", "-web", "web_1", "web.api", "abcdefghij0123456789x", " web", "desk", "relay", "proxy", "localhost"} {
		if got, err := domain.ParseBoxName(in); !errors.Is(err, domain.ErrBadBoxName) {
			t.Errorf("ParseBoxName(%q) = %q, %v; want ErrBadBoxName", in, got, err)
		}
	}
}

func TestABoxNameWritesMainAsNothingAndNamesItsPart(t *testing.T) {
	if f := domain.MainBox.Field(); f != "" {
		t.Errorf("main is written as %q, which a reader before named Boxes would refuse", f)
	}
	for name, part := range map[domain.BoxName]string{domain.MainBox: "box", "web": "box-web"} {
		if got := name.Part(); got != part {
			t.Errorf("%q.Part() = %q, want %q", name, got, part)
		}
		if back, ok := domain.BoxOfPart(part); !ok || back != name {
			t.Errorf("BoxOfPart(%q) = %q, %v; want %q", part, back, ok, name)
		}
		if back, err := domain.ParseBoxName(name.Field()); err != nil || back != name {
			t.Errorf("%q does not read back from its field: %q, %v", name, back, err)
		}
	}
}

func TestAPartThatIsNoBoxReadsAsNone(t *testing.T) {
	for _, part := range []string{"desk", "box-", "box-main", "box-Desk", "box-desk", "boxweb"} {
		if n, ok := domain.BoxOfPart(part); ok {
			t.Errorf("BoxOfPart(%q) = %q, want no Box", part, n)
		}
	}
}

func TestBoxStatesOfFoldsEachNameApart(t *testing.T) {
	rows := []domain.EventRow{
		boxRow(t, 1, `{"gen":1,"home_commit":"abc"}`),
		boxRow(t, 2, `{"name":"web","state":"starting"}`),
		boxRow(t, 3, `{"name":"api","state":"starting"}`),
		boxRow(t, 4, `{"name":"web","state":"failed","detail":"image pull failed"}`),
		boxRow(t, 5, `{"state":"stopped"}`),
		boxRow(t, 6, `{"name":"Bad","state":"ready"}`),
		boxRow(t, 7, `{"name":"api","state":"ready"}`),
	}
	want := []domain.NamedBox{
		{Name: domain.MainBox, State: domain.BoxStopped},
		{Name: "web", State: domain.BoxFailed, Detail: "image pull failed"},
		{Name: "api", State: domain.BoxReady},
	}
	got := domain.BoxStatesOf(rows)
	if len(got) != len(want) {
		t.Fatalf("BoxStatesOf = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Box %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if s, ok := domain.BoxStateOf(rows); !ok || s != domain.BoxStopped {
		t.Errorf("BoxStateOf = %q, %v; want main's stopped", s, ok)
	}
	if s, ok := domain.BoxStateOf(rows[1:2]); ok {
		t.Errorf("BoxStateOf of rows only about web = %q, want no state for main", s)
	}
}

func TestAFifthBoxMeetsFourLinesNamingTheBoxesTheTaskHas(t *testing.T) {
	got := domain.BoxLimitRefusal("e", []domain.BoxName{domain.MainBox, "web", "db", "api"})
	want := "moor refused box_start e\n" +
		"box e: this task already has 4 Boxes (main, web, db, api), stopped ones included, so it cannot make another\n" +
		"Narrowest line: none, 4 Boxes is the most one task may have\n" +
		"Use one of them: box_start NAME starts a stopped one with its files\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
