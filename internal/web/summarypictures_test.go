package web

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheRunPageShowsASummarysPicturesFromTheVersionsOwnFiles(t *testing.T) {
	md := "| step | shot |\n|---|---|\n| 1 | ![home](shots/höme.png) |"
	got := summaryHTML(md, "https://portal.example/results/9/1", func(p string) string { return "/files/9/1/" + escapePath(p) + "?exp=1&sig=s" })
	if !strings.Contains(got, `<img src="/files/9/1/shots/h%C3%B6me.png?exp=1&amp;sig=s" alt="home">`) {
		t.Errorf("the page lacks the picture:\n%s", got)
	}
}

func TestARunPageWithNoFilesLinksEachPictureToTheResultPage(t *testing.T) {
	got := summaryHTML("see ![](shots/home.png)", "https://portal.example/results/9/1", nil)
	if strings.Contains(got, "<img") || !strings.Contains(got, `href="https://portal.example/results/9/1"`) || !strings.Contains(got, ">home.png</a>") {
		t.Errorf("got %s", got)
	}
}

func TestTheReplyStepSaysWhyPicturesShowAsLinks(t *testing.T) {
	task, rows := reviewed()
	why := "the GitHub App needs contents: write on example-org/shop-web to show pictures in the comment"
	rows = append(rows[:len(rows)-2], append([]domain.EventRow{noteRowAt(rows[len(rows)-2], domain.NoteText(domain.PhasePicturesFailed, why))}, rows[len(rows)-2:]...)...)
	answer := partOf(t, buildRun(task, rows, start.Add(time.Hour)), "answer").Steps
	if len(answer) != 1 || !strings.Contains(strings.Join(answer[0].Log, "|"), "Pictures show as links: "+why) {
		t.Errorf("answer steps = %+v", answer)
	}
}

func noteRowAt(before domain.EventRow, text string) domain.EventRow {
	return domain.EventRow{Task: before.Task, Seq: before.Seq, At: before.At, Kind: domain.KindNote, Data: []byte(`{"text":"` + text + `"}`)}
}

func TestAPublishedRowOfFilesShowsItsPicturesFromThem(t *testing.T) {
	task, rows := reviewed()
	for i := range rows {
		if rows[i].Kind == domain.KindPublished {
			rows[i].Data = []byte(`{"version":2,"line":"ok","summary":"![home](home.png)","entry_url":"https://portal.example/results/142/2","files":true}`)
		}
	}
	v := buildRunWith(task, rows, start.Add(time.Hour), runLinks{files: func(n int, p string) string { return "/files/142/" + strconv.Itoa(n) + "/" + p + "?sig=s" }})
	if v.result() == nil || !strings.Contains(v.result().Summary, `src="/files/142/2/home.png?sig=s"`) {
		t.Errorf("result %+v", v.result())
	}
}
