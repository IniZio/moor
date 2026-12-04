package shadowforge

import (
	"context"
	"sort"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// maxDiff bounds the diff Made keeps of each pull request.
const maxDiff = 1 << 20

// Made is what the Try made on its shadow: the branches it pushed and the pull requests it opened, each with its
// diff, comments and reviews.
func (sh *Shadow) Made(ctx context.Context) (domain.ShadowMade, error) {
	branches, err := sh.git.Branches(ctx)
	if err != nil {
		return domain.ShadowMade{}, err
	}
	pulls, err := sh.forge.pullsMade(ctx)
	return domain.ShadowMade{Branches: branches, Pulls: pulls}, err
}

// Branches lists the branches the Try pushed since the seed, by name.
func (g *Git) Branches(ctx context.Context) ([]domain.ShadowBranch, error) {
	now, err := g.heads(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.ShadowBranch
	for name, sha := range now {
		if g.seeded[name] == sha {
			continue
		}
		log, err := g.out(ctx, "log", "--format=%s", "HEAD.."+sha)
		if err != nil {
			return nil, err
		}
		b := domain.ShadowBranch{Name: name}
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

// pullsMade lists the pull requests the Try opened, by number.
func (f *Forge) pullsMade(ctx context.Context) ([]domain.ShadowPull, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.ShadowPull, 0, len(f.pulls))
	for _, p := range f.pulls {
		diff, err := f.git.out(ctx, "diff", "refs/heads/"+p.base+"..."+p.sha)
		if err != nil {
			return nil, err
		}
		if len(diff) > maxDiff {
			diff = diff[:maxDiff] + "\n[the diff is cut at 1 MiB]\n"
		}
		out = append(out, domain.ShadowPull{
			Number: p.number, Title: p.title, Head: p.head, Base: p.base, Body: p.body, Diff: diff,
			Comments: notesMade(p.comments), Reviews: notesMade(p.reviews),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out, nil
}

func notesMade(list []note) []domain.ShadowNote {
	var out []domain.ShadowNote
	for _, n := range list {
		out = append(out, domain.ShadowNote{Body: n.body, State: n.state})
	}
	return out
}
