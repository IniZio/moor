package domain

import "testing"

func TestALockNamesTheSettingsVersionAndTheRepositorySpecVersionItStartedUnderAndZeroForNone(t *testing.T) {
	cases := []struct {
		stamp string
		want  int
	}{
		{"v12 sha256:1b1b1b1b1b1b", 12},
		{"v3", 3},
		{"", 0},
		{"v0 sha256:1b1b1b1b1b1b", 0},
		{"sha256:1b1b1b1b1b1b", 0},
		{"vx sha256:1b1b1b1b1b1b", 0},
	}
	for _, c := range cases {
		if got := (Lock{Settings: c.stamp}).SettingsVersion(); got != c.want {
			t.Errorf("settings stamp %q names v%d, want v%d", c.stamp, got, c.want)
		}
		if got := (Lock{RepoSpec: c.stamp}).RepoSpecVersion(); got != c.want {
			t.Errorf("repository spec stamp %q names v%d, want v%d", c.stamp, got, c.want)
		}
	}
	if l := (Lock{Settings: "v4 sha256:1b1b1b1b1b1b"}); l.RepoSpecVersion() != 0 || (Lock{RepoSpec: "v5"}).SettingsVersion() != 0 {
		t.Errorf("a stamp of one document names a version of the other")
	}
}
