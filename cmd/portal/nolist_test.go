package main

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

func TestAPortalWithNoGitHubAppWarnsOfNothingInTheBackground(t *testing.T) { //nolint:paralleltest // sets the process-wide log output
	logs := captureLog(t)
	a := newApp(t)
	a.close()
	if strings.Contains(logs.String(), "warm state") {
		t.Errorf("the log holds a warm state warning: %s", logs)
	}
}

func TestAScheduleTickWithNoRepositoryListYetFiresNothingAndFailsNot(t *testing.T) {
	t.Parallel()
	p, err := assemble(context.Background(), testConfig(t, pgtest.SchemaDSN(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	if err := p.events.Tick(context.Background(), monday); err != nil {
		t.Errorf("tick: %v", err)
	}
}
