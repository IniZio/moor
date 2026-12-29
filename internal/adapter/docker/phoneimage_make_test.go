package docker

import (
	"os"
	"strings"
	"testing"
)

// makeRule gives a Makefile variable's line or a target's recipe, read as text: running make would run the suite.
func makeRule(t *testing.T, start string) string {
	t.Helper()
	text, err := os.ReadFile("../../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(text), "\n"+start)
	if !ok {
		t.Fatalf("the Makefile has no %q", start)
	}
	rule, _, _ := strings.Cut(rest, "\n\n")
	return rule
}

// The phone image is 4.6 GB, so the images every Docker test shard builds leave it to TestBoxPhone.
func TestTheImagesEveryDockerShardBuildsLeaveOutThePhone(t *testing.T) {
	if line, _, _ := strings.Cut(makeRule(t, "IMAGES :="), "\n"); strings.Contains(line, "phone") {
		t.Errorf("make images builds the phone image for every Docker test shard: IMAGES%s", line)
	}
}

func TestTheReleasePushesThePhoneImageUnderItsVersion(t *testing.T) {
	if line, _, _ := strings.Cut(makeRule(t, "RELEASE_IMAGES :="), "\n"); !strings.Contains(line, "phone") {
		t.Errorf("RELEASE_IMAGES%s does not name the phone image", line)
	}
	recipe := makeRule(t, "release-images:")
	for _, want := range []string{"for i in $(RELEASE_IMAGES);", "phone:$(PHONE_VERSION)"} {
		if !strings.Contains(recipe, want) {
			t.Errorf("make release-images does not contain %q:\n%s", want, recipe)
		}
	}
}

func TestTestDockerRemovesThePhoneImageTestBoxPhoneBuilds(t *testing.T) {
	if recipe := makeRule(t, "test-docker-held:"); !strings.Contains(recipe, "$(RELEASE_IMAGES:%=$(IMAGE_PREFIX)%:$(IMAGE_TAG))") {
		t.Errorf("make test-docker does not remove the phone image after the run:\n%s", recipe)
	}
}
