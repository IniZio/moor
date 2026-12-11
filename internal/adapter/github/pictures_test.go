package github_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var shopTarget = domain.DeliveryTarget{Kind: "github.pull_request_comment", Ref: "example-org/shop-web#90"}

func storePictures(t *testing.T, r *rig, spec domain.SpecName, files ...domain.PictureFile) map[string]string {
	t.Helper()
	shown, err := r.adapter.StorePictures(context.Background(), shopTarget, spec, files)
	if err != nil {
		t.Fatal(err)
	}
	return shown
}

func TestPicturesAreStoredAsOneParentlessCommitUnderAHiddenRefAndShownFromIt(t *testing.T) {
	r := newRig(t)
	shown := storePictures(t, r, "PR evidence", domain.PictureFile{Path: "shots/home page.png", Body: []byte("png-1")}, domain.PictureFile{Path: "login.jpg", Body: []byte("jpg-1")})
	refs := r.fake.Evidence("example-org/shop-web")
	if len(refs) != 1 {
		t.Fatalf("refs %v, want one", refs)
	}
	for ref, c := range refs {
		if !strings.HasPrefix(ref, "refs/moor/evidence/pr-90/") || len(c.Parents) != 0 || len(c.Files) != 2 || c.Files["shots/home page.png"] != "png-1" {
			t.Errorf("ref %s holds %+v", ref, c)
		}
		want := "https://github.com/example-org/shop-web/blob/" + c.SHA + "/shots/home%20page.png?raw=true"
		if shown["shots/home page.png"] != want || shown["login.jpg"] != "https://github.com/example-org/shop-web/blob/"+c.SHA+"/login.jpg?raw=true" {
			t.Errorf("shown %v, want %s", shown, want)
		}
	}
	touchedOnlyEvidence(t, r)
}

// touchedOnlyEvidence fails when the App made or moved a ref outside refs/moor/evidence/, or wrote a file or a pull
// request.
func touchedOnlyEvidence(t *testing.T, r *rig) {
	t.Helper()
	for _, ref := range r.fake.RefWrites() {
		if !strings.HasPrefix(ref, "refs/moor/evidence/") {
			t.Errorf("wrote the ref %s", ref)
		}
	}
	for _, c := range r.fake.Calls() {
		if strings.Contains(c.Path, "/contents/") || strings.Contains(c.Path, "/pulls") {
			t.Errorf("touched a file or pull request: %s %s", c.Method, c.Path)
		}
	}
}

func TestEachSavedTaskKeepsItsOwnRefAndANewWriteMovesOnlyItsOwn(t *testing.T) {
	r := newRig(t)
	storePictures(t, r, "PR evidence", domain.PictureFile{Path: "a.png", Body: []byte("old")})
	review := storePictures(t, r, "review", domain.PictureFile{Path: "r.png", Body: []byte("review")})
	again := storePictures(t, r, "PR evidence", domain.PictureFile{Path: "b.png", Body: []byte("new")})
	refs := r.fake.Evidence("example-org/shop-web")
	if len(refs) != 2 {
		t.Fatalf("refs %v, want one per saved task", refs)
	}
	var files []string
	for _, c := range refs {
		for p := range c.Files {
			files = append(files, p)
		}
		if strings.Contains(again["b.png"], c.SHA) == strings.Contains(review["r.png"], c.SHA) {
			t.Errorf("commit %s is shown by both tasks or neither: %v %v", c.SHA, again, review)
		}
	}
	if strings.Join(slices.Sorted(slices.Values(files)), " ") != "b.png r.png" {
		t.Errorf("files %v: the old picture should have gone with its write, the other task's should stay", files)
	}
}

func TestAnAppWithoutContentsWriteIsToldApartAndStoresNothing(t *testing.T) {
	r := newRig(t)
	r.fake.DenyContents(true)
	_, err := r.adapter.StorePictures(context.Background(), shopTarget, "PR evidence", []domain.PictureFile{{Path: "a.png", Body: []byte("x")}})
	if !errors.Is(err, domain.ErrNoContentsWrite) || err.Error() != "the GitHub App needs contents: write on example-org/shop-web to show pictures in the comment" {
		t.Errorf("error %v", err)
	}
	if refs := r.fake.Evidence("example-org/shop-web"); len(refs) != 0 {
		t.Errorf("refs %v", refs)
	}
}

func TestTheCommentShowsStoredPicturesAtTheirCommitAndLinksTheRest(t *testing.T) {
	r := newRig(t)
	s := domain.Section{
		Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "8 passed", URL: "https://results.example/pages/7",
		Summary:  "| step | shot |\n|---|---|\n| 1 | ![home](shots/home.png) |\n\n<details>\n<summary>More</summary>\n\n![](shots/more.png)\n\n</details>",
		Pictures: map[string]string{"shots/home.png": "https://github.com/example-org/shop-web/blob/c0ffee/shots/home.png?raw=true"},
	}
	body := r.adapter.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
	for _, want := range []string{
		`| 1 | <img src="https://github.com/example-org/shop-web/blob/c0ffee/shots/home.png?raw=true" alt="home" width="400"> |`,
		"[more.png](https://results.example/pages/7/files/shots/more.png)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "](shots/") {
		t.Errorf("a relative picture reached the comment:\n%s", body)
	}
}

// GitHub takes about a second for a call, so a report of many pictures must not need a call for each.
func TestManyPicturesTakeNoMoreCallsThanTwo(t *testing.T) {
	r := newRig(t)
	calls := func(n int) int {
		files := make([]domain.PictureFile, n)
		for i := range files {
			files[i] = domain.PictureFile{Path: fmt.Sprintf("shots/%d.png", i), Body: fmt.Appendf(nil, "png %d", i)}
		}
		before := len(r.fake.Calls())
		storePictures(t, r, "PR evidence", files...)
		for _, c := range r.fake.Evidence("example-org/shop-web") {
			if len(c.Files) != n || c.Files["shots/0.png"] != "png 0" {
				t.Errorf("stored %d pictures, want %d", len(c.Files), n)
			}
		}
		return len(r.fake.Calls()) - before
	}
	calls(1)
	if few, many := calls(2), calls(domain.MaxShownPictures); many != few {
		t.Errorf("%d pictures took %d calls, two took %d", domain.MaxShownPictures, many, few)
	}
}

func TestPicturesInNestedFoldersAreAllStored(t *testing.T) {
	r := newRig(t)
	storePictures(t, r, "PR evidence", domain.PictureFile{Path: "a/b/c.png", Body: []byte("1")}, domain.PictureFile{Path: "a/b.png", Body: []byte("2")},
		domain.PictureFile{Path: "a.png", Body: []byte("3")}, domain.PictureFile{Path: "a/b0.png", Body: []byte("4")})
	for _, c := range r.fake.Evidence("example-org/shop-web") {
		if want := map[string]string{"a/b/c.png": "1", "a/b.png": "2", "a.png": "3", "a/b0.png": "4"}; !maps.Equal(c.Files, want) {
			t.Errorf("stored %v, want %v", c.Files, want)
		}
	}
}
