package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// BranchPattern is a branch name, or a glob of names: * is any text within one segment and ** alone is any
// number of segments. Names compare without case, as the push guard compares the default branch.
type BranchPattern string

const maxBranchPattern = 100

var branchPatternText = regexp.MustCompile(`^[A-Za-z0-9._/*-]+$`)

// presetBranches are the protected branches of a settings document that has no protected_branches key. The
// example document writes them out, so a team sees and edits them.
var presetBranches = []BranchPattern{"main", "master", "develop", "release/**", "production", "staging"}

// PresetBranches is what protected_branches means when the key is left out.
func PresetBranches() []BranchPattern { return slices.Clone(presetBranches) }

// Protected is the branches no push from a task may touch, beside the repository's default branch: the
// document's list, which may be empty, or the preset when the document has none.
func (s Settings) Protected() []BranchPattern {
	if s.ProtectedBranches == nil {
		return PresetBranches()
	}
	return slices.Clone(s.ProtectedBranches)
}

// ParseBranchPattern checks a protected_branches item.
func ParseBranchPattern(s string) (BranchPattern, error) {
	bad := func() (BranchPattern, error) {
		return "", fmt.Errorf("%w: protected branch %q must be a branch name or a pattern of letters, digits, . _ - and /, where * is text within one segment and ** alone is any segments, at most %d characters", ErrBadSettings, s, maxBranchPattern)
	}
	if strings.HasPrefix(s, "refs/") {
		return "", fmt.Errorf("%w: protected branch %q is a branch name, written without refs/heads/", ErrBadSettings, s)
	}
	if len(s) > maxBranchPattern || !branchPatternText.MatchString(s) || strings.HasPrefix(s, "-") {
		return bad()
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || seg == "." || seg == ".." || (strings.Contains(seg, "**") && seg != "**") {
			return bad()
		}
	}
	return BranchPattern(s), nil
}

func (s Settings) validProtected() error {
	for _, p := range s.ProtectedBranches {
		if _, err := ParseBranchPattern(string(p)); err != nil {
			return err
		}
	}
	return nil
}
