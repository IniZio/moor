package web

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// triesFake keeps Try 5 over saved task audit: one task of each arm, the candidate's on shop-web and the baseline's on docs-site.
type triesFake struct {
	HomeTries
}

func (triesFake) LoadTry(_ context.Context, id domain.TryID) (domain.HomeTry, error) {
	if id != 5 {
		return domain.HomeTry{}, domain.ErrNotFound
	}
	return domain.HomeTry{
		TryStart: domain.TryStart{Spec: "audit", Cases: []string{"example-org/shop-web"}, N: 1, Change: domain.SpecVersions{Version: 3, Base: 2}},
		ID:       5, Tasks: []domain.TryTask{{Task: "11", Arm: domain.ArmCand, Case: "example-org/shop-web"}, {Task: "12", Arm: domain.ArmBase, Case: "example-org/shop-web"}},
	}, nil
}

func (triesFake) TasksOfArm(context.Context, domain.TaskID) ([]domain.Task, error) { return nil, nil }

func (triesFake) Usages(context.Context, []domain.TaskID) (map[domain.TaskID]domain.Usage, error) {
	return map[domain.TaskID]domain.Usage{"11": {Steps: 7, Tokens: 1200}}, nil
}

func (triesFake) StateRows(context.Context, []domain.TaskID) (map[domain.TaskID][]domain.EventRow, error) {
	return nil, nil
}

type noRefused struct{ blockedIface }

func (noRefused) BlockedRequests(context.Context, domain.TaskID) ([]domain.BlockedRequest, error) {
	return nil, nil
}

type noWords struct{ Results }

func (noWords) ResultWords(context.Context, domain.TaskID) (domain.ResultWords, error) {
	return domain.ResultWords{}, nil
}

func TestTryReadGivesTheVerdictAndARowForEachTaskTheCallerSees(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.preload(t, "12", docsSite, "github.com/cy")
	g.versions["11"] = []domain.ResultVersion{{N: 1, Line: "pass: every case"}}
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.HomeTries, d.Results, d.Blocked = triesFake{}, noWords{}, noRefused{} })
	text, isErr := asPerson(t, srv, "mia.session", "try_read", map[string]any{"try": 5})
	for _, want := range []string{
		"try 5 on audit: spec v3 against v2\nruns per case and arm: 1\ndelta: pass +1/1\n",
		"example-org/shop-web\tcand\ttask 11\tpass\tsteps 7\ttokens 1200\t",
		"read the comparison: https://moor.test/tries/5\n",
	} {
		if isErr || !strings.Contains(text, want) {
			t.Errorf("error %v, missing %q in %q", isErr, want, text)
		}
	}
	if strings.Contains(text, "task 12") {
		t.Errorf("a task of docs-site, which mia does not see: %q", text)
	}
	if other, _ := asPerson(t, srv, "cy.session", "try_read", map[string]any{"try": 5}); strings.Contains(other, "task 11") || !strings.Contains(other, "task 12") {
		t.Errorf("cy sees docs-site only: %q", other)
	}
	if text, isErr := asPerson(t, srv, "mia.session", "try_read", map[string]any{"try": 99}); !isErr || text != "try 99 not found\n" {
		t.Errorf("a Try that is none: error %v, %q", isErr, text)
	}
}

func TestTryReadIsOfferedOnlyWithTries(t *testing.T) {
	g := newPersonRig()
	for _, with := range []bool{false, true} {
		srv := g.toolPortal(t, func(_ *Config, d *Deps) {
			if with {
				d.HomeTries = triesFake{}
			}
		})
		list, err := agent(t, srv, "mia.session").ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if offered := slices.Contains(toolsOf(t, list), "try_read"); offered != with {
			t.Errorf("with tries %v: try_read offered %v", with, offered)
		}
	}
}
