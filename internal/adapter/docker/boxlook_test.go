package docker

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestALookReadsTheMemoryLimitOfAnExecTheKernelStoppedForIt(t *testing.T) {
	for out, want := range map[string]ExecLook{
		"137 12 805306368": {State: domain.ExecEnded, Code: 137, Bytes: 12, Memory: 805306368},
		"137 12":           {State: domain.ExecEnded, Code: 137, Bytes: 12},
		"running 3":        {State: domain.ExecRunning, Bytes: 3},
		"0 12 @330":        {State: domain.ExecEnded, Bytes: 12, Ran: 330 * time.Second},
		"137 12 805 @5":    {State: domain.ExecEnded, Code: 137, Bytes: 12, Memory: 805, Ran: 5 * time.Second},
	} {
		if got, ok := lookOf(out); !ok || got != want {
			t.Errorf("%q: %+v, %v, want %+v", out, got, ok, want)
		}
	}
	for _, out := range []string{"137 12 lots", "137", "a b c d", "0 12 @x", "@5"} {
		if got, ok := lookOf(out); ok {
			t.Errorf("%q read as %+v, want it refused", out, got)
		}
	}
}
