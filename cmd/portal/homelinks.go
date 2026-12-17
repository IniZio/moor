package main

import (
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// homeLinks says where the organisation's home files are on the home's forge, which only GitHub is today.
type homeLinks struct {
	repo  domain.Repo
	forge *github.Adapter
}

func (h homeLinks) FileURL(file string, commit domain.Commit) (string, bool) {
	return h.forge.FileURL(h.repo, commit, file)
}

// HomePage is the home repository's name and its page, which only a GitHub repository has.
func (h homeLinks) HomePage() (string, string) {
	if h.repo.Host != domain.DefaultRepoHost {
		return "", ""
	}
	return string(h.repo.Path), "https://" + string(h.repo.Host) + "/" + string(h.repo.Path)
}

// homeFiles links the files of a home fetched from a repository, and gives nil for a folder or no home, which have no page.
func homeFiles(cfg config) web.HomeFiles {
	if !cfg.home.repo.Complete() {
		return nil
	}
	return homeLinks{repo: cfg.home.repo, forge: &github.Adapter{}}
}
