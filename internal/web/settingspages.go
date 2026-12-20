package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// sectionHref is where the Settings section key lives.
func sectionHref(key string) string {
	for _, s := range settingsSections {
		if s.Key == key {
			return s.Href
		}
	}
	return "/settings"
}

// settingsPageData is the page data of a Settings section, with the organisation settings' newest version for its section
// list. A version that cannot be read leaves the list unnumbered, since the section is what the person came for.
func (s *server) settingsPageData(r *http.Request) page {
	p := s.pageData(r)
	p.Notes = map[string]sectionNote{"repositories": s.reposNote(r.Context())}
	if s.deps.Settings == nil {
		return p
	}
	if cur, err := s.deps.Settings.Current(r.Context()); err == nil {
		p.Settings = cur.N
	}
	if v, err := s.keysViewOf(r); err == nil {
		p.Notes["connections"] = connectionsNote(v.missing())
	}
	if p.Own = personOf(r.Context()).Kind() != domain.PersonService; p.Own {
		if v, err := s.yourKeysViewOf(r); err == nil {
			p.Notes["keys"] = connectionsNote(v.missing())
		}
	}
	if s.deps.Machines != nil {
		if rows, err := s.machineRows(r.Context(), personOf(r.Context())); err == nil {
			p.Notes["machines"] = machinesNote(rows)
		}
	}
	return p
}

// docLead says which version of the organisation settings a section shows and who saved it, as the top bar's lead.
func (s *server) docLead(ctx context.Context, cur domain.SettingsVersion) string {
	if cur.N == 0 {
		return "Default settings, not saved yet"
	}
	who := s.namesOf(ctx, cur.SavedBy).label(cur.SavedBy)
	return "v" + strconv.Itoa(cur.N) + " · saved by " + who + " " + strings.ToLower(dayTime(cur.SavedAt, time.Now()))
}

// dayTime is when t was, as a list of versions says it: the time for today, the day for this year, else the date.
func dayTime(t, now time.Time) string {
	t, now = t.UTC(), now.UTC()
	switch {
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return "Today " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

// settingsYAMLView is the organisation settings document as text: the newest version, and the problems its text has.
type settingsYAMLView struct {
	Text     string
	Base     int
	Lead     string
	Problems []domain.SettingsProblem
}

func (s *server) yamlPage(w http.ResponseWriter, r *http.Request) {
	cur, err := s.deps.Settings.Current(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	p := s.settingsPageData(r)
	p.Settings = cur.N
	v := settingsYAMLView{Text: cur.Text, Base: cur.N, Lead: s.docLead(r.Context(), cur), Problems: s.deps.Settings.Check(cur.Text)}
	render(w, r, http.StatusOK, settingsYAMLPage(p, v))
}

// settingsVersion is one saved version on History. First is the version with nothing before it to compare, and Diff its
// changed lines with one line around each.
type settingsVersion struct {
	N                    int
	Note, Who, Initial   string
	When, Text           string
	Current, Open, First bool
	Diff                 []settingsDiffLine
}

// settingsDiffLine is a line of a version's changes: Sign is "+", "-" or " ", and Gap stands for lines left out.
type settingsDiffLine struct {
	Sign, Text string
	Gap        bool
}

type settingsHistoryView struct {
	Rows []settingsVersion
	Base int
}

// historyPage lists the saved versions, newest first, with the newest's changes open, or those of ?version=N.
func (s *server) historyPage(w http.ResponseWriter, r *http.Request) {
	entries, err := s.deps.Settings.History(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	open := 0
	if len(entries) > 0 {
		open = entries[0].N
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("version")); err == nil {
		open = n
	}
	names := s.savers(r.Context(), entries)
	v := settingsHistoryView{}
	now := time.Now()
	for i, e := range entries {
		who := names.label(e.SavedBy)
		v.Rows = append(v.Rows, settingsVersion{
			N: e.N, Note: e.Note, Who: who, Initial: initialOf(who), When: dayTime(e.SavedAt, now), Text: e.Text,
			Current: i == 0, Open: e.N == open, First: e.N == 1, Diff: diffHunks(e.Diff, 1),
		})
	}
	if len(entries) > 0 {
		v.Base = entries[0].N
	}
	p := s.settingsPageData(r)
	p.Settings = v.Base
	render(w, r, http.StatusOK, settingsHistoryPage(p, v))
}

func initialOf(name string) string {
	for _, c := range name {
		return string(unicode.ToUpper(c))
	}
	return "?"
}

// diffHunks keeps the changed lines of a whole-text diff and around lines of context on each side, with a gap row
// where unchanged lines are left out.
func diffHunks(lines []domain.DiffLine, around int) []settingsDiffLine {
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Kind == domain.DiffSame {
			continue
		}
		for j := max(0, i-around); j <= min(len(lines)-1, i+around); j++ {
			keep[j] = true
		}
	}
	signs := map[domain.DiffKind]string{domain.DiffSame: " ", domain.DiffAdded: "+", domain.DiffRemoved: "-"}
	var out []settingsDiffLine
	gap := false
	for i, l := range lines {
		if !keep[i] {
			gap = len(out) > 0
			continue
		}
		if gap {
			out = append(out, settingsDiffLine{Gap: true})
			gap = false
		}
		out = append(out, settingsDiffLine{Sign: signs[l.Kind], Text: l.Text})
	}
	return out
}

// hintText is a problem's hint as a sentence for the second line.
func hintText(hint string) string {
	r, n := utf8.DecodeRuneInString(hint)
	hint = string(unicode.ToUpper(r)) + hint[n:]
	if !strings.HasSuffix(hint, ".") {
		hint += "."
	}
	return hint
}

func problemCount(n int) string {
	if n == 1 {
		return "1 problem"
	}
	return strconv.Itoa(n) + " problems"
}

// problemText names a problem of the settings text and its line. The last one says Save waits while any stands.
func problemText(p domain.SettingsProblem, last bool) string {
	text := p.Message
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	if p.Line > 0 {
		label := "Line "
		if p.Near {
			label = "Near line "
		}
		text = label + strconv.Itoa(p.Line) + ": " + text
	}
	if last {
		text += " Nothing is saved while a problem stands."
	}
	return text
}

// reposNote is the Repositories entry's count in the section list: how many added repositories show a failed Box;
// none when they cannot be read.
func (s *server) reposNote(ctx context.Context) sectionNote {
	if s.deps.Repositories == nil {
		return sectionNote{}
	}
	list, err := s.repoRows(ctx)
	if err != nil {
		return sectionNote{}
	}
	failed := 0
	for _, row := range list.Rows {
		if row.Box.Kind == "failed" {
			failed++
		}
	}
	if failed == 0 {
		return sectionNote{}
	}
	return sectionNote{Text: strconv.Itoa(failed) + " failed", Bad: true}
}

// The section list beside a section takes the package sidebar's classes; the phone's list page (index) keeps its own.
func navClass(index bool, onIndex, beside string) templ.Attributes {
	class := beside
	if index {
		class = onIndex
	}
	if class == "" {
		return nil
	}
	return templ.Attributes{"class": class}
}
