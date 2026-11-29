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
	if os.Getenv(dockerEnv) != "1" {
		t.Skipf("%s is not 1: this test starts real containers, run it with make test-docker", dockerEnv)
	}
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

// skillsAbsentFromTheBox proves the claim in the desk's instructions that a shell command, which runs in the Box, cannot see /skills.
func skillsAbsentFromTheBox(t *testing.T, box string) {
	t.Helper()
	if out, err := runCmd("docker", "exec", box, "true"); err != nil {
		t.Fatalf("the Box %s is not running, so the check below would prove nothing: %v: %s", box, err, out)
	}
	for _, path := range []string{"/skills", "/skills/dependency-audit/SKILL.md"} {
		if out, err := runCmd("docker", "exec", box, "test", "-e", path); err == nil {
			t.Errorf("%s exists in the Box: %s", path, out)
		}
	}
}

func TestTheDeskHoldsTheTeamSkillsUnpackedReadOnlyAndTheLauncherPlacesThem(t *testing.T) {
	desk, end := skillsDesk(t, "moors1-"+randHex(t, 4), map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n", "skills/skills.lock": "pins\n",
		"skills/dependency-audit/SKILL.md": auditSkill, "skills/dependency-audit/scripts/list.sh": auditScript, "skills/deploy-notes/SKILL.md": deploySkill,
	})
	var placed string
	eventually(t, time.Minute, "the stand-in's record of the skills", func() bool {
		placed, _ = runCmd("docker", "exec", desk, "cat", "/desk/skills.out")
		return strings.Contains(placed, "placed:")
	})
	want := "placed: dependency-audit deploy-notes\ninstructions: 1\nTeam skills are available, named dependency-audit, deploy-notes. Each is the folder /skills/<name>, with a SKILL.md in it. The folders are on your own side, not in the Box, so a shell command cannot see them, but your file-reading tool can. When the task names one, read its SKILL.md and follow it.\n"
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
	skillsAbsentFromTheBox(t, strings.TrimSuffix(desk, "-desk")+"-box")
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
	if got := deskRead(t, desk, "/desk/instructions.md"); strings.Contains(got, "Team skills") {
		t.Error("the instructions name team skills")
	}
	end()
}

const shopNotes = "---\nname: shop-web\ndescription: Verify the shop.\n---\nStart it with make dev and sign in as ana.\n"

func TestTheDeskOfATaskGetsItsRepositorysNotesAndTheLineThatSaysToReadThemFirst(t *testing.T) {
	desk, end := skillsDesk(t, "moors3-"+randHex(t, 4), map[string]string{
		"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n", "skills/deploy-notes/SKILL.md": deploySkill,
		"repos/github.com/example-org/shop-web/SKILL.md": shopNotes, "repos/github.com/example-org/shop-web/seed.sh": auditScript,
		"repos/github.com/example-org/shop-web/setup": "true\n", "repos/github.com/example-org/shop-web/patches/a.patch": "diff\n",
		"repos/github.com/example-org/api/SKILL.md": "api notes\n",
	})
	var placed string
	eventually(t, time.Minute, "the stand-in's record of the skills", func() bool {
		placed, _ = runCmd("docker", "exec", desk, "cat", "/desk/skills.out")
		return strings.Contains(placed, "placed:")
	})
	if !strings.HasPrefix(placed, "placed: deploy-notes repository-notes\ninstructions: 1\nTeam skills are available, named deploy-notes. ") {
		t.Errorf("the stand-in recorded %q: the notes are a skill folder, and the team skills line does not name them", placed)
	}
	for path, text := range map[string]string{"repository-notes/SKILL.md": shopNotes, "repository-notes/seed.sh": auditScript, "deploy-notes/SKILL.md": deploySkill} {
		if got := deskRead(t, desk, "/skills/"+path); got != text {
			t.Errorf("/skills/%s holds %q, want the home's bytes %q", path, got, text)
		}
	}
	instructions := deskRead(t, desk, "/desk/instructions.md")
	if !strings.Contains(instructions, "This repository has notes from the team, the folder /skills/repository-notes, with a SKILL.md in it.") || !strings.Contains(instructions, "Read its SKILL.md first") {
		t.Errorf("the instructions do not tell the agent to read the notes first: %s", instructions)
	}
	if listing, _ := runCmd("docker", "exec", desk, "find", "/skills", "-name", "setup", "-o", "-name", "*.patch", "-o", "-name", "api*"); strings.TrimSpace(listing) != "" {
		t.Errorf("a setup file, a patch or another repository's notes reached the desk: %s", listing)
	}
	skillsAbsentFromTheBox(t, strings.TrimSuffix(desk, "-desk")+"-box")
	end()
}
