package web

import (
	"cmp"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

// savedKind is the word a Try of the saved task alone leads its head with. It is the leftover the Try page has always
// shown, kept so that a Try of one thing is worded as it was.
const savedKind = "spec"

// tryHead says what a Try's arms differ in, as its page, try_start and try_read word it: the saved task, the home, or
// both, the candidate against the baseline in each.
func tryHead(c domain.TryChange) string {
	home, hasHome := c.HomeChange()
	saved, hasSaved := c.SavedChange()
	cand, base := savedLabels(saved)
	switch {
	case hasSaved && hasHome:
		return cand + " against " + base + " · organisation " + homeHead(home)
	case hasSaved:
		return savedKind + " " + cand + " against " + base
	}
	return homeHead(home)
}

func homeHead(h domain.HomeRefs) string {
	return "home " + h.Ref + " against " + cmp.Or(h.BaseRef, "the newest home")
}

// savedLabels names the saved task's candidate and baseline: a draft or a version, and the version.
func savedLabels(s domain.SpecVersions) (cand, base string) {
	cand = "draft"
	if s.Text == "" {
		cand = "v" + strconv.Itoa(s.Version)
	}
	return cand, "v" + strconv.Itoa(s.Base)
}

// homeNote is what a Try of a draft and a home ref says beside its save: saving keeps the saved task and merges no home
// ref. It cannot say the ref is not yet on the main branch, since moor does not look. repo names the home repository, or
// is empty when the page has no name for it. Any other Try has no note.
func homeNote(c domain.TryChange, repo string) string {
	home, hasHome := c.HomeChange()
	if saved, hasSaved := c.SavedChange(); !hasHome || !hasSaved || saved.Text == "" {
		return ""
	}
	return "Saving keeps the saved task only. It does not merge " + home.Ref + " into the main branch of " + cmp.Or(repo, "the organisation home") + "."
}

// homeNoteOf is homeNote with the home repository named as the page names it, when the page knows it.
func (s *server) homeNoteOf(c domain.TryChange) string {
	name := ""
	if h, ok := s.deps.Home.(HomePage); ok {
		name, _ = h.HomePage()
	}
	return homeNote(c, name)
}
