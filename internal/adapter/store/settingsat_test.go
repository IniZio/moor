package store

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestSettingsAtReadsOneVersionWhateverTheNewestIsAndNamesAVersionThatWasNeverSaved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	for base, text := range []string{"rules: {}\n", "rules: {a: {hosts: [a.example.com]}}\n", "rules: {b: {hosts: [b.example.com]}}\n"} {
		if _, err := s.SaveSettings(ctx, domain.SettingsWrite{Base: base, Text: text, Note: "n", By: "mia", At: specAt}); err != nil {
			t.Fatalf("save v%d: %v", base+1, err)
		}
	}
	v, err := s.SettingsAt(ctx, 2)
	if err != nil || v.N != 2 || v.Text != "rules: {a: {hosts: [a.example.com]}}\n" || v.SavedBy != "mia" || !v.SavedAt.Equal(specAt) {
		t.Errorf("version 2 is %+v (%v), want its own text and not the newest's", v, err)
	}
	for _, n := range []int{0, 4} {
		if _, err := s.SettingsAt(ctx, n); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("version %d: %v, want ErrNotFound", n, err)
		}
	}
}
