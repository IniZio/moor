package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const (
	auditSkill  = "---\nname: dependency-audit\ndescription: Audit the dependencies.\n---\nRun the audit and list what is outdated.\n"
	deploySkill = "---\nname: deploy-notes\ndescription: Write deploy notes.\n---\nWrite them in plain words.\n"
	auditScript = "#!/bin/sh\necho outdated\n"
)

// homePortal starts a portal whose home folder holds the files, in a temporary folder it gives.
func homePortal(t *testing.T, files map[string]string) (pt *portal, dir string) {
	t.Helper()
	dockerTest(t)
	dir = t.TempDir()
	home := filepath.Join(dir, "home")
	for name, text := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(home, name), []byte(text), mode))
	}
	pt = &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}
	pt.start(t)
	return pt, dir
}

// skillsDesk starts a task on a portal whose home folder holds the files, and gives its desk and a way to end it.
func skillsDesk(t *testing.T, prefix string, files map[string]string) (desk string, end func()) {
	t.Helper()
	pt, dir := homePortal(t, files)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	id, svc := runningOn(t, pt, build(t, dir, "cmd/runner"), dir, prefix)
	return prefix + "-" + string(id) + "-desk", func() {
		_, err := svc.Cancel(context.Background(), id)
		must(t, err)
		eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
	}
}

func deskRead(t *testing.T, desk, path string) string {
	t.Helper()
	out, err := runCmd("docker", "exec", desk, "cat", path)
	if err != nil {
		t.Fatalf("read %s in the desk: %v: %s", path, err, out)
	}
	return out
}

// skillsInTheBox proves the Box shell reads the skills the desk placed, at the same path and mode, and cannot change them.
func skillsInTheBox(t *testing.T, box, path, text string) {
	t.Helper()
	wakeBox(t, strings.TrimSuffix(box, "-box")+"-desk")
	if out, err := runCmd("docker", "exec", box, "true"); err != nil {
		t.Fatalf("the Box %s is not running, so the check below would prove nothing: %v: %s", box, err, out)
	}
	if got, err := runCmd("docker", "exec", box, "cat", "/skills/"+path); err != nil || got != text {
		t.Errorf("the Box reads /skills/%s as %q (%v), want the home's bytes %q", path, got, err, text)
	}
	if out, err := runCmd("docker", "exec", box, "touch", "/skills/"+path); err == nil {
		t.Errorf("the Box wrote into /skills: %s", out)
	}
}

func boxRunsTheSkillScript(t *testing.T, box string) {
	t.Helper()
	const script = "/skills/dependency-audit/scripts/list.sh"
	if out, err := runCmd("docker", "exec", box, script); err != nil || out != "outdated\n" {
		t.Errorf("the Box ran the skill's script: %q (%v), want its output", out, err)
	}
	if mode, _ := runCmd("docker", "exec", box, "stat", "-c", "%a", script); strings.TrimSpace(mode) != "555" {
		t.Errorf("the script's mode in the Box is %q, want 555", mode)
	}
}

func TestTheDeskHoldsTheOrganisationSkillsUnpackedReadOnlyAndTheLauncherPlacesThem(t *testing.T) {
	desk, end := skillsDesk(t, "moors1-"+randHex(t, 4), map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n", "skills/skills.lock": "pins\n",
		"skills/dependency-audit/SKILL.md": auditSkill, "skills/dependency-audit/scripts/list.sh": auditScript, "skills/deploy-notes/SKILL.md": deploySkill,
	})
	var placed string
	eventually(t, time.Minute, "the stand-in's record of the skills", func() bool {
		placed, _ = runCmd("docker", "exec", desk, "cat", "/desk/skills.out")
		return strings.Contains(placed, "placed:")
	})
	want := "placed: dependency-audit deploy-notes\ninstructions: 1\nOrganisation skills are available, named dependency-audit, deploy-notes. A task names one as /<name>, maybe with flags. Invoke it with your skill tool and pass the flags as its arguments. If the tool refuses, read /skills/<name>/SKILL.md and follow it with those flags.\n"
	if placed != want {
		t.Errorf("the stand-in recorded:\n%s\nwant:\n%s", placed, want)
	}
	for path, text := range map[string]string{
		"dependency-audit/SKILL.md": auditSkill, "dependency-audit/scripts/list.sh": auditScript, "deploy-notes/SKILL.md": deploySkill,
	} {
		for _, root := range []string{"/skills/", "/home/node/.standin/skills/"} {
			if got := deskRead(t, desk, root+path); got != text {
				t.Errorf("%s%s holds %q, want the home's bytes %q", root, path, got, text)
			}
		}
	}
	box := strings.TrimSuffix(desk, "-desk") + "-box"
	skillsInTheBox(t, box, "dependency-audit/SKILL.md", auditSkill)
	boxRunsTheSkillScript(t, box)
	if out, err := runCmd("docker", "exec", desk, "touch", "/skills/dependency-audit/new.md"); err == nil {
		t.Errorf("the session wrote into /skills: %s", out)
	}
	if mode, _ := runCmd("docker", "exec", desk, "stat", "-c", "%a", "/skills/dependency-audit/scripts/list.sh"); strings.TrimSpace(mode) != "555" {
		t.Errorf("the script's mode is %q, want 555: executable and read-only", mode)
	}
	if out, err := runCmd("docker", "exec", desk, "test", "-e", "/skills/skills.lock"); err == nil {
		t.Errorf("the lock file was placed as a skill: %s", out)
	}
	end()
}

func TestADeskOfAHomeWithNoSkillsHasNoneAndNoLineInItsInstructions(t *testing.T) {
	desk, end := skillsDesk(t, "moors2-"+randHex(t, 4), map[string]string{"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n"})
	var placed string
	eventually(t, time.Minute, "the stand-in's record of the skills", func() bool {
		placed, _ = runCmd("docker", "exec", desk, "cat", "/desk/skills.out")
		return strings.Contains(placed, "placed:")
	})
	if placed != "placed:\ninstructions: 0\n" {
		t.Errorf("the stand-in recorded %q, want no skills and no line", placed)
	}
	if left, _ := runCmd("docker", "exec", desk, "ls", "-A", "/skills"); strings.TrimSpace(left) != "" {
		t.Errorf("/skills holds %q", left)
	}
	if got := deskRead(t, desk, "/desk/AGENTS.md"); strings.Contains(got, "Organisation skills") {
		t.Error("the instructions name organisation skills")
	}
	end()
}

const shopTeamNotes = "- Subjects read [WP-n] area: what. <!-- from: task/7, kind: repo -->\n"

const shopNotes = "---\nname: shop-web\ndescription: Verify the shop.\n---\nStart it with make dev and sign in as ana.\n"

func TestTheDeskOfATaskGetsItsRepositorysSkillsAndTheLineThatNamesThemApartFromTheOrganisationsOwn(t *testing.T) {
	const shopDeploy = "---\nname: deploy-notes\ndescription: Deploy the shop.\n---\nDeploy it with make ship.\n"
	const shop = "repos/github.com/example-org/shop-web/"
	desk, end := skillsDesk(t, "moors3-"+randHex(t, 4), map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n", "skills/deploy-notes/SKILL.md": deploySkill, "skills/dependency-audit/SKILL.md": auditSkill,
		shop + "run-locally/SKILL.md": shopNotes, shop + "run-locally/seed.sh": auditScript, shop + "seed-data/SKILL.md": shopNotes,
		shop + "deploy-notes/SKILL.md": shopDeploy,
		shop + "setup":                 "true\n", shop + "patches/a.patch": "diff\n",
		"repos/github.com/example-org/api/smoke/SKILL.md": "api smoke\n",
		shop + "AGENTS.md": shopTeamNotes, "repos/github.com/example-org/api/AGENTS.md": "- api notes\n",
	})
	var placed string
	eventually(t, time.Minute, "the stand-in's record of the skills", func() bool {
		placed, _ = runCmd("docker", "exec", desk, "cat", "/desk/skills.out")
		return strings.Contains(placed, "placed:")
	})
	if got := deskRead(t, desk, "/desk/notes/AGENTS.md"); got != shopTeamNotes {
		t.Errorf("/desk/notes/AGENTS.md holds %q, want the shop's organisation notes %q", got, shopTeamNotes)
	}
	if !strings.HasPrefix(placed, "placed: dependency-audit deploy-notes run-locally seed-data\ninstructions: 1\nOrganisation skills are available, named dependency-audit. A task names one as /<name>, maybe with flags. Invoke it with your skill tool and pass the flags as its arguments. If the tool refuses, read /skills/<name>/SKILL.md ") {
		t.Errorf("the stand-in recorded %q: the organisation skills line names the repository's skills", placed)
	}
	for path, text := range map[string]string{
		"run-locally/SKILL.md": shopNotes, "run-locally/seed.sh": auditScript, "seed-data/SKILL.md": shopNotes,
		"deploy-notes/SKILL.md": shopDeploy, "dependency-audit/SKILL.md": auditSkill,
	} {
		if got := deskRead(t, desk, "/skills/"+path); got != text {
			t.Errorf("/skills/%s holds %q, want the home's bytes %q", path, got, text)
		}
	}
	instructions := deskRead(t, desk, "/desk/AGENTS.md")
	if !strings.Contains(instructions, "This repository has its own skills from the organisation, named deploy-notes, run-locally, seed-data. Read the ones that fit the task before you change anything.") {
		t.Errorf("the instructions do not name the repository's own skills: %s", instructions)
	}
	if strings.Contains(instructions, "repository-notes") || strings.Contains(instructions, ".repository-skills") || strings.Contains(instructions, "WP-n") {
		t.Errorf("the instructions name a file the desk keeps to itself: %s", instructions)
	}
	if listing, _ := runCmd("docker", "exec", desk, "find", "/skills", "-name", "setup", "-o", "-name", "*.patch", "-o", "-name", "smoke", "-o", "-name", ".repository-skills", "-o", "-name", ".team-notes.md"); strings.TrimSpace(listing) != "" {
		t.Errorf("a setup file, a patch, the skills list, the notes file or another repository's skills reached the desk: %s", listing)
	}
	skillsInTheBox(t, strings.TrimSuffix(desk, "-desk")+"-box", "run-locally/SKILL.md", shopNotes)
	end()
}

func TestTheDeskOfATaskWhoseRepositoryHasNoSkillsGetsNoLineAboutThem(t *testing.T) {
	desk, end := skillsDesk(t, "moors4-"+randHex(t, 4), map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n", "skills/deploy-notes/SKILL.md": deploySkill,
		"repos/github.com/example-org/api/smoke/SKILL.md": "api smoke\n", "repos/github.com/example-org/api/AGENTS.md": "- api notes\n",
	})
	var placed string
	eventually(t, time.Minute, "the stand-in's record of the skills", func() bool {
		placed, _ = runCmd("docker", "exec", desk, "cat", "/desk/skills.out")
		return strings.Contains(placed, "placed:")
	})
	if out, err := runCmd("docker", "exec", desk, "test", "-e", "/desk/notes/AGENTS.md"); err == nil {
		t.Errorf("another repository's organisation notes reached the desk: %s", out)
	}
	if !strings.HasPrefix(placed, "placed: deploy-notes\ninstructions: 1\n") {
		t.Errorf("the stand-in recorded %q", placed)
	}
	if got := deskRead(t, desk, "/desk/AGENTS.md"); strings.Contains(got, "its own skills") {
		t.Errorf("the instructions name repository skills: %s", got)
	}
	end()
}
