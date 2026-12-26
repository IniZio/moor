package docker

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestALookReadsTheMemoryLimitOfAnExecTheKernelStoppedForIt(t *testing.T) {
	for out, want := range map[string]ExecLook{
		"137 12 805306368": {State: domain.ExecEnded, Code: 137, Bytes: 12, Memory: 805306368},
		"137 12":           {State: domain.ExecEnded, Code: 137, Bytes: 12},
		"running 3":        {State: domain.ExecRunning, Bytes: 3},
	} {
		if got, ok := lookOf(out); !ok || got != want {
			t.Errorf("%q: %+v, %v, want %+v", out, got, ok, want)
		}
	}
	for _, out := range []string{"137 12 lots", "137", "a b c d"} {
		if got, ok := lookOf(out); ok {
			t.Errorf("%q read as %+v, want it refused", out, got)
		}
	}
}
