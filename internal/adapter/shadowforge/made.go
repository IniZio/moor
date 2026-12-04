package shadowforge

import (
	"context"
	"sort"
	"strings"
)

// Branch is a branch a Try pushed or moved: its name and the subjects of its commits past the default branch,
// newest first.
type Branch struct {
	Name     string
	Subjects []string
}

// Pull is a pull request a Try opened.
type Pull struct {
	Number                  int
	Title, Head, Base, Body string
}

// Branches lists the branches the Try pushed since the seed, by name.
func (g *Git) Branches(ctx context.Context) ([]Branch, error) {
	now, err := g.heads(ctx)
	if err != nil {
		return nil, err
	}
	var out []Branch
	for name, sha := range now {
		if g.seeded[name] == sha {
			continue
		}
		log, err := g.out(ctx, "log", "--format=%s", "HEAD.."+sha)
		if err != nil {
			return nil, err
		}
		b := Branch{Name: name}
		if log = strings.TrimSpace(log); log != "" {
			b.Subjects = strings.Split(log, "\n")
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// heads is each branch of the copy at its commit.
func (g *Git) heads(ctx context.Context) (map[string]string, error) {
	out, err := g.out(ctx, "for-each-ref", "--format=%(refname:lstrip=2) %(objectname)", "refs/heads")
	if err != nil {
		return nil, err
	}
	heads := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if name, sha, ok := strings.Cut(line, " "); ok {
			heads[name] = sha
		}
	}
	return heads, nil
}

// Pulls lists the pull requests the Try opened, by number.
func (f *Forge) Pulls() []Pull {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Pull, 0, len(f.pulls))
	for _, p := range f.pulls {
		out = append(out, Pull{Number: p.number, Title: p.title, Head: p.head, Base: p.base, Body: p.body})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

// Diff is the diff of pull request n against its base, false when the Try opened no such pull request.
func (f *Forge) Diff(ctx context.Context, n int) (string, bool, error) {
	f.mu.Lock()
	p, ok := f.pulls[n]
	f.mu.Unlock()
	if !ok {
		return "", false, nil
	}
	diff, err := f.git.out(ctx, "diff", "refs/heads/"+p.base+"..."+p.sha)
	return diff, true, err
}
