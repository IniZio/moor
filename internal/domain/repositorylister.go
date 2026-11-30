package domain

import "context"

// RepositoryLister tells the repositories the product may work on: the ones the forge's app is installed on. A
// forge that cannot answer returns the cause, such as a rate limit, bad credentials or no route to the forge, wrapped
// so a caller can show it.
type RepositoryLister interface {
	Repositories(ctx context.Context) ([]Repo, error)
}
