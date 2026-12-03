package docker

import (
	"testing"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
)

func TestMain(m *testing.M) { dockertest.Main(m) }
