package settings_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

func TestTheExampleNamesEveryPresetGroupAndTurnsNoneOff(t *testing.T) {
	for _, g := range domain.PresetGroups() {
		if !strings.Contains(settings.InitialText, " "+string(g)+",") && !strings.Contains(settings.InitialText, " "+string(g)+".") {
			t.Errorf("the example does not name the preset group %s", g)
		}
	}
	if strings.Contains(settings.InitialText, "\npreset_hosts:") {
		t.Error("the example sets preset_hosts, so a new group would not reach an organisation that saved it")
	}
}
