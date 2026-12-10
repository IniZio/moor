package web

import (
	"context"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

type lockRow struct {
	Field, Value, Other string
	Changed             bool
}

// lockView is the task's lock on the Run page: a one-line digest, its fields, and their values in the task named
// With when the person asked for a diff. Diff says how many fields differ, or why there is nothing to diff with.
type lockView struct {
	Line string
	Rows []lockRow
	With string
	Diff string
}

// lockFields reads a lock's fields in the order the Run page lists them. A field the lock left empty shows why.
func lockFields(l domain.Lock) [][2]string {
	or := func(v, key string) string {
		if v != "" {
			return v
		}
		if why, ok := l.Unknown[key]; ok {
			return "not known: " + why
		}
		return "none"
	}
	home := or(l.Home.Short(), "home")
	if why := l.Unknown["home"]; why != "" && l.Home != "" {
		home += ", " + why
	}
	var images []string
	for _, im := range [][2]string{{"box", l.Images.Box}, {"desk", l.Images.Desk}, {"relay", l.Images.Relay}, {"proxy", l.Images.Proxy}} {
		if im[1] != "" {
			images = append(images, im[0]+" "+im[1])
		}
	}
	return [][2]string{
		{"repos", or(repoTexts(l), "repos")},
		{"home", home},
		{"skills", or(strings.Join(l.Skills, ", "), "skills")},
		{"contract", or(l.Contract, "contract")},
		{"box image", or(l.BoxImage, "box_image")},
		{"images", or(strings.Join(images, ", "), "images")},
		{"runner", or(l.Runner, "runner")},
		{"agent", or(l.Harness, "harness")},
		{"model", or(l.Model, "model")},
		{"settings", or(l.Settings, "settings")},
		{"repository settings", or(l.RepoSpec, "repo_spec")},
		{"hosts", or(strings.Join(l.Hosts, "; "), "hosts")},
	}
}

// repoTexts names each repository of l with its commit, or why its commit is not known.
func repoTexts(l domain.Lock) string {
	repos := make([]string, len(l.Repos))
	for i, r := range l.Repos {
		repos[i] = r.Repo
		if r.Commit != "" {
			repos[i] += "@" + r.Commit.Short()
		} else if why, ok := l.Unknown[domain.CommitKey(r.Repo)]; ok {
			repos[i] += ", " + why
		}
	}
	return strings.Join(repos, "; ")
}

func lockLine(l domain.Lock) string {
	var parts []string
	for _, r := range l.Repos {
		name := r.Repo[strings.LastIndex(r.Repo, "/")+1:]
		if r.Commit != "" {
			name += "@" + r.Commit.Short()
		}
		parts = append(parts, name)
	}
	if l.Home != "" {
		parts = append(parts, "home@"+l.Home.Short())
	}
	if l.Runner != "" {
		parts = append(parts, "runner "+l.Runner)
	}
	if l.Model != "" {
		parts = append(parts, l.Model)
	}
	return strings.Join(parts, " · ")
}

// lockOf draws l, and its diff with other when other is set. why says why a named task has no lock to diff with.
func lockOf(l domain.Lock, with string, other *domain.Lock, why string) *lockView {
	v := &lockView{Line: lockLine(l), With: with, Diff: why}
	var theirs [][2]string
	if other != nil {
		theirs = lockFields(*other)
	}
	differ := 0
	for i, f := range lockFields(l) {
		r := lockRow{Field: f[0], Value: f[1]}
		if theirs != nil {
			r.Other, r.Changed = theirs[i][1], theirs[i][1] != f[1]
			if r.Changed {
				differ++
			}
		}
		v.Rows = append(v.Rows, r)
	}
	if theirs != nil {
		verb := " differ"
		if differ == 1 {
			verb = " differs"
		}
		v.Diff = plural(differ, "field") + verb + " from #" + with + ", " + strconv.Itoa(len(v.Rows)-differ) + " the same"
	}
	return v
}

// lock is t's lock on its Run page, compared with task with when the person names one they may see.
func (s *server) lock(ctx context.Context, t domain.Task, with string) *lockView {
	if t.Lock == nil {
		return nil
	}
	with = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(with), "#"))
	if with == "" {
		return lockOf(*t.Lock, "", nil, "")
	}
	o, err := s.deps.Tasks.Load(ctx, domain.TaskID(with))
	switch {
	case err != nil || !sightOf(ctx).Sees(o.Repo):
		return lockOf(*t.Lock, with, nil, "No task #"+with+" you can see")
	case o.Lock == nil:
		return lockOf(*t.Lock, with, nil, "Task #"+with+" has no lock")
	}
	return lockOf(*t.Lock, with, o.Lock, "")
}
