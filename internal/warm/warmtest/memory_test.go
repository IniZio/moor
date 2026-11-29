package warmtest_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain/storetest"
	"github.com/IniZio/moor/internal/warm/warmtest"
)

func TestTheMemoryStorePassesTheWarmContract(t *testing.T) {
	storetest.RunWarm(t, func(*testing.T) storetest.WarmStore { return warmtest.NewMemory() })
}
