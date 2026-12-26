package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// caseRow is one row of a Regression check's cases.json: a case, what it expects and the steps, the screen before and
// after the change with a picture of each, the word and its note. Film adds a recording beside the after picture.
type caseRow struct {
	Case, Expected, Steps string
	BeforeShot, AfterShot bool
	Film                  bool
	Before, After         string
	Result, Note          string
}

// passed is a row that passed, with a picture of the screen before and after.
func passed(id, expected, steps string) caseRow {
	return caseRow{Case: id, Expected: expected, Steps: steps, BeforeShot: true, Before: "As expected on main", AfterShot: true, After: "As expected", Result: "Pass"}
}

// cells is the row as cases.json holds it, keyed by the declared columns, an empty column left out.
func (r caseRow) cells() map[string]any {
	row := map[string]any{"Case": r.Case, "Expected": r.Expected, "Result": r.Result}
	for k, v := range map[string]string{"Steps": r.Steps, "Before": r.Before, "After": r.After, "Note": r.Note} {
		if v != "" {
			row[k] = v
		}
	}
	if r.BeforeShot {
		row["Before shot"] = []string{"shots/" + r.Case + "-before.png"}
	}
	var after []string
	if r.AfterShot {
		after = append(after, "shots/"+r.Case+"-after.png")
	}
	if r.Film {
		after = append(after, "shots/"+r.Case+".webm")
	}
	if len(after) > 0 {
		row["After shot"] = after
	}
	return row
}

// checkFolder is the folder a Regression check publishes, as the organisation's check writes it: index.md, which includes
// the cases table and folds the steps with their pictures, cases.json, the technical log and the pictures.
func checkFolder(build string, rows []caseRow) (map[string][]byte, error) {
	files := map[string][]byte{"log.md": []byte("# Technical log\n\nBuild " + build + " against main, " + fmt.Sprint(len(rows)) + " cases.\n")}
	var table []map[string]any
	var md strings.Builder
	md.WriteString("![[cases]]\n\n<details><summary>Step by step, with pictures</summary>\n\n| # | Step | What the user did | Screen |\n|---|---|---|---|\n")
	for i, r := range rows {
		table = append(table, r.cells())
		shade := uint8(40 * (i % 5))
		if r.BeforeShot {
			files["shots/"+r.Case+"-before.png"] = picture(color.RGBA{R: 200, G: 210 - shade, B: 230, A: 255})
		}
		if r.AfterShot {
			files["shots/"+r.Case+"-after.png"] = picture(color.RGBA{R: 120 + shade, G: 200, B: 140, A: 255})
			fmt.Fprintf(&md, "| %d | %s | %s | ![](shots/%s-after.png) |\n", i+1, r.Case, strings.SplitN(r.Steps, "\n", 2)[0], r.Case)
		}
		if r.Film {
			files["shots/"+r.Case+".webm"] = []byte("a recording of " + r.Case)
		}
	}
	data, err := json.MarshalIndent(table, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("cases.json: %w", err)
	}
	files["cases.json"] = data
	md.WriteString("\n</details>\n\nBuild `" + build + "`, compared with `main` · [Technical log](log.md)\n")
	files["index.md"] = []byte(md.String())
	return files, nil
}

// picture is a small screenshot stand-in of one colour with a darker bar where a page's header would be.
func picture(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := range 200 {
		for x := range 320 {
			px := c
			if y < 28 {
				px = color.RGBA{R: c.R / 2, G: c.G / 2, B: c.B / 2, A: 255}
			}
			img.SetRGBA(x, y, px)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// upload puts each file in the blob store under task id, as a runner puts a folder it publishes, and gives the manifest
// that opens on entry.
func upload(ctx context.Context, blobs domain.BlobStore, id domain.TaskID, entry string, files map[string][]byte) (domain.ResultManifest, error) {
	m := domain.ResultManifest{Entry: entry}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		f, err := putBlob(ctx, blobs, id, p, files[p])
		if err != nil {
			return m, err
		}
		m.Files = append(m.Files, f)
	}
	return m, nil
}

// putBlob puts the file at p through an address the blob store signs, as a runner does.
func putBlob(ctx context.Context, blobs domain.BlobStore, id domain.TaskID, p string, data []byte) (domain.ResultFile, error) {
	sum := domain.BlobSum(sha256.Sum256(data))
	up, err := blobs.PresignPut(ctx, domain.ResultBlobKey(id, sum), int64(len(data)), sum, 15*time.Minute)
	if err != nil {
		return domain.ResultFile{}, fmt.Errorf("address %s: %w", p, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, up.URL, bytes.NewReader(data))
	if err != nil {
		return domain.ResultFile{}, fmt.Errorf("put %s: %w", p, err)
	}
	for k, v := range up.Header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return domain.ResultFile{}, fmt.Errorf("put %s: %w", p, err)
	}
	_ = res.Body.Close()
	if res.StatusCode/100 != 2 {
		return domain.ResultFile{}, fmt.Errorf("put %s: the blob store answered %s", p, res.Status)
	}
	return domain.ResultFile{Path: p, Size: int64(len(data)), Sum: sum, ContentType: fileType(p)}, nil
}

func fileType(p string) string {
	if path.Ext(p) == ".md" {
		return "text/markdown; charset=utf-8"
	}
	if t := mime.TypeByExtension(path.Ext(p)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// filePublisher publishes a folder's files through the task service, with the blob store that holds them.
type filePublisher struct {
	svc   *task.Service
	blobs domain.BlobStore
}

// publish publishes files as the next version of task id the way the publish tool does: put in the blob store, the
// report the markdown entry or the index.md beside an HTML one, checked against the outputs spec declares.
func (f filePublisher) publish(ctx context.Context, id domain.TaskID, spec domain.TaskSpec, line string, files map[string][]byte) error {
	svc, blobs := f.svc, f.blobs
	entry := "index.md"
	if _, ok := files["index.html"]; ok {
		entry = "index.html"
	}
	m, err := upload(ctx, blobs, id, entry, files)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(append([]byte(line), files["index.md"]...))
	_, err = svc.Publish(ctx, id, task.PublishInput{
		Line: line, Summary: string(files["index.md"]), Report: len(files["index.md"]) > 0, EntryURL: "/results/" + string(id) + "/" + task.EntryURLVersion,
		Digest: fmt.Sprintf("files-%x", sum[:8]), Manifest: &m, Words: spec.Words(), Declared: spec.Outputs,
	})
	return wrap("publish", err)
}

// publishedCheck has a Regression check run publish its folder: the report and, from the same publish, its cases table.
func publishedCheck(line, build string, rows []caseRow) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(4 * time.Minute)
		spec, err := yamlfile.ParseTaskSpec([]byte(regressionCheck))
		if err != nil {
			return fmt.Errorf("the regression check: %w", err)
		}
		files, err := checkFolder(build, rows)
		if err != nil {
			return err
		}
		versions, err := s.db.Versions(ctx, s.id)
		if err != nil {
			return wrap("versions", err)
		}
		s.version = len(versions) + 1
		return filePublisher{s.svc, s.blobs}.publish(ctx, s.id, spec, line, files)
	}
}
