package web

import (
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// signedAt names the file a signed address stands for, so a test reads which file each address was signed for.
func signedAt(version int, path string) string {
	return "/signed/" + strconv.Itoa(version) + "/" + path
}

func TestEachAddressOfAPublishedFileOnAPageIsSignedAndNoOtherIs(t *testing.T) {
	m := domain.ResultManifest{Entry: "report/index.md"}
	for _, p := range []string{"report/index.md", "report/shots/a.png", "shots/root.png", "report/run.webm", "report/log.md", "report/my shot.png"} {
		m.Files = append(m.Files, domain.ResultFile{Path: p})
	}
	for name, c := range map[string]struct{ in, want string }{
		"a picture beside the page":      {`<img src="shots/a.png" alt="a">`, `<img src="/signed/3/report/shots/a.png" alt="a">`},
		"a picture up a folder":          {`<img src="../shots/root.png">`, `<img src="/signed/3/shots/root.png">`},
		"a picture from the folder root": {`<img src="shots/root.png">`, `<img src="/signed/3/shots/root.png">`},
		"a dot path":                     {`<img src="./shots/a.png">`, `<img src="/signed/3/report/shots/a.png">`},
		"a space as %20":                 {`<img src="my%20shot.png">`, `<img src="/signed/3/report/my shot.png">`},
		"another version":                {`<img src="../../2/files/shots/b.png">`, `<img src="/signed/2/shots/b.png">`},
		"another version, no dots":       {`<a href="1/files/log.md">v1</a>`, `<a href="/signed/1/log.md">v1</a>`},
		"a film, its poster and a source": {
			`<video poster="shots/a.png"><source src="run.webm#t=3"></video>`,
			`<video poster="/signed/3/report/shots/a.png"><source src="/signed/3/report/run.webm#t=3"></video>`,
		},
		"a link to a published file":  {`<a href="log.md">log</a>`, `<a href="/signed/3/report/log.md">log</a>`},
		"a link to no published file": {`<a href="nope.md">no</a>`, `<a href="nope.md">no</a>`},
		"an external picture":         {`<img src="https://x.test/a.png"><img src="//x.test/a.png">`, `<img src="https://x.test/a.png"><img src="//x.test/a.png">`},
		"a root address":              {`<img src="/results/7/1/files/a.png">`, `<img src="/results/7/1/files/a.png">`},
		"an anchor":                   {`<a href="#top">top</a>`, `<a href="#top">top</a>`},
		"a data picture":              {`<img src="data:image/png;base64,AAAA">`, `<img src="data:image/png;base64,AAAA">`},
		"a script's own text":         {`<script>if (a<b) x = "<img src='shots/a.png'>"</script>`, `<script>if (a<b) x = "<img src='shots/a.png'>"</script>`},
		"capitals and single quotes":  {`<IMG SRC='shots/a.png'>`, `<img src="/signed/3/report/shots/a.png">`},
		"a self-closing tag":          {`<img src="shots/a.png"/>`, `<img src="/signed/3/report/shots/a.png"/>`},
	} {
		if got := string(signRefs([]byte(c.in), 3, m.Entry, m, signedAt)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

func TestADrawnReportSignsItsMarkdownAndRawHTMLPictures(t *testing.T) {
	m := domain.ResultManifest{Entry: "report.md", Files: []domain.ResultFile{{Path: "report.md"}, {Path: "shots/a.png"}, {Path: "shots/b.png"}}}
	md := "# R\n\n| Before | After |\n| --- | --- |\n| ![before](shots/a.png) | <img src='shots/b.png' width=200> |\n\n[site](https://example.test) [top](#r)\n"
	page := string(signRefs(reportHTML([]byte(md), nil), 1, m.Entry, m, signedAt))
	for _, want := range []string{`<img src="/signed/1/shots/a.png" alt="before">`, `<img src="/signed/1/shots/b.png" width="200">`, `href="https://example.test"`, `href="#r"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s:\n%s", want, page)
		}
	}
}
