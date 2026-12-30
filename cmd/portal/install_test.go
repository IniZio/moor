package main

import (
	"net/http"
	"testing"
)

func TestInstallScriptNeedsNoSignInAndNamesThisPortalsBuildAndReleases(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(c *config) {
		c.build, c.publicURL = "1.0.0-nightly.9", "https://moor.example.com"
		c.runnerReleaseURL = "https://github.com/example-org/moor/releases/download"
	})
	a.do(get("", "/install.sh")).has(t, http.StatusOK,
		"https://github.com/example-org/moor/releases/download/v1.0.0-nightly.9",
		"moor-1.0.0-nightly.9-${os}-${arch}.tar.gz",
		"moor login -portal https://moor.example.com")
}

func TestInstallScriptOfAPortalWithNoReleaseAddressSaysItPublishesNoCommand(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(get("", "/install.sh")).has(t, http.StatusOK, "publishes no command yet")
}
