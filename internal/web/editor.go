package web

import (
	"context"
	"path"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// editorView is the editor of one home file: its name and links, the commit message offered, and why the person
// may not save, empty when they may.
type editorView struct {
	File                   HomeFile
	Title, Back, BackText  string
	Label, URL, HistoryURL string
	Message, ReadOnly      string
	// Proposes is a save that opens a pull request as the app, for a person the sign-in header names.
	Proposes       bool
	Login, SaveURL string
}

func (s *server) editorOf(ctx context.Context, f HomeFile) editorView {
	v := editorView{File: f, Title: path.Base(f.Path), Back: "/tasks", BackText: "All tasks", SaveURL: "/api/home/files/" + escapePath(f.Path)}
	v.Login, v.Proposes = saverOf(ctx)
	if repo, ok := setupRepo(f.Path); ok {
		v.Back, v.BackText = "/repositories/"+repo, strings.SplitN(repo, "/", 2)[1]
	}
	v.Message = "Update " + v.Title
	v.URL = s.homeURL(f.Path, domain.Commit(f.Branch))
	v.Label = fileLabel(v.URL, f.Path)
	if v.URL != "" {
		v.HistoryURL = strings.Replace(v.URL, "/blob/", "/commits/", 1)
	}
	v.ReadOnly = cannotSave(ctx, f.Repo)
	return v
}

// saverOf names who saves, and whether their save opens a pull request as the app.
func saverOf(ctx context.Context) (name string, proposes bool) {
	if a, ok := accountOf(ctx); ok {
		return "@" + a.Login, false
	}
	if who, ok := namedPerson(ctx); ok {
		return string(who), true
	}
	return "", false
}

// setupRepo reads the repository a file under repos/ belongs to, as host/owner/name.
func setupRepo(p string) (string, bool) {
	parts := strings.SplitN(p, "/", 5)
	if len(parts) < 5 || parts[0] != "repos" {
		return "", false
	}
	return strings.Join(parts[1:4], "/"), true
}
