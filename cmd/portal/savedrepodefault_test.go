package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// A saved task states its own access. The start form's Repository default saved as a task is the text read.
func TestSavingATaskWithTheRepositoryDefaultPickedStoresReadAndNoWordDefault(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	form := url.Values{"repository": {"github.com/example-org/shop-web"}, "prompt": {"Check licences"}, "name": {"Check licences"}, "starts": {"hand"}, "forge": {"default"}}
	mia.call(req{method: http.MethodPost, path: "/api/task-specs", form: form, headers: map[string]string{"HX-Request": "true"}}).has(t, http.StatusOK)
	v, err := r.app.store().LatestTaskSpec(context.Background(), "tasks/check-licences.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.Text, "[read]") || strings.Contains(v.Text, "default") || strings.Contains(v.Text, "push") {
		t.Errorf("the saved text does not give read alone:\n%s", v.Text)
	}
}
