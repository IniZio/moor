package domain

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// OwnSpecForm is what a person typed on the start form, which a task started from a prompt keeps as its spec.
type OwnSpecForm struct {
	Prompt       string
	ReviewPrompt string
	Harness      string
	Forge        []ForgeGrant
}

// OwnSpec is a task's own spec, task/<id>, as read back. Its prompts are the literal text a person typed: they are never
// checked or filled as templates, so it has no Fill.
type OwnSpec TaskSpec

// Validate is TaskSpec.Validate with the prompts taken as plain text.
func (o OwnSpec) Validate() error { return TaskSpec(o).validateShape() }

// OwnSpecText is the form as a task spec document, run by hand and named by SpecTitle.
func OwnSpecText(f OwnSpecForm) string {
	var b strings.Builder
	b.WriteString("name: " + strconv.Quote(string(SpecTitle(f.Prompt))) + "\non:\n  workflow_dispatch:\n")
	writePermissions(&b, f.Forge)
	if f.Harness != "" {
		b.WriteString("harness: " + strconv.Quote(f.Harness) + "\n")
	}
	b.WriteString("prompt: " + yamlText(f.Prompt))
	if f.ReviewPrompt != "" {
		b.WriteString("review: " + yamlText(f.ReviewPrompt))
	}
	return b.String()
}

// writePermissions writes grants as the permissions block, none for none.
func writePermissions(b *strings.Builder, grants []ForgeGrant) {
	if len(grants) == 0 {
		return
	}
	b.WriteString("permissions:\n  forge:\n")
	for _, g := range grants {
		writeEntry(b, g.key(), grantItems(g))
	}
	if slices.ContainsFunc(grants, func(g ForgeGrant) bool { return len(g.DefaultPaths) > 0 }) {
		b.WriteString("  push_default:\n")
	}
	for _, g := range grants {
		if len(g.DefaultPaths) > 0 {
			writeEntry(b, g.key(), mapped(g.DefaultPaths, strconv.Quote))
		}
	}
}

// grantItems are the items of g's entry under permissions.forge: its actions, then its push rules.
func grantItems(g ForgeGrant) []string {
	items := mapped(g.Actions, func(a ForgeAction) string { return string(a) })
	for _, r := range g.Pushes {
		items = append(items, "{push: {branches: ["+strings.Join(mapped(r.Branches, strconv.Quote), ", ")+"]"+pathsPart(r.Paths)+"}}")
	}
	return items
}

// ForgeValue is grants as the YAML value of permissions.forge, one flow mapping, for a keyed edit of a spec.
func ForgeValue(grants []ForgeGrant) string {
	entries := make([]string, len(grants))
	for i, g := range grants {
		entries[i] = strconv.Quote(g.key()) + ": [" + strings.Join(grantItems(g), ", ") + "]"
	}
	return "{" + strings.Join(entries, ", ") + "}"
}

func pathsPart(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return ", paths: [" + strings.Join(mapped(paths, strconv.Quote), ", ") + "]"
}

// writeEntry writes one map entry of the permissions block: key and its list.
func writeEntry(b *strings.Builder, key string, items []string) {
	b.WriteString("    " + strconv.Quote(key) + ": [" + strings.Join(items, ", ") + "]\n")
}

func mapped[T any](in []T, f func(T) string) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

// OwnSpecWithHarness is an own spec's text with its harness line, the one OwnSpecText writes, naming harness: in place,
// or before the prompt when it has none.
func OwnSpecWithHarness(text, harness string) string {
	line := "harness: " + strconv.Quote(harness) + "\n"
	lines := strings.SplitAfter(text, "\n")
	if i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "harness:") }); i >= 0 {
		lines[i] = line
		return strings.Join(lines, "")
	}
	if i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "prompt:") }); i >= 0 {
		return strings.Join(slices.Insert(lines, i, line), "")
	}
	return text + line
}

// SpecTitle is the spec name of a prompt: its first line, with control characters as spaces, cut to a name's length.
func SpecTitle(prompt string) SpecName {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line)
	if utf8.RuneCountInString(line) > maxNameLen {
		line = string([]rune(line)[:maxNameLen])
	}
	if line = strings.TrimSpace(line); line == "" {
		return "prompt"
	}
	return SpecName(line)
}

// yamlText is s as a YAML value and its line end: a literal block when every line reads back as typed, else quoted.
func yamlText(s string) string {
	if !blockSafe(s) {
		return strconv.Quote(s) + "\n"
	}
	body := strings.TrimRight(s, "\n")
	ends := len(s) - len(body)
	chomp := "+"
	switch ends {
	case 0:
		chomp = "-"
	case 1:
		chomp = ""
	}
	var b strings.Builder
	b.WriteString("|2" + chomp + "\n")
	for _, line := range strings.Split(body, "\n") {
		if line != "" {
			b.WriteString("  " + line)
		}
		b.WriteString("\n")
	}
	b.WriteString(strings.Repeat("\n", max(ends-1, 0)))
	return b.String()
}

// blockSafe is true for valid UTF-8 with no control but tab and line feed, and no line ending in a space or tab.
func blockSafe(s string) bool {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimRight(line, " \t") != line || strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && !unicode.IsPrint(r) }) {
			return false
		}
	}
	return true
}
