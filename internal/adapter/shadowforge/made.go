package shadowforge

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// maxDiff bounds the diff Made keeps of each pull request.
const maxDiff = 1 << 20

// Made is what the Try made on its shadow: the branches it pushed and the pull requests it opened, each with its
// diff, comments and reviews.
func (sh *Shadow) Made(ctx context.Context) (domain.ShadowMade, error) {
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	return sh.made(ctx)
}

func (sh *Shadow) made(ctx context.Context) (domain.ShadowMade, error) {
	branches, err := sh.git.Branches(ctx)
	if err != nil {
		return domain.ShadowMade{}, err
	}
	pulls, err := sh.forge.pullsMade(ctx)
	return domain.ShadowMade{Branches: branches, Pulls: pulls}, err
}

// Branches lists the branches the Try pushed since the seed, by name, and each it wrote before, wherever it is now.
// A branch's subjects are the commits the Try pushed there that the seed lacks, newest first, whichever branch it is.
func (g *Git) Branches(ctx context.Context) ([]domain.ShadowBranch, error) {
	now, err := g.refs(ctx, "refs/heads")
	if err != nil {
		return nil, err
	}
	var out []domain.ShadowBranch
	for ref, sha := range now {
		if g.seeded[ref] == sha && !g.wrote[ref] {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/heads/")
		log, err := g.pushed(ctx, sha)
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

// pushed is the subjects of the commits reachable from sha that the seed lacks, newest first. The seed's commits go to
// git on its standard input, as a seed may hold thousands.
func (g *Git) pushed(ctx context.Context, sha string) (string, error) {
	var in strings.Builder
	in.WriteString(sha + "\n")
	for _, seeded := range slices.Sorted(maps.Values(g.seeded)) {
		in.WriteString("^" + seeded + "\n")
	}
	return g.outStdin(ctx, in.String(), "log", "--format=%s", "--stdin")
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

// replace makes pulls the shadow's every pull request, as the stored copy has them, so reads of them answer and the
// next one is numbered after them and after newest. When numbered is false the forge asks GitHub for its newest
// issue at its first pull request, as a copy with no seed does.
func (f *Forge) replace(pulls []domain.ShadowPull, newest int, numbered bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls, f.ids, f.next, f.numbered = map[int]*pull{}, 0, newest, numbered || len(pulls) > 0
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
