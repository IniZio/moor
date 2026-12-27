package domain

// SettingsRepo is the repository whose settings govern a task: their secrets, hosts, etc_hosts, setup line, warm state,
// read list, tools and the proposals that change them. Its zero value is none. Only Task.SettingsRepo and RepoSettings
// make one, and every reader of repository settings takes one, so a task's own repository cannot reach them raw.
type SettingsRepo struct{ repo Repo }

// SettingsRepo is the one answer to whose repository settings govern t: none for a task that owns no repository of its
// own, as the start of its thread stored, and t.Repo for any other, a Try or a person's task on the home too. Every
// reader of a task's repository settings asks here.
func (t Task) SettingsRepo() SettingsRepo {
	if t.OwnsNoRepo {
		return SettingsRepo{}
	}
	return SettingsRepo{repo: t.Repo}
}

// RepoSettings is the settings of repo, for a reader that names a repository and holds no task, such as a warm build or
// the Repositories screen. A reader that holds a task asks Task.SettingsRepo instead. The settings wall test lists the
// packages that may call it.
func RepoSettings(repo Repo) SettingsRepo { return SettingsRepo{repo: repo} }

// Repo is the repository whose settings govern, and false when there is none.
func (s SettingsRepo) Repo() (Repo, bool) { return s.repo, s.repo.Complete() }
