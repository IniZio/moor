package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// Lock is what a task started from, written at its first start and read by every later one. Unknown names each
// field not filled yet, with why, and says of a home that is filled why it may not be the newest.
type Lock struct {
	Repos    []LockRepo `json:"repos"`
	Layout   Layout     `json:"layout,omitempty"`
	Home     Commit     `json:"home,omitempty"`
	Skills   []string   `json:"skills,omitempty"`
	Contract string     `json:"contract,omitempty"`
	Images   LockImages `json:"images"`
	BoxImage string     `json:"box_image,omitempty"`
	Runner   string     `json:"runner,omitempty"`
	Harness  string     `json:"harness,omitempty"`
	Model    string     `json:"model,omitempty"`
	Settings string     `json:"settings,omitempty"`
	// RepoSpec is the version and sha of the repository's spec the task started under, empty when it had none.
	RepoSpec string `json:"repo_spec,omitempty"`
	// Spec is the version and sha of the task's own spec it started under, empty when it had none stored.
	Spec string `json:"spec,omitempty"`
	// Hosts are the hosts that spec granted the task's Box, each with the requests it allows.
	Hosts []string `json:"hosts,omitempty"`
	// Experiments names each settings experiment the task is in and its arm.
	Experiments map[string]string `json:"experiments,omitempty"`
	// PromptTyped says the runner types the prompt once the agent lists the moor tools, as for every task locked since;
	// without it the harness of the task's older desk image takes it at launch.
	PromptTyped bool              `json:"prompt_typed,omitempty"`
	Unknown     map[string]string `json:"unknown,omitempty"`
}

// RepoSpecVersion is the version number the lock's RepoSpec names, 0 when the task started with no spec.
func (l Lock) RepoSpecVersion() int { return stampVersion(l.RepoSpec) }

// SettingsVersion is the version number the lock's Settings names, 0 when the task started with none saved.
func (l Lock) SettingsVersion() int { return stampVersion(l.Settings) }

// stampVersion is the version a stamp such as "v12 sha256:1b1b1b1b1b1b" names, 0 for a stamp that names none.
func stampVersion(stamp string) int {
	v, _, _ := strings.Cut(strings.TrimPrefix(stamp, "v"), " ")
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0
	}
	return n
}

type LockImages struct {
	Box   string `json:"box,omitempty"`
	Desk  string `json:"desk,omitempty"`
	Relay string `json:"relay,omitempty"`
	Proxy string `json:"proxy,omitempty"`
}

// LockRepo is one repository a task reaches and the commit it was at when the task first resolved it. Tree is set
// when its first start found the task could read it, so each start brings its work tree in.
type LockRepo struct {
	Repo   string `json:"repo"`
	Commit Commit `json:"commit,omitempty"`
	Tree   bool   `json:"tree,omitempty"`
}

// TreeOf is true when the lock brings repo's work tree in.
func (l *Lock) TreeOf(repo Repo) bool {
	return slices.ContainsFunc(l.Repos, func(r LockRepo) bool { return r.Repo == repo.String() && r.Tree })
}

// CommitOf is the commit the lock records for repo, empty when it records none.
func (l *Lock) CommitOf(repo Repo) Commit {
	for _, r := range l.Repos {
		if r.Repo == repo.String() {
			return r.Commit
		}
	}
	return ""
}

// CommitKey is the Unknown key of repo's commit.
func CommitKey(repo string) string { return "commit " + repo }

// Started is what a start ran on: Commits are the repositories it checked out or placed, each at its commit.
type Started struct {
	Commits  []LockRepo
	BoxImage string
	Harness  string
	Model    string
}

// Fill sets each field the lock does not have yet from what the start ran on, and says whether it set any.
func (l *Lock) Fill(s Started) bool {
	changed := false
	set := func(field *string, key, value string) {
		if *field == "" && value != "" {
			*field, changed = value, true
			delete(l.Unknown, key)
		}
	}
	for _, c := range s.Commits {
		for i := range l.Repos {
			if l.Repos[i].Repo == c.Repo {
				commit := string(l.Repos[i].Commit)
				set(&commit, CommitKey(c.Repo), string(c.Commit))
				l.Repos[i].Commit = Commit(commit)
			}
		}
	}
	set(&l.BoxImage, "box_image", s.BoxImage)
	set(&l.Harness, "harness", s.Harness)
	set(&l.Model, "model", s.Model)
	return changed
}

func TextSum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:6])
}
