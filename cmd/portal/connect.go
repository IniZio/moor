package main

import (
	"log/slog"
	"strings"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/signin"
	"github.com/IniZio/moor/internal/web"
)

// newConnect is how people link their GitHub account, through the GitHub App's user authorization. It takes the App's
// client id and secret from the sign-in's own settings (PORTAL_GITHUB_CLIENT_ID and PORTAL_GITHUB_CLIENT_SECRET), the
// App the portal signs in with under GitHub sign-in and the same App under another, and the portal's public address
// for its callback, which the App must list. It is nil without all three, and Your keys then says connecting is not
// set up.
func newConnect(cfg config, db *store.Store, box *secretbox.Box) web.Connect {
	gh := cfg.signIn.github
	if gh.ClientID == "" || gh.ClientSecret == "" || cfg.publicURL == "" {
		return nil
	}
	gh.RedirectURL = strings.TrimSuffix(cfg.publicURL, "/") + web.ConnectCallbackPath
	id, err := github.NewIdentity(gh)
	if err != nil {
		slog.Warn("connect: GitHub accounts cannot be connected", "err", err)
		return nil
	}
	return signin.NewConnect(id, db, box, cfg.signIn.now())
}
