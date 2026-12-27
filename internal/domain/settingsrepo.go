package domain

// SettingsRepo is the repository whose settings govern a task: their secrets, hosts, etc_hosts, setup line, warm state,
// read list, tools and the proposals that change them. Its zero value is none. Only Task.SettingsRepo and RepoSettings
// make one, so a reader of repository settings that takes a SettingsRepo cannot be handed a task's own repository raw.
type SettingsRepo struct{ repo Repo }

// SettingsRepo is the one answer to whose repository settings govern t on a portal whose organisation home is home:
// none for a task a chat thread started on no repository of its own, and t.Repo for any other, a Try on the home too.
// Every reader of a task's repository settings asks here.
func (t Task) SettingsRepo(home Repo) SettingsRepo {
	if t.OwnsNoRepo(home) {
		return SettingsRepo{}
	}
	return SettingsRepo{repo: t.Repo}
}

// RepoSettings is the settings of repo, for a reader that names a repository and no task, such as a warm build or the
// Repositories screen. A reader that holds a task asks Task.SettingsRepo instead.
func RepoSettings(repo Repo) SettingsRepo { return SettingsRepo{repo: repo} }

// Repo is the repository whose settings govern, and false when there is none.
func (s SettingsRepo) Repo() (Repo, bool) { return s.repo, s.repo.Complete() }
