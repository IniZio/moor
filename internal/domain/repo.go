package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// DefaultRepoHost is the host of a repository written as a bare owner/name.
const DefaultRepoHost RepoHost = "github.com"

var ErrBadRepo = errors.New("bad repository")

var repoSegment = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ParseRepoLink reads a repository the way a person pastes it: what ParseRepo reads, or an http or https link to the
// repository or to one of its pull requests, with or without a trailing slash or .git. A link's query and fragment
// are dropped. On github.com a link names exactly owner/name, so a path past it that is not a pull request is refused.
func ParseRepoLink(s string) (Repo, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		return ParseRepo(s)
	}
	scheme, rest, _ := strings.Cut(s, "://")
	if scheme = strings.ToLower(scheme); scheme != "http" && scheme != "https" {
		return Repo{}, fmt.Errorf("%w: %q is not an http or https link to a repository", ErrBadRepo, s)
	}
	rest, _, _ = strings.Cut(rest, "?")
	rest, _, _ = strings.Cut(rest, "#")
	host, p, _ := strings.Cut(rest, "/")
	path := strings.Split(strings.Trim(p, "/"), "/")
	if n := len(path); n >= 3 && path[n-2] == "pull" && isNumber(path[n-1]) {
		path = path[:n-2]
	}
	path[len(path)-1] = strings.TrimSuffix(path[len(path)-1], ".git")
	if len(path) < 2 || (strings.EqualFold(host, string(DefaultRepoHost)) && len(path) != 2) {
		return Repo{}, fmt.Errorf("%w: %q does not name a repository", ErrBadRepo, s)
	}
	return ParseRepo(host + "/" + strings.Join(path, "/"))
}

func isNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 32)
	return err == nil
}

// ParseRepo reads host/path or a bare owner/name. A bare owner/name gets DefaultRepoHost. Three or
// more segments need a host first, which has a dot or is localhost. Host and path are lower-cased,
// because forges treat them without case, and so equal repositories are equal values.
func ParseRepo(s string) (Repo, error) {
	parts := strings.Split(s, "/")
	for _, p := range parts {
		if p == "." || p == ".." || !repoSegment.MatchString(p) {
			return Repo{}, fmt.Errorf("%w: %q is not host/owner/name or owner/name", ErrBadRepo, s)
		}
	}
	host, path := DefaultRepoHost, parts
	if len(parts) != 2 {
		host, path = RepoHost(parts[0]), parts[1:]
		if len(path) < 2 || (!strings.Contains(parts[0], ".") && parts[0] != "localhost") {
			return Repo{}, fmt.Errorf("%w: %q needs a host with a dot first, or just owner/name", ErrBadRepo, s)
		}
	}
	return Repo{Host: RepoHost(strings.ToLower(string(host))), Path: RepoPath(strings.ToLower(strings.Join(path, "/")))}, nil
}
