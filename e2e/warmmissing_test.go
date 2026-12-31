package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWarmStateWhoseImageLeftTheHostIsForgottenAndTheBoxStartsWithoutIt(t *testing.T) {
	prefix := "moorwm-" + randHex(t, 4)
	pt, dir := homePortal(t, map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n",
	})
	saveSetup(t, pt.dsn, setupLine)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	id, svc, db := startedOn(t, pt, build(t, "cmd/runner"), dir, prefix)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	ctx := context.Background()
	cur, err := db.Load(ctx, id)
	must(t, err)

	// A state the host had, whose image a prune took: its golden volume stays, its image is gone.
	key, volume := "e2e"+randHex(t, 8), prefix+"-warm-gone"
	docker(t, "volume", "create", volume)
	row := domain.WarmRow{Repo: shopWeb, Machine: cur.Runner, Key: key, Phase: domain.WarmQueued, Branch: "main", Commit: "c1", Dir: "shop-web", QueuedAt: time.Now()}
	_, err = db.QueueWarm(ctx, row)
	must(t, err)
	row.Phase = domain.WarmBuilding
	moved, err := db.MoveWarm(ctx, domain.WarmQueued, row)
	must(t, err)
	if !moved {
		t.Fatal("the planted state was taken as a build")
	}
	row.Phase, row.Image, row.Volume, row.BuiltAt = domain.WarmReady, prefix+"-warm:gone", volume, time.Now()
	must(t, db.EndWarm(ctx, row))

	box := wakeBox(t, prefix+"-"+string(id)+"-desk")
	if got, err := runCmd("docker", "exec", box, "cat", "/workspace/shop-web/setup-ran.txt"); err != nil || strings.TrimSpace(got) != "42" {
		t.Errorf("the setup line left %q, %v in the Box started without the state", got, err)
	}
	if !slices.Contains(noteTexts(t, pt, id), domain.NoteText(domain.PhaseWarm, domain.ColdMissing)) {
		t.Errorf("no note says the warm state was missing: %q", noteTexts(t, pt, id))
	}
	rows, err := db.MachineWarm(ctx, cur.Runner)
	must(t, err)
	if slices.ContainsFunc(rows, func(w domain.WarmRow) bool { return w.Key == key }) {
		t.Errorf("the state the host lacks is still listed: %+v", rows)
	}
	_, err = svc.Cancel(ctx, id)
	must(t, err)
	_, _ = runCmd("docker", "volume", "rm", "-f", volume)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
}
