package githome

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing/fstest"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/IniZio/moor/internal/adapter/skillpack"
)

// Remote says what to fetch. Branch is empty for the repository's default branch. Token is the forge's
// installation token, sent as the password of a Basic credential.
type Remote struct {
	URL    string
	Branch string
	Token  string
}

// Snapshot is the home at one commit. Files holds the files under tasks/, with their paths from the root, and
// Skills the folders under skills/.
type Snapshot struct {
	Commit string
	Branch string
	Files  fs.FS
	Skills skillpack.Pack
}

// tokenUser is the user name GitHub expects with an installation token.
const tokenUser = "x-access-token"

// specDir is the folder of task specs. With skills/, it is all the portal reads from the home.
const specDir = "tasks/"

// Fetch makes a shallow clone of one branch into memory and reads tasks/ and skills/ from its tip. An error never
// names the token.
func Fetch(ctx context.Context, r Remote) (Snapshot, error) {
	opts := &git.CloneOptions{
		URL: r.URL, Depth: 1, SingleBranch: true, Tags: git.NoTags,
		Auth: &http.BasicAuth{Username: tokenUser, Password: r.Token},
	}
	if r.Branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(r.Branch)
	}
	repo, err := git.CloneContext(ctx, memory.NewStorage(), nil, opts)
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch %s: %w", r.URL, redact(err, r.Token))
	}
	snap, err := read(repo)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read %s: %w", r.URL, err)
	}
	return snap, nil
}

func redact(err error, token string) error {
	if token == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "***"))
}

func read(repo *git.Repository) (Snapshot, error) {
	head, err := repo.Head()
	if err != nil {
		return Snapshot{}, fmt.Errorf("head: %w", err)
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return Snapshot{}, fmt.Errorf("commit %s: %w", head.Hash(), err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return Snapshot{}, fmt.Errorf("tree of %s: %w", head.Hash(), err)
	}
	files := fstest.MapFS{}
	skills := skillpack.NewBuilder()
	err = tree.Files().ForEach(func(f *object.File) error {
		if strings.HasPrefix(f.Name, skillpack.Dir+"/") {
			skills.Add(skillFile(f))
			return nil
		}
		if !strings.HasPrefix(f.Name, specDir) {
			return nil
		}
		text, err := f.Contents()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		files[f.Name] = &fstest.MapFile{Data: []byte(text)}
		return nil
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("files of %s: %w", head.Hash(), err)
	}
	return Snapshot{Commit: head.Hash().String(), Branch: head.Name().Short(), Files: files, Skills: skills.Pack()}, nil
}

// skillFile offers a file of skills/ to the pack without reading it, so the pack can refuse one over its limits.
func skillFile(f *object.File) skillpack.File {
	return skillpack.File{
		Path: f.Name, Size: f.Size, Exec: f.Mode == filemode.Executable, Symlink: f.Mode == filemode.Symlink,
		Read: func() ([]byte, error) {
			text, err := f.Contents()
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", f.Name, err)
			}
			return []byte(text), nil
		},
	}
}
