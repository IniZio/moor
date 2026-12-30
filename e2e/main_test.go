package e2e

import (
	"os"
	"testing"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
)

// browserLeftOpenEndsAfter ends a browser whose run was killed before its close, which would keep redialling the gone
// portal's port.
const browserLeftOpenEndsAfter = "180000"

func TestMain(m *testing.M) {
	if err := os.Setenv("AGENT_BROWSER_IDLE_TIMEOUT_MS", browserLeftOpenEndsAfter); err != nil {
		panic(err)
	}
	dockertest.Main(m, removeBuilds)
}
