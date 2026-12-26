package yamlfile_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheSettingsNameHowManyDaysASavedSessionIsKept(t *testing.T) {
	for _, c := range []struct {
		text string
		days int
	}{{"session_days: 7\n", 7}, {"session_days: 365\n", 365}, {"session_days: 0\n", 0}, {"credentials: {}\n", 0}} {
		doc, err := yamlfile.ParseSettings([]byte(c.text))
		if err != nil || doc.Settings().SessionDays != c.days {
			t.Fatalf("%q reads %d, %v, want %d", c.text, doc.Settings().SessionDays, err, c.days)
		}
	}
	out, err := yamlfile.RenderSettings(domain.Settings{SessionDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := yamlfile.ParseSettings(out); err != nil || again.Settings().SessionDays != 14 {
		t.Fatalf("rendered %q read back as %d, %v", out, again.Settings().SessionDays, err)
	}
	if out, _ := yamlfile.RenderSettings(domain.Settings{}); strings.Contains(string(out), "session_days") {
		t.Errorf("settings with no days render %q", out)
	}
}

func TestSessionDaysOutOfBoundsOrNotANumberAreRefused(t *testing.T) {
	for _, bad := range []string{"session_days: -1\n", "session_days: 366\n", "session_days: forever\n", "session_days: 2.5\n", "session_days: [7]\n"} {
		_, err := yamlfile.ParseSettings([]byte(bad))
		if err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

func TestTheSettingsSchemaDocumentsSessionDays(t *testing.T) {
	raw, err := json.Marshal(yamlfile.SettingsSchema())
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"session_days", `"default":30`, `"maximum":365`} {
		if !strings.Contains(text, want) {
			t.Errorf("the settings schema does not mention %q", want)
		}
	}
}
