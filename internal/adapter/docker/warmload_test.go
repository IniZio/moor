package docker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// warmHost puts a docker on the PATH that holds a warm state "warm:<key>" and "warm-<key>" per key, as files under
// the returned directory, and removes them on rm. A key holding "kill" is a loaded host: its container listing is killed.
func warmHost(t *testing.T, keys ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range keys {
		for kind, name := range map[string]string{"img": "warm:" + k, "vol": "warm-" + k} {
			if err := os.MkdirAll(filepath.Join(dir, kind), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, kind, k), []byte(name+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	script := `#!/bin/sh
d=` + dir + `
for last; do :; done
of() { case "$last" in label=moor.warm=*) cat $d/$1/"${last#label=moor.warm=}" 2>/dev/null;; label=moor.warm) cat $d/$1/* 2>/dev/null;; esac; }
case "$1 $2" in
"image ls") of img;;
"volume ls") of vol;;
"ps -a") case "$last" in *kill*) kill -9 $$;; esac;;
"image inspect") [ "$3" = --format ] && { echo 7; exit 0; }; shift 2; sep='['; for r; do case "$r" in *kill*) kill -9 $$;; esac
  printf '%s{"Id":"%s","Config":{"Labels":{"moor.warm":"%s"}}}' "$sep" "$r" "${r#warm:}"; sep=','; done; echo ']';;
"volume inspect") shift 2; sep='['; for v; do printf '%s{"Name":"%s","Labels":{"moor.warm":"%s"}}' "$sep" "$v" "${v#warm-}"; sep=','; done; echo ']';;
"image rm") shift 2; for r; do rm $d/img/"${r#warm:}"; done;;
"volume rm") shift 2; for v; do rm $d/vol/"${v#warm-}"; done;;
"run --rm") echo "9 /v";;
esac
exit 0
`
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestAWarmStateTheLoadedHostCannotAnswerForIsSkippedAndTheOthersStillGo(t *testing.T) {
	dir := warmHost(t, "a", "kill", "c")
	d, err := New(Config{Prefix: "moorft-wr"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.RemoveWarm(context.Background(), []string{"a", "kill", "c"})
	if !slices.Equal(goneKeys(got), []string{"a", "c"}) || !slices.Equal(got.Failed, []string{"kill"}) {
		t.Fatalf("removed %+v, want a and c gone and kill left for the next pass", got)
	}
	if err == nil || !strings.Contains(err.Error(), "remove the warm state kill") {
		t.Errorf("the error is %v, want the key that failed named", err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*", "*"))
	if want := []string{filepath.Join(dir, "img", "kill"), filepath.Join(dir, "vol", "kill")}; !slices.Equal(left, want) {
		t.Errorf("the host still holds %v, want %v", left, want)
	}
}
