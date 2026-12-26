package web

import (
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// outputView is one output of the task: its newest version, and the others as its earlier versions, newest first. Key is
// what the page's address picks it by, empty for the main output, which opens first.
type outputView struct {
	Key, Title string
	// Frame names the frame of the newest version, so a redraw keeps the page a person scrolled.
	Frame   string
	Result  *resultView
	Earlier []versionView
}

// outputViews are the outputs the task published, the main one first.
func outputViews(t domain.Task, tl *timeline, links runLinks) []outputView {
	if len(tl.published) == 0 {
		return nil
	}
	main := outputOf(t, tl, tl.published, links)
	main.Frame = "result-" + main.Result.Name
	out := []outputView{main}
	for _, own := range tl.others {
		o := outputOf(t, tl, own, links)
		o.Key, o.Frame = own[0].OutputName(), "result-of-"+strconv.Itoa(own[len(own)-1].Version)
		out = append(out, o)
	}
	return out
}

func outputOf(t domain.Task, tl *timeline, own []published, links runLinks) outputView {
	last := own[len(own)-1]
	res := &resultView{Name: last.Name(), Line: last.Line, At: hhmm(last.at), URL: safeURL(last.EntryURL)}
	res.Own = ownResultPage(res.URL, links.public, t.ID)
	if f := last.File; f != nil && !framed(f.Type) {
		res.File = &fileView{Name: path.Base(f.Path), Size: byteSize(f.Size)}
	}
	var file func(string) string
	if last.Files && links.files != nil {
		file = func(p string) string { return links.files(last.Version, p) }
	}
	if !last.Report || res.URL == "" {
		res.Summary = summaryHTML(last.Summary, res.URL, file)
	}
	return outputView{Title: domain.OutputTitle(last.OutputName()), Result: res, Earlier: earlierOf(t, tl, own)}
}

// earlierOf are the versions of an output before its newest, newest first.
func earlierOf(t domain.Task, tl *timeline, own []published) []versionView {
	withdrawn := withdrawnNotes(own)
	var earlier []versionView
	for i := len(own) - 2; i >= 0; i-- {
		p := own[i]
		ev := versionView{Name: p.Name(), URL: safeURL(p.EntryURL), At: hhmm(p.at)}
		if tl.reviewBefore(t, p) {
			ev.Note = "before the review"
		}
		if note, ok := withdrawn[p.Version]; ok {
			ev.URL, ev.Note, ev.Withdrawn = "", note, true
		}
		earlier = append(earlier, ev)
	}
	return earlier
}

// framed says a browser shows a file of the type in the page; it downloads any other.
func framed(contentType string) bool {
	kind, _, _ := strings.Cut(contentType, "/")
	return kind == "image" || kind == "video" || kind == "audio" || strings.HasPrefix(contentType, "text/plain") || strings.HasPrefix(contentType, "application/json")
}

// withdrawnNotes says, for each withdrawn version of an output, which version withdrew it and why. The first
// withdrawal holds.
func withdrawnNotes(own []published) map[int]string {
	notes := map[int]string{}
	for _, p := range own {
		for _, w := range p.Withdrew {
			if _, seen := notes[w.Version]; !seen {
				notes[w.Version] = "withdrawn by " + p.Name() + ": " + w.Reason
			}
		}
	}
	return notes
}

// result is the newest version of the main output, nil when nothing is published.
func (v runView) result() *resultView {
	if len(v.Outputs) == 0 {
		return nil
	}
	return v.Outputs[0].Result
}

// pickedOutput is the Key of the output the Outputs tab shows: the one the address picks, or the main one.
func (v runView) pickedOutput() string {
	if slices.ContainsFunc(v.Outputs, func(o outputView) bool { return o.Key == v.AskedOutput }) {
		return v.AskedOutput
	}
	return ""
}

// outputAttrs mark what belongs to o, which run.js shows while o is the one picked. A task with one output needs none.
func (v runView) outputAttrs(o outputView) templ.Attributes {
	if len(v.Outputs) < 2 {
		return nil
	}
	return templ.Attributes{"data-output": o.Key}
}

// outputHref opens the tab on o.
func outputHref(v runView, o outputView) templ.SafeURL {
	href := runHref(v.Row.ID, partResult)
	if o.Key == "" {
		return href
	}
	return href + templ.SafeURL("?"+url.Values{"output": {o.Key}}.Encode())
}

// outputLabel is what the list of what the task made calls o: its version shows from the second on, once the task has
// several.
func (v runView) outputLabel(o outputView) string {
	if len(v.Outputs) > 1 && o.Result.Name == "v1" {
		return o.Title
	}
	return o.Title + " " + o.Result.Name
}

func sheetID(o outputView) string {
	if o.Key == "" {
		return "result-sheet"
	}
	return "sheet-" + o.Frame
}

// lazyFrame leaves the frame of an output beside the main one unread until a person opens it.
func lazyFrame(o outputView) templ.Attributes {
	if o.Key == "" {
		return nil
	}
	return templ.Attributes{"loading": "lazy"}
}

func (o outputView) glyph() string {
	if o.Result.File != nil {
		return "download"
	}
	return "file-text"
}

// outside says the result is published outside moor.
func (r *resultView) outside() bool { return r != nil && r.URL != "" && !r.Own }

// framesAlone says the sheet holds the frame of the page and nothing else.
func (r *resultView) framesAlone() bool {
	return r.URL != "" && r.Summary == "" && r.File == nil && !r.outside()
}

// byteSize is n bytes as a person reads them, such as "14 KB".
func byteSize(n int64) string {
	units := []string{"bytes", "KB", "MB", "GB"}
	size, u := float64(n), 0
	for size >= 1000 && u < len(units)-1 {
		size, u = size/1000, u+1
	}
	if size < 10 && u > 0 {
		return strings.TrimSuffix(strconv.FormatFloat(size, 'f', 1, 64), ".0") + " " + units[u]
	}
	return strconv.FormatFloat(size, 'f', 0, 64) + " " + units[u]
}
