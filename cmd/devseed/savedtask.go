package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

const dependencyCheck = `name: Dependency check
repositories: [example-org/shop-web, example-org/shop-api]
on:
  workflow_dispatch:
  schedule:
    - {cron: "0 9 * * 1", timezone: Asia/Hong_Kong}
permissions:
  forge:
    ".": [read, push, pull_request]
  hosts:
    - registry.npmjs.org
    - api.osv.dev: ["POST /v1/query"]
prompt: |
  List the dependencies with known vulnerabilities or a major version behind.
  Upgrade the ones whose tests still pass, one commit each, and open one
  pull request. Publish a result page with a table: package, from, to, why.
`

// seedSavedTask saves the Dependency check saved task the scenes start from, once.
func seedSavedTask(ctx context.Context, db *store.Store, now time.Time) error {
	const file = domain.SavedSpecDir + "dependency-check.yaml"
	if _, err := db.LatestTaskSpec(ctx, file); !errors.Is(err, domain.ErrNotFound) {
		return err //nolint:wrapcheck // nil when it is there already
	}
	w := domain.TaskSpecWrite{File: file, Text: dependencyCheck, Note: "seeded", By: "Ken", At: now.Add(-48 * time.Hour)}
	if _, err := db.SaveTaskSpec(ctx, w); err != nil {
		return fmt.Errorf("saved task: %w", err)
	}
	return nil
}
