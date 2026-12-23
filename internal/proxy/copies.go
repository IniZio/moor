package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// CopyStore is the stored copy of one repository of the task's arm run, which every proxy of the arm loads and saves
// to. It is shadowforge's Store, named here so the proxy does not import that package.
type CopyStore interface {
	// Load is the stored copy, and true when its version is above after.
	Load(ctx context.Context, after int64) (saved domain.CopySaved, newer bool, err error)
	// Save stores c as the version after read, and gives it. It gives a *domain.CopyMovedError when the stored version
	// is not read, and domain.ErrShadowShrinks when c lacks something the stored copy has.
	Save(ctx context.Context, read int64, c domain.CopySaved) (version int64, err error)
}

// portalCopy is the stored copy of one repository, kept by the portal.
type portalCopy struct {
	p    *Proxy
	path string
}

// copies is the stored copy of repo, reached through the portal's copy routes.
func (p *Proxy) copies(repo domain.Repo) CopyStore { return &portalCopy{p: p, path: p.copyPath(repo)} }

// copyPath is the portal's copy route of repo for the proxy's task.
func (p *Proxy) copyPath(repo domain.Repo) string {
	segs := []string{url.PathEscape(string(repo.Host))}
	for s := range strings.SplitSeq(string(repo.Path), "/") {
		segs = append(segs, url.PathEscape(s))
	}
	return "/internal/tasks/" + url.PathEscape(p.cfg.Task) + "/copies/" + strings.Join(segs, "/")
}

func (c *portalCopy) Load(ctx context.Context, after int64) (domain.CopySaved, bool, error) {
	var in wire.Copy
	switch code, err := c.p.exchange(ctx, http.MethodGet, c.path+"?after="+strconv.FormatInt(after, 10), nil, &in); {
	case err != nil:
		return domain.CopySaved{}, false, err
	case code == http.StatusNoContent:
		return domain.CopySaved{}, false, nil
	case code != http.StatusOK:
		return domain.CopySaved{}, false, fmt.Errorf("portal %s: answered %d", c.path, code)
	}
	return copyOf(in), true, nil
}

func (c *portalCopy) Save(ctx context.Context, read int64, saved domain.CopySaved) (int64, error) {
	var out wire.CopyVersion
	code, err := c.p.exchange(ctx, http.MethodPut, c.path, copyWire(read, saved), &out)
	var refused *refusedError
	switch {
	case errors.As(err, &refused) && refused.code == http.StatusConflict:
		var moved wire.CopyVersion
		if json.Unmarshal(refused.body, &moved) != nil {
			return 0, err
		}
		return 0, &domain.CopyMovedError{Stored: moved.Version}
	case errors.As(err, &refused) && refused.code == http.StatusUnprocessableEntity:
		return 0, fmt.Errorf("portal %s: %w", c.path, domain.ErrShadowShrinks)
	case err != nil:
		return 0, err
	case code != http.StatusOK:
		return 0, fmt.Errorf("portal %s: answered %d", c.path, code)
	}
	return out.Version, nil
}

// copyWire is c as a save of the version read.
func copyWire(read int64, c domain.CopySaved) wire.Copy {
	out := wire.Copy{Version: read, ShadowMade: wire.ShadowMade{Branches: []wire.ShadowBranch{}, Pulls: []wire.ShadowPull{}, Bundle: c.Bundle}}
	if c.Seeded != nil {
		out.Seeded = &wire.CopySeed{Refs: make(map[string]string, len(c.Seeded.Refs)), Newest: c.Seeded.Newest}
		for ref, sha := range c.Seeded.Refs {
			out.Seeded.Refs[ref] = string(sha)
		}
	}
	for _, b := range c.Made.Branches {
		out.Branches = append(out.Branches, wire.ShadowBranch{Name: b.Name, SHA: b.SHA, Subjects: b.Subjects})
	}
	notes := func(list []domain.ShadowNote) []wire.ShadowNote {
		var w []wire.ShadowNote
		for _, n := range list {
			w = append(w, wire.ShadowNote{ID: n.ID, Body: n.Body, State: n.State, At: n.At})
		}
		return w
	}
	for _, pr := range c.Made.Pulls {
		out.Pulls = append(out.Pulls, wire.ShadowPull{
			Number: pr.Number, Title: pr.Title, Head: pr.Head, Base: pr.Base, Body: pr.Body, Diff: pr.Diff, SHA: pr.SHA, Created: pr.Created,
			Comments: notes(pr.Comments), Reviews: notes(pr.Reviews),
		})
	}
	return out
}

// copyOf is the stored copy the portal sent.
func copyOf(in wire.Copy) domain.CopySaved {
	c := domain.CopySaved{Version: in.Version, Bundle: in.Bundle}
	if in.Seeded != nil {
		c.Seeded = &domain.CopySeed{Refs: make(map[string]domain.Commit, len(in.Seeded.Refs)), Newest: in.Seeded.Newest}
		for ref, sha := range in.Seeded.Refs {
			c.Seeded.Refs[ref] = domain.Commit(sha)
		}
	}
	for _, b := range in.Branches {
		c.Made.Branches = append(c.Made.Branches, domain.ShadowBranch{Name: b.Name, SHA: b.SHA, Subjects: b.Subjects})
	}
	notes := func(list []wire.ShadowNote) []domain.ShadowNote {
		var out []domain.ShadowNote
		for _, n := range list {
			out = append(out, domain.ShadowNote{ID: n.ID, Body: n.Body, State: n.State, At: n.At})
		}
		return out
	}
	for _, pr := range in.Pulls {
		c.Made.Pulls = append(c.Made.Pulls, domain.ShadowPull{
			Number: pr.Number, Title: pr.Title, Head: pr.Head, Base: pr.Base, Body: pr.Body, Diff: pr.Diff, SHA: pr.SHA, Created: pr.Created,
			Comments: notes(pr.Comments), Reviews: notes(pr.Reviews),
		})
	}
	return c
}
