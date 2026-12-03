package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// Propose opens a pull request of the text as the App, from a branch named for the person the sign-in header named,
// who has no forge account to write with. The home's branch is never written. A branch whose file moved on is deleted,
// so a save over the newer text can start it again.
func (e homeEdits) Propose(ctx context.Context, who domain.Person, s web.HomeSave) (web.HomeSaved, error) {
	f, err := e.Open(ctx, s.Path)
	if err != nil {
		return web.HomeSaved{}, err
	}
	a, err := e.hub.adapter(ctx)
	if err != nil {
		return web.HomeSaved{}, err
	}
	repo := string(e.home.repo.Path)
	change := github.Change{
		Branch: personBranch(refSafe(string(who)), s.Path, s.Text), Base: f.Branch, Title: s.Message,
		Body:  "Saved from the portal's editor by " + string(who) + ", as the sign-in proxy named them.",
		Files: []github.ChangeFile{{Path: s.Path, Text: s.Text, BaseBlob: s.Base}},
	}
	page, err := a.OpenChange(ctx, repo, change)
	if errors.Is(err, domain.ErrConflict) {
		_ = a.DeleteBranch(ctx, repo, change.Branch)
	}
	if err != nil {
		return web.HomeSaved{}, fmt.Errorf("open a pull request on %s for %s: %w", repo, who, err)
	}
	return web.HomeSaved{Branch: change.Branch, PullRequest: page, Blob: gitBlob(s.Text)}, nil
}

// refSafe is a name as one segment of a branch name: lower case letters, digits and hyphens.
func refSafe(name string) string {
	out := strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(name)), "-")
	if out == "" {
		return "person"
	}
	return out
}
