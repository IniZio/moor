package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHeldLineStaysHeldUntilItsLineOutNote(t *testing.T) {
	held := domain.MessageData{Role: domain.RolePerson, Text: "skip it", Source: domain.SourceTyped, ID: "line-a", Held: domain.HeldStart}
	typed := domain.MessageData{Role: domain.RolePerson, Text: "typed at once", Source: domain.SourceTyped}
	rows := []domain.EventRow{rowOf(t, 1, domain.KindMessage, held), rowOf(t, 2, domain.KindMessage, typed)}
	if got := domain.HeldLines(rows); len(got) != 1 || got[0] != (domain.HeldLine{ID: "line-a", Text: "skip it", Waits: domain.HeldStart}) {
		t.Fatalf("held %+v", got)
	}
	rows = append(rows, rowOf(t, 3, domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, "line-a")}))
	if got := domain.HeldLines(rows); len(got) != 0 {
		t.Fatalf("held after its line-out note: %+v", got)
	}
}

func TestALineOutNoteBeforeItsLineStillClearsIt(t *testing.T) {
	held := domain.MessageData{Role: domain.RolePerson, Text: "skip it", Source: domain.SourceTyped, ID: "line-a", Held: domain.HeldScreen}
	rows := []domain.EventRow{rowOf(t, 4, domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, "line-a")}), rowOf(t, 5, domain.KindMessage, held)}
	if got := domain.HeldLines(rows); len(got) != 0 {
		t.Fatalf("held %+v", got)
	}
}
