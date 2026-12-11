package web

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/domain"
)

// otherVersion is a path from a result page to a file of another version of the task, which /results/{id}/{n}/files serves.
var otherVersion = regexp.MustCompile(`^(\.\./)*[0-9]+/files/`)

// missingPictures says which pictures and films a drawn report names by a relative path that m does not hold, or gives
// "". name is the report in the refusal.
func missingPictures(page, name string, m domain.ResultManifest) string {
	var missing []string
	for _, ref := range mediaOf(page) {
		u, err := url.Parse(ref)
		if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
			continue
		}
		p := path.Clean(u.Path)
		_, besidePage := m.File(path.Join(path.Dir(m.Entry), p))
		// The comment on GitHub reads a path from the folder's root, so a picture there is published too.
		_, atRoot := m.File(p)
		if !besidePage && !atRoot && !otherVersion.MatchString(p) && !slices.Contains(missing, p) {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return ""
	}
	named := strings.Join(missing[:min(3, len(missing))], ", ")
	if more := len(missing) - 3; more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	return name + " shows " + named + ", not among the published files: publish the folder that holds them"
}

// mediaOf lists the addresses of the pictures and films page shows, and of those it links.
func mediaOf(page string) []string {
	var out []string
	for z := html.NewTokenizer(strings.NewReader(page)); z.Next() != html.ErrorToken; {
		t := z.Token()
		for _, a := range t.Attr {
			switch t.Data + " " + a.Key {
			case "img src", "video src", "video poster", "source src":
				out = append(out, a.Val)
			case "a href":
				if isMedia(a.Val) {
					out = append(out, a.Val)
				}
			}
		}
	}
	return out
}

func isMedia(address string) bool {
	file, _, _ := strings.Cut(address, "#")
	file, _, _ = strings.Cut(file, "?")
	switch strings.ToLower(path.Ext(file)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".webm", ".mp4", ".mov":
		return true
	}
	return false
}
