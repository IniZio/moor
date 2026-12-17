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

const licenceAudit = `name: Licence audit
repositories: [example-org/shop-web]
on:
  schedule:
    - cron: "0 7 * * 3"
prompt: List the dependencies whose licence changed since the last audit.
`

// sweep is a saved task over many repositories, whose chip on Home has a long list of them to fit.
func sweep(name, prompt string) string {
	return "name: " + name + "\non:\n  workflow_dispatch:\nrepositories: [example-org/shop-web, example-org/shop-api, example-org/docs-site, example-org/infra-config, example-org/mobile-app, example-org/billing, example-org/design-system, example-org/data-pipeline]\nprompt: " + prompt + "\n"
}

// seedSavedTask saves the Dependency check saved task the scenes start from, once, two over many repositories, and a
// weekly Licence audit that Mia paused.
func seedSavedTask(ctx context.Context, db *store.Store, now time.Time) error {
	if err := seedSpecs(ctx, db, now); err != nil {
		return err
	}
	if err := db.PauseTaskSpec(ctx, domain.SavedSpecDir+"licence-audit.yaml", domain.SpecPause{By: "Mia", At: now.Add(-3 * time.Hour)}); err != nil {
		return fmt.Errorf("pause the licence audit: %w", err)
	}
	return nil
}

func seedSpecs(ctx context.Context, db *store.Store, now time.Time) error {
	for _, s := range []struct{ file, text string }{
		{"licence-audit.yaml", licenceAudit},
		{"dependency-check.yaml", dependencyCheck},
		{"cve-sweep.yaml", sweep("CVE sweep", "List the open advisories in each repository.")},
		{"release-notes.yaml", sweep("Release notes for every repository", "Write the release notes from the merged pull requests.")},
	} {
		file := domain.SavedSpecDir + s.file
		if _, err := db.LatestTaskSpec(ctx, file); !errors.Is(err, domain.ErrNotFound) {
			if err != nil {
				return err //nolint:wrapcheck // the store's own error
			}
			continue
		}
		w := domain.TaskSpecWrite{File: file, Text: s.text, Note: "seeded", By: "Ken", At: now.Add(-48 * time.Hour)}
		if _, err := db.SaveTaskSpec(ctx, w); err != nil {
			return fmt.Errorf("saved task: %w", err)
		}
	}
	return nil
}
