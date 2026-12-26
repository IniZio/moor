package domain

// SurfaceGitHub is GitHub as a place people write to moor from.
const SurfaceGitHub = "github"

// Account is a person's account on a surface they write from. ID is the number the surface gives the account for good;
// Login is for display and may change.
type Account struct{ Surface, ID, Login string }

// GitHubAccount is the GitHub account a forge sign-in names.
func GitHubAccount(a ForgeAccount) Account {
	return Account{Surface: SurfaceGitHub, ID: a.ID, Login: a.Login}
}
