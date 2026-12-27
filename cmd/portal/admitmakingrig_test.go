package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// adminTools is a submodule of shop-web that the App is not installed on.
var adminTools = domain.Repo{Host: "github.com", Path: "example-org/admin-tools"}

// taskOne reads task 1, the first this portal numbers, and fails when it is not there.
func taskOne(r *hookRig) error {
	_, db := r.tasks()
	if _, err := db.Load(context.Background(), "1"); err != nil {
		return fmt.Errorf("task 1: %w", err)
	}
	return nil
}

func withAdminToolsDeclared(t *testing.T) *hookRig {
	t.Helper()
	r := readRig(t)
	r.declare("example-org/shop-web", shopDefault, "../ui-kit.git", "../admin-tools.git")
	r.fake.SetPrivate(string(adminTools.Path))
	return r
}

func TestAPullRequestOnARepositoryWithASubmoduleTheAppIsNotInstalledOnStartsNoTaskAndTheDeliverySaysWhy(t *testing.T) {
	t.Parallel()
	r := withAdminToolsDeclared(t)
	got := r.hook("d-1", "opened", "5f0e2b19c4d7")
	why := domain.SubmodulesNotInstalled(shopWeb, []domain.Repo{adminTools})
	if len(got.Tasks) != 0 || !strings.Contains(got.Outcome, "passed over") || !strings.Contains(got.Outcome, why) {
		t.Fatalf("the delivery started %v with the outcome %q, want no task and %q", got.Tasks, got.Outcome, why)
	}
	if err := taskOne(r); err == nil {
		t.Error("the refused event made task 1")
	}
}

func TestAPersonsStartOnARepositoryWithASubmoduleTheAppIsNotInstalledOnIsRefusedWithTheSentenceAndMakesNoTask(t *testing.T) {
	t.Parallel()
	r := withAdminToolsDeclared(t)
	why := domain.SubmodulesNotInstalled(shopWeb, []domain.Repo{adminTools})
	r.do(startJSON("Mia", "example-org/shop-web", "Read the code")).has(t, http.StatusUnprocessableEntity, why)
	if err := taskOne(r); err == nil {
		t.Error("the refused start made task 1")
	}
}
