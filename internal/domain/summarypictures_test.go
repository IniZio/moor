package domain_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestASummaryKeepsPicturesOfItsResultsFilesAndDropsEveryOtherImage(t *testing.T) {
	raw := "Dashboard ![web-teacher-dashboard-1](shots/web-teacher-dashboard-1.png) and ![Login](login.JPG)\n" +
		"| step | shot |\n|---|---|\n| 1 | ![one](shots/1.webp) |\n" +
		"<details>\n<summary>More</summary>\n\n![two](shots/2.gif)\n\n</details>"
	got, err := domain.CleanSummary(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"![web-teacher-dashboard-1](shots/web-teacher-dashboard-1.png)", "![Login](login.JPG)", "| 1 | ![one](shots/1.webp) |", "![two](shots/2.gif)"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q was not kept in %q", kept, got)
		}
	}
	want := []domain.SummaryPicture{{"web-teacher-dashboard-1", "shots/web-teacher-dashboard-1.png"}, {"Login", "login.JPG"}, {"one", "shots/1.webp"}, {"two", "shots/2.gif"}}
	if pics := domain.SummaryPictures(got); !equalPictures(pics, want) {
		t.Errorf("pictures %v, want %v", pics, want)
	}
}

func equalPictures(a, b []domain.SummaryPicture) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestASummaryDropsAnImageThatIsNoPictureOfItsOwnFiles(t *testing.T) {
	for name, img := range map[string]string{
		"a web address":        "![x](https://evil.example/x.png)",
		"a scheme":             "![x](data:image/png;base64,AAAA)",
		"a path out":           "![x](../secret.png)",
		"a path out midway":    "![x](shots/../../x.png)",
		"an absolute path":     "![x](/etc/x.png)",
		"an escaped path":      "![x](shots/%2e%2e/x.png)",
		"a vector drawing":     "![x](shots/x.svg)",
		"no picture at all":    "![x](notes.html)",
		"a title":              "![x](shots/x.png \"t\")",
		"a reference":          "![x][ref]",
		"a query":              "![x](shots/x.png?raw=true)",
		"a fragment":           "![x](shots/x.png#top)",
		"an empty destination": "![x]()",
	} {
		got, err := domain.CleanSummary("before " + img + " after")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(got, "](") || len(domain.SummaryPictures(got)) != 0 {
			t.Errorf("%s: kept %q", name, got)
		}
	}
}

func TestAPicturesAltTextIsMadeSafeLikeTheRestOfTheSummary(t *testing.T) {
	got, err := domain.CleanSummary("![@alice fixes #12](shots/a.png)")
	if err != nil {
		t.Fatal(err)
	}
	pics := domain.SummaryPictures(got)
	if len(pics) != 1 || strings.Contains(pics[0].Alt, "@alice") || strings.Contains(pics[0].Alt, "#12") {
		t.Errorf("pictures %+v of %q", pics, got)
	}
}

func TestTheSummaryCapCountsTheShortPathsAsWritten(t *testing.T) {
	pic := "![s](shots/s.png)\n"
	fits := strings.Repeat(pic, domain.MaxSummaryBytes/len(pic))
	if _, err := domain.CleanSummary(fits); err != nil {
		t.Errorf("a summary of %d bytes: %v", len(fits), err)
	}
	if _, err := domain.CleanSummary(fits + pic); !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Errorf("a summary over the cap: %v", err)
	}
}

func TestShowSummaryPicturesPutsEachPictureInItsPlace(t *testing.T) {
	got := domain.ShowSummaryPictures("a ![one](1.png) b ![two](2.png)", func(p domain.SummaryPicture) string { return "<" + p.Path + ">" })
	if got != "a <1.png> b <2.png>" {
		t.Errorf("got %q", got)
	}
}

func TestPicturesToShowKeepsTheSummarysOrderUnderTheCaps(t *testing.T) {
	var summary strings.Builder
	m := domain.ResultManifest{Entry: "page.html", Files: []domain.ResultFile{{Path: "page.html", Size: 10, ContentType: "text/html"}}}
	for i := range domain.MaxShownPictures + 2 {
		n := fmt.Sprintf("%02d", i)
		p := "shots/" + n + ".png"
		summary.WriteString("![" + n + "](" + p + ")\n")
		m.Files = append(m.Files, domain.ResultFile{Path: p, Size: 100, ContentType: "image/png"})
	}
	got := domain.PicturesToShow(summary.String(), m)
	if len(got) != domain.MaxShownPictures || got[0].Path != "shots/00.png" || got[len(got)-1].Path != fmt.Sprintf("shots/%02d.png", domain.MaxShownPictures-1) {
		t.Errorf("picked %v", got)
	}
}

func TestPicturesToShowLeavesOutWhatIsNoImageOrTooBig(t *testing.T) {
	m := domain.ResultManifest{Entry: "page.html", Files: []domain.ResultFile{
		{Path: "page.html", Size: 10, ContentType: "text/html"},
		{Path: "fake.png", Size: 10, ContentType: "text/html"},
		{Path: "big.png", Size: domain.MaxShownPictureBytes + 1, ContentType: "image/png"},
		{Path: "a.png", Size: domain.MaxShownPictureBytes, ContentType: "image/png"},
		{Path: "b.png", Size: domain.MaxShownPictureBytes, ContentType: "image/png"},
		{Path: "c.png", Size: domain.MaxShownPictureBytes, ContentType: "image/png"},
		{Path: "d.png", Size: domain.MaxShownPictureBytes, ContentType: "image/png"},
		{Path: "e.png", Size: 1, ContentType: "image/png"},
		{Path: "small.png", Size: 1, ContentType: "image/png"},
	}}
	summary := "![](missing.png) ![](fake.png) ![](big.png) ![](a.png) ![](b.png) ![](c.png) ![](d.png) ![](e.png)"
	var paths []string
	for _, f := range domain.PicturesToShow(summary, m) {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, " ") != "a.png b.png c.png d.png" {
		t.Errorf("picked %v: want the four that fill the total, nothing past it", paths)
	}
}
