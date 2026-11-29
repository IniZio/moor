package yamlfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// fullCommit is a commit as the skills lock names it: the whole hash, so a push to the other repository cannot move
// the pin.
var fullCommit = regexp.MustCompile("^[0-9a-f]{40}$")

// SkillPin is one entry of the skills lock: the folder Path of Repo at Commit, placed as Name.
type SkillPin struct {
	Repo   domain.Repo
	Commit string
	Path   string
	Name   string
}

type lockEntry struct {
	Repository string `yaml:"repository"`
	Commit     string `yaml:"commit"`
	Path       string `yaml:"path"`
	Name       string `yaml:"name"`
}

// SkillsLock reads the team home's skills lock. An entry it cannot use is a problem that names the entry by its
// place, and the other entries stay.
func SkillsLock(data []byte) (pins []SkillPin, problems []string) {
	var lock struct {
		Skills []yaml.Node `yaml:"skills"`
	}
	if err := decodeKnown(data, &lock); err != nil && !errors.Is(err, io.EOF) {
		return nil, []string{"it is not valid YAML: " + err.Error()}
	}
	firstWith := map[string]int{}
	for i, node := range lock.Skills {
		pin, err := skillPin(&node, firstWith)
		if err != nil {
			problems = append(problems, fmt.Sprintf("entry %d: %v", i+1, err))
			continue
		}
		firstWith[pin.Name] = i + 1
		pins = append(pins, pin)
	}
	return pins, problems
}

// decodeKnown refuses a key it does not know, such as a branch or a tag.
func decodeKnown(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	return dec.Decode(out) //nolint:wrapcheck // the callers say which file
}

func skillPin(node *yaml.Node, firstWith map[string]int) (SkillPin, error) {
	var e lockEntry
	text, err := yaml.Marshal(node)
	if err == nil {
		err = decodeKnown(text, &e)
	}
	if err != nil {
		return SkillPin{}, fmt.Errorf("the entry is not valid: %w", err)
	}
	repo, err := lockRepo(e.Repository)
	if err != nil {
		return SkillPin{}, err
	}
	commit := strings.ToLower(e.Commit)
	if !fullCommit.MatchString(commit) {
		return SkillPin{}, fmt.Errorf("commit must be a full 40-character commit hash, not a branch or tag: %q", e.Commit)
	}
	dir, name, err := lockFolder(e.Path, e.Name)
	if err != nil {
		return SkillPin{}, err
	}
	if first, used := firstWith[name]; used {
		return SkillPin{}, fmt.Errorf("the name %s is already used by entry %d", name, first)
	}
	return SkillPin{Repo: repo, Commit: commit, Path: dir, Name: name}, nil
}

func lockRepo(text string) (domain.Repo, error) {
	if text == "" {
		return domain.Repo{}, errors.New("repository is missing")
	}
	repo, err := domain.ParseRepo(text)
	if err != nil || repo.Host != domain.DefaultRepoHost || strings.Count(string(repo.Path), "/") != 1 {
		return domain.Repo{}, fmt.Errorf("repository %q is not github.com/owner/name, the only forge a GitHub App reaches", text)
	}
	return repo, nil
}

// lockFolder is the folder an entry names, and the name its skill takes, which is the folder's own by default.
func lockFolder(text, name string) (dir, named string, err error) {
	dir = path.Clean(text)
	switch {
	case text == "":
		return "", "", errors.New("path is missing")
	case path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../"):
		return "", "", fmt.Errorf("path must be a folder inside the repository: %q", text)
	case name != "":
		return dir, name, nil
	case dir == ".":
		return "", "", errors.New("name is needed when path is the repository's root")
	}
	return dir, path.Base(dir), nil
}
