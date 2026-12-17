package web

import (
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type jsonBuild struct {
	State      string     `json:"state"`
	Key        string     `json:"key"`
	Branch     string     `json:"branch"`
	Commit     string     `json:"commit"`
	HomeCommit string     `json:"home_commit"`
	QueuedAt   time.Time  `json:"queued_at"`
	StartedAt  *time.Time `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
	BuiltAt    *time.Time `json:"built_at"`
	Seconds    *int64     `json:"seconds"`
	ImageBytes int64      `json:"image_bytes"`
	Failure    string     `json:"failure"`
	Output     string     `json:"output,omitempty"`
	Task       string     `json:"task,omitempty"`
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func jsonBuildOf(w *domain.WarmRow, withOutput bool) *jsonBuild {
	if w == nil {
		return nil
	}
	b := &jsonBuild{
		State: string(w.Phase), Key: w.Key, Branch: w.Branch, Commit: string(w.Commit), HomeCommit: string(w.HomeCommit), QueuedAt: w.QueuedAt,
		StartedAt: timeOrNil(w.StartedAt), EndedAt: timeOrNil(w.EndedAt), BuiltAt: timeOrNil(w.BuiltAt), ImageBytes: w.ImageBytes, Failure: w.Failure, Task: string(w.Task),
	}
	if !w.StartedAt.IsZero() && w.EndedAt.After(w.StartedAt) {
		n := int64(w.EndedAt.Sub(w.StartedAt).Seconds())
		b.Seconds = &n
	}
	if withOutput {
		b.Output = w.Output
	}
	return b
}

type jsonRepoMachine struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	State string     `json:"state"`
	Warm  string     `json:"warm"`
	Ready *jsonBuild `json:"ready"`
	Build *jsonBuild `json:"build"`
	Last  *jsonBuild `json:"last"`
}

type jsonRepository struct {
	Repository string            `json:"repository"`
	Host       string            `json:"host"`
	Path       string            `json:"path"`
	Allowed    bool              `json:"allowed"`
	Setup      string            `json:"setup"`
	HomeCommit string            `json:"home_commit"`
	HomeError  string            `json:"home_error"`
	Skills     int               `json:"skills"`
	Tasks      int               `json:"tasks"`
	LiveTasks  int               `json:"live_tasks"`
	Machines   []jsonRepoMachine `json:"machines"`
}

func (s *server) jsonRepositoryOf(info domain.RepositoryInfo, count domain.RepoTaskCount, withOutput bool) jsonRepository {
	now := s.now()
	row := repoRowOf(info, now)
	out := jsonRepository{
		Repository: repoPath(info.Repo), Host: row.Host, Path: row.Name, Allowed: info.Allowed, Setup: info.Setup,
		HomeCommit: string(info.HomeCommit), HomeError: info.HomeError, Skills: info.Skills, Tasks: count.Total, LiveTasks: count.Live, Machines: []jsonRepoMachine{},
	}
	for i, m := range info.Machines {
		words := row.Machines[i].Headline
		if d := row.Machines[i].Detail; d != "" {
			words += ". " + d
		}
		out.Machines = append(out.Machines, jsonRepoMachine{
			ID: string(m.Machine), Name: m.Name, State: string(m.State), Warm: words,
			Ready: jsonBuildOf(m.Pick().Use, false), Build: jsonBuildOf(m.Active(), false), Last: jsonBuildOf(m.Last(), withOutput),
		})
	}
	return out
}
