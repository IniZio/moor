package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearingHost is a docker whose first rm of t1's desk answers rmErr, and whose desk is listed once more before it is gone.
func clearingHost(t *testing.T, rmErr string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nd=" + dir + "\ncase \"$1 $2\" in\n" +
		"\"rm -f\") [ -f $d/rm ] && exit 0; touch $d/rm; echo '" + rmErr + "' >&2; exit 1;;\n" +
		"\"container inspect\") [ -f $d/seen ] && { echo 'Error: No such container: moorft-clear-t1-desk' >&2; exit 1; }; touch $d/seen; echo x;;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func clearDesk(t *testing.T) error {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-clear"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.clearPart(context.Background(), layout{spec: Spec{Key: Key{Task: "t1", Run: 1, Gen: 1}}}, Desk)
	return err
}

func TestClearingAPartWhoseRemovalIsAlreadyInProgressWaitsForItToGo(t *testing.T) {
	clearingHost(t, "Error response from daemon: removal of container moorft-clear-t1-desk is already in progress")
	if err := clearDesk(t); err != nil {
		t.Fatalf("clear: %v", err)
	}
}

func TestClearingAPartWhoseRemovalFailsForAnotherReasonFails(t *testing.T) {
	clearingHost(t, "Cannot connect to the Docker daemon")
	if err := clearDesk(t); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
		t.Fatalf("clear: %v, want the daemon's error", err)
	}
}
