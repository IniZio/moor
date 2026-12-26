package domain_test

import (
	"testing"
)

func TestDrawShowsFilesCellsAsPictures(t *testing.T) {
	d := sectionThree(t)
	has := func(p string) bool { return files(p) || p == "logs/run.log" }
	rows := `[{"case":"login","evidence":["shots/a.png","logs/run.log"],"result":"Pass"}]`
	checked, err := d.Check("cases", "cases.json", []byte(rows), has, []string{"report"})
	if err != nil {
		t.Fatal(err)
	}
	want := "| case | evidence | result | reason |\n| --- | --- | --- | --- |\n| login | ![](shots/a.png) [run.log](logs/run.log) | Pass |  |"
	if checked.Drawn != want {
		t.Errorf("drawn\n%s\nwant\n%s", checked.Drawn, want)
	}
}
