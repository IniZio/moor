package domain

import (
	"cmp"
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ResultOutput is the output a task's first publish makes when it gives no name.
const ResultOutput = "result"

// MaxOutputName caps an output's name, in characters.
const MaxOutputName = 60

// ErrOutputName refuses a name that is no output's.
var ErrOutputName = errors.New("an output's name is 1 to 60 letters, digits, spaces, dots, dashes or underscores, and starts with a letter or digit")

// CheckOutputName says how name is no output's name. An empty one stands for the task's main output.
func CheckOutputName(name string) error {
	first, _ := utf8.DecodeRuneInString(name)
	switch {
	case name == "":
		return nil
	case utf8.RuneCountInString(name) > MaxOutputName, !unicode.IsLetter(first) && !unicode.IsDigit(first), name != strings.TrimSpace(name),
		strings.ContainsFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" .-_", r)
		}):
		return ErrOutputName
	}
	return nil
}

// OutputTitle is what a person reads for the output name: a file's name as it is, and any other with a capital.
func OutputTitle(name string) string {
	if name == ResultOutput || name == "" {
		return "Result page"
	}
	first, n := utf8.DecodeRuneInString(name)
	if path.Ext(name) != "" {
		return name
	}
	return string(unicode.ToUpper(first)) + name[n:]
}

// OutputNamed is the output a publish that says name goes to, given what the task has published: the one of that name
// in any case, or the main one, which the task published first, for no name.
func OutputNamed(versions []ResultVersion, name string) string {
	if name == "" && len(versions) > 0 {
		return versions[0].Output
	}
	for _, v := range versions {
		if strings.EqualFold(v.Output, name) {
			return v.Output
		}
	}
	return cmp.Or(name, ResultOutput)
}

// MainVersions are the versions of the task's main output, the one it published first. The task's state, its answer and
// its check follow these alone.
func MainVersions(versions []ResultVersion) []ResultVersion {
	if len(versions) == 0 {
		return nil
	}
	return outputVersions(versions, versions[0].Output)
}

func outputVersions(versions []ResultVersion, name string) []ResultVersion {
	var out []ResultVersion
	for _, v := range versions {
		if v.Output == name {
			out = append(out, v)
		}
	}
	return out
}

// OutputRev is the place of version n among the versions of its own output, from 1, which a person reads as its version.
// N counts every publish of the task, and is what an address and a withdrawal name.
func OutputRev(versions []ResultVersion, n int) int {
	for _, v := range versions {
		if v.N != n {
			continue
		}
		own := outputVersions(versions, v.Output)
		for i, o := range own {
			if o.N == n {
				return i + 1
			}
		}
	}
	return 0
}

// StandingVersion is the newest version of the main output that no later one withdrew.
func StandingVersion(versions []ResultVersion) (ResultVersion, bool) {
	return newestStanding(MainVersions(versions))
}

// StandingOutputs is the newest version that stands of each output, the main one first.
func StandingOutputs(versions []ResultVersion) []ResultVersion {
	var out []ResultVersion
	seen := map[string]bool{}
	for _, v := range versions {
		if seen[v.Output] {
			continue
		}
		seen[v.Output] = true
		if s, ok := newestStanding(outputVersions(versions, v.Output)); ok {
			out = append(out, s)
		}
	}
	return out
}

func newestStanding(versions []ResultVersion) (ResultVersion, bool) {
	for i := len(versions) - 1; i >= 0; i-- {
		if v := versions[i]; v.WithdrawnBy == 0 && v.WithdrawnAt.IsZero() {
			return v, true
		}
	}
	return ResultVersion{}, false
}

// IsHTML says f is an HTML page by its name or its type.
func (f ResultFile) IsHTML() bool {
	switch strings.ToLower(path.Ext(f.Path)) {
	case ".html", ".htm":
		return true
	}
	return strings.HasPrefix(f.ContentType, "text/html")
}

// IsMarkdown says the file at p is markdown by its name.
func IsMarkdown(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// PublishedFile is the entry of a version that is a file and no page.
type PublishedFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Type string `json:"type"`
}

// EntryFile is the entry of m when it is a file and no page, nil for a page.
func (m *ResultManifest) EntryFile() *PublishedFile {
	if m == nil {
		return nil
	}
	f, ok := m.File(m.Entry)
	if !ok || f.IsHTML() || IsMarkdown(f.Path) {
		return nil
	}
	return &PublishedFile{Path: f.Path, Size: f.Size, Type: f.ContentType}
}
