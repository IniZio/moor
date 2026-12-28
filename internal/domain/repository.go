package domain

import (
	"errors"
	"time"
)

var (
	ErrNoSetupLine    = errors.New("the repository's settings have no setup command")
	ErrNotAllowed     = errors.New("the app is not installed on the repository")
	ErrNoMachineAlive = errors.New("no machine is online to build on")
)

// AppInstallURL is the page where the GitHub App of public name slug is installed on more repositories, empty with no slug.
func AppInstallURL(slug string) string {
	if slug == "" {
		return ""
	}
	return "https://github.com/apps/" + slug + "/installations/new"
}

// RepositoryInfo is what the Repositories screen shows of one repository: its facts from the settings and the team's
// home, and its warm rows on each machine.
type RepositoryInfo struct {
	Repo       Repo
	Allowed    bool
	Setup      string
	HomeCommit Commit
	// HomeError says why the home could not be read, in which case Setup and Skills are unknown.
	HomeError string
	Skills    int
	// HasFolder says the team's home has a folder for the repository.
	HasFolder bool
	Machines  []RepositoryMachine
}

// RepositoryMachine is one machine and the repository's warm rows on it, the newest queued first, and its git mirror
// there, nil when it has none.
type RepositoryMachine struct {
	Machine RunnerID
	Name    string
	State   MachineState
	Rows    []WarmRow
	Mirror  *MirrorRow
}

// PrepareFailure is the newest failed state of a repository that can be prepared, when none of its machines has a
// state ready or one under way, so tasks start cold and nothing tries again. It is nil when it has no such failure.
func (r RepositoryInfo) PrepareFailure() *WarmRow {
	if !r.Allowed || r.Setup == "" {
		return nil
	}
	var out *WarmRow
	for _, m := range r.Machines {
		pick := m.Pick()
		switch {
		case m.Active() != nil || pick.Use != nil:
			return nil
		case pick.Failed != nil && (out == nil || pick.Failed.Ended().After(out.Ended())):
			out = pick.Failed
		}
	}
	return out
}

func (m RepositoryMachine) Active() *WarmRow {
	for _, phase := range []WarmPhase{WarmBuilding, WarmPreparing, WarmSaving, WarmChecking, WarmQueued} {
		if r := newest(m.Rows, phase, func(r *WarmRow) time.Time { return r.QueuedAt }); r != nil {
			return r
		}
	}
	return nil
}

func (m RepositoryMachine) Pick() WarmPick { return PickWarm(m.Rows, true, "") }

func (m RepositoryMachine) Last() *WarmRow {
	var out *WarmRow
	for i := range m.Rows {
		r := &m.Rows[i]
		if (r.Phase == WarmReady || r.Phase == WarmFailed) && (out == nil || r.Ended().After(out.Ended())) {
			out = r
		}
	}
	return out
}

// BuildQueued says on which machines a build was queued and on which one already under way kept it from being.
type BuildQueued struct {
	Queued  []string
	Busy    []string
	Waiting []string
}
