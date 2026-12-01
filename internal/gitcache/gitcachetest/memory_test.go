package gitcachetest_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain/storetest"
	"github.com/IniZio/moor/internal/gitcache/gitcachetest"
)

func TestMemoryPassesTheGitMirrorContract(t *testing.T) {
	storetest.RunGitMirrors(t, func(*testing.T) storetest.GitMirrorStore { return gitcachetest.NewMemory() })
}
