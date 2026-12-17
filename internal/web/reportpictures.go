package web

import (
	"bytes"
	"cmp"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/domain"
)

// otherVersion is a path from a result page to a file of another version of the task, which /results/{id}/{n}/files serves.
var otherVersion = regexp.MustCompile(`^(\.\./)*[0-9]+/files/`)

// fileRef is a file of the task's results: its version, 0 for the version of the page that names it, and its path from
// the folder's root.
type fileRef struct {
	version int
	path    string
}

// refOf reads address, written on the page at page among the files m: the file it names beside the page or from the
// folder's root, which the comment on GitHub reads a path from, or of another version as [../]N/files/path. rel is the
// address's cleaned path when it is relative, and ok is false when it names no such file.
func refOf(address, page string, m domain.ResultManifest) (ref fileRef, rel string, ok bool) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
		return fileRef{}, "", false
	}
	p := path.Clean(u.Path)
	for _, at := range []string{path.Join(path.Dir(page), p), p} {
		if f, held := m.File(at); held {
			return fileRef{path: f.Path}, p, true
		}
	}
	if prefix := otherVersion.FindString(p); prefix != "" {
		n, err := strconv.Atoi(strings.TrimLeft(strings.TrimSuffix(prefix, "/files/"), "./"))
		return fileRef{version: n, path: strings.TrimPrefix(p, prefix)}, p, err == nil && n > 0
	}
	return fileRef{}, p, false
}

// signRefs is page with each src, href and poster that names a file of the task's results put as the address sign
// gives that file, its fragment kept. page is the file at from of version n among the files m. The rest of page is
// left byte for byte, scripts and styles among it.
func signRefs(page []byte, n int, from string, m domain.ResultManifest, sign func(version int, path string) string) []byte {
	var out bytes.Buffer
	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		kind := z.Next()
		raw := slices.Clone(z.Raw())
		if kind == html.ErrorToken {
			out.Write(raw)
			return out.Bytes()
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		if t := z.Token(); signTag(&t, n, from, m, sign) {
			out.WriteString(t.String())
		} else {
			out.Write(raw)
		}
	}
}

// signTag puts each src, href and poster of t that names a file of the task's results as its signed address, and says
// whether it put any.
func signTag(t *html.Token, n int, from string, m domain.ResultManifest, sign func(version int, path string) string) bool {
	signed := false
	for i, a := range t.Attr {
		if a.Key != "src" && a.Key != "href" && a.Key != "poster" {
			continue
		}
		if ref, _, ok := refOf(a.Val, from, m); ok {
			t.Attr[i].Val = sign(cmp.Or(ref.version, n), ref.path) + fragment(a.Val)
			signed = true
		}
	}
	return signed
}

// fragment is the fragment of address with its #, or "".
func fragment(address string) string {
	if i := strings.IndexByte(address, '#'); i >= 0 {
		return address[i:]
	}
	return ""
}

// missingPictures says which pictures and films a drawn report names by a relative path that m does not hold, or gives
// "". name is the report in the refusal.
func missingPictures(page, name string, m domain.ResultManifest) string {
	var missing []string
	for _, address := range mediaOf(page) {
		if _, p, ok := refOf(address, m.Entry, m); p != "" && !ok && !slices.Contains(missing, p) {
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
