package settings_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/settings"
)

func TestTheExampleTurnsNoPresetGroupOff(t *testing.T) {
	if strings.Contains(settings.InitialText, "\npreset_hosts:") {
		t.Error("the example sets preset_hosts, so a new group would not reach an organisation that saved it")
	}
}
