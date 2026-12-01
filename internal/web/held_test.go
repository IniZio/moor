package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHeldPartSaysWhatItWaitsForNotThatItRuns(t *testing.T) {
	v := runView{Tag: "waiting for the usage limit", Parts: []partView{
		{Name: "Set up", Mark: domain.GroupDone, Head: "done in 27s"},
		{Name: "Agent", Mark: domain.GroupRunning, Head: "running for 9m 14s"},
	}}
	v.markHeld()
	if v.Parts[0].Head != "done in 27s" || v.Parts[1].Head != "waiting for the usage limit" || v.Parts[1].Mark != groupWaiting {
		t.Errorf("parts %+v", v.Parts)
	}
}
