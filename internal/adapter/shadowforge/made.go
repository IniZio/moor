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
	now, err := g.refs(ctx, "refs/heads")
	if err != nil {
		return nil, err
	}
	var out []domain.ShadowBranch
	for ref, sha := range now {
		if g.seeded[ref] == sha {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/heads/")
		log, err := g.out(ctx, "log", "--format=%s", "HEAD.."+sha)
		if err != nil {
			return nil, err
		}
		b := domain.ShadowBranch{Name: name, SHA: sha}
		if log = strings.TrimSpace(log); log != "" {
			b.Subjects = strings.Split(log, "\n")
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// refs is each ref of the copy under prefixes, by its whole name, at its commit.
func (g *Git) refs(ctx context.Context, prefixes ...string) (map[string]string, error) {
	out, err := g.out(ctx, append([]string{"for-each-ref", "--format=%(refname) %(objectname)"}, prefixes...)...)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if ref, sha, ok := strings.Cut(line, " "); ok {
			refs[ref] = sha
		}
	}
	return refs, nil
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
			Number: p.number, Title: p.title, Head: p.head, Base: p.base, Body: p.body, Diff: diff, SHA: p.sha, Created: p.created,
			Comments: notesMade(p.comments), Reviews: notesMade(p.reviews),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out, nil
}

func notesMade(list []note) []domain.ShadowNote {
	var out []domain.ShadowNote
	for _, n := range list {
		out = append(out, domain.ShadowNote{ID: n.id, Body: n.body, State: n.state, At: n.at})
	}
	return out
}

// restore keeps pulls as the shadow's own, as a forge recreated mid-Try picks up the pull requests opened before,
// so reads of them answer and the next one is numbered after them.
func (f *Forge) restore(pulls []domain.ShadowPull) {
	f.mu.Lock()
	defer f.mu.Unlock()
	notes := func(list []domain.ShadowNote) []note {
		var out []note
		for _, n := range list {
			out = append(out, note{id: n.ID, body: n.Body, state: n.State, at: n.At})
			f.ids = max(f.ids, n.ID)
		}
		return out
	}
	for _, p := range pulls {
		f.pulls[p.Number] = &pull{
			number: p.Number, title: p.Title, body: p.Body, head: p.Head, base: p.Base, sha: p.SHA, created: p.Created,
			comments: notes(p.Comments), reviews: notes(p.Reviews),
		}
		f.next = max(f.next, p.Number)
	}
}
