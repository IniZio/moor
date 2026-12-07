package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// rawValue is a colour or a length written in a class instead of taken from the theme in ui/app.css:
// a hex colour, a px or rem length, or a Tailwind arbitrary value with a number in it, such as p-[13px] or grid-cols-[1fr_2fr].
var rawValue = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b\d+(\.\d+)?(px|rem)\b|\[[^\]]*[\d#][^\]]*\]`)

// classText is a class attribute whose value is a string or a templ expression.
var classText = regexp.MustCompile(`class="[^"]*"|class=\{[^}]*\}`)

func TestTemplatesTakeEveryColourAndLengthFromTheTheme(t *testing.T) {
	files, err := filepath.Glob("*.templ")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates found: %v", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range classText.FindAllString(string(b), -1) {
			for _, v := range rawValue.FindAllString(m, -1) {
				t.Errorf("%s: %q in %s is not a theme token", f, v, m)
			}
		}
	}
}

func TestRawValueFindsWhatTheGuardIsFor(t *testing.T) {
	for _, bad := range []string{"p-[13px]", "bg-[#fff]", "w-[3rem]", "text-[13px]", "grid-cols-[1fr_2fr]", "h-26px", "border-#ddd"} {
		if !rawValue.MatchString(bad) {
			t.Errorf("%q passes the guard", bad)
		}
	}
	for _, ok := range []string{"p-3", "aria-[current]:font-medium", "h-control", "bg-line-strong", "[&[hidden]]:hidden", "btn primary"} {
		if m := rawValue.FindString(ok); m != "" {
			t.Errorf("%q is flagged for %q", ok, m)
		}
	}
}

func TestAppCSSIsBuiltWithTheReset(t *testing.T) {
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatalf("static/app.css is built, not committed: run make generate (%v)", err)
	}
	for _, want := range []string{"@layer base{", "box-sizing:border-box", ".cm-host .cm-editor"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("app.css lacks %q: the reset or the editor rules are not built in", want)
		}
	}
}

func TestStyleCSSStaysGone(t *testing.T) {
	if _, err := os.Stat("static/style.css"); err == nil {
		t.Error("static/style.css is back: style with utilities and the tokens in ui/app.css")
	}
}
