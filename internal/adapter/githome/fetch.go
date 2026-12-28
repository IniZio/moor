package githome

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing/fstest"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/IniZio/moor/internal/adapter/skillpack"
)

// Remote says what to fetch. Branch is empty for the repository's default branch. Commit, when set, fetches that
// one commit instead of a branch. Token is the forge's installation token, sent as the password of a Basic credential.
type Remote struct {
	URL    string
	Branch string
	Commit string
	Token  string
}

// Snapshot is the home at one commit. Files holds the files under tasks/ and the Markdown of repos/, with their paths from the root, Skills
// the folders under skills/ and what repos/ holds for each repository, and Lock the lock file, nil when there is none.
type Snapshot struct {
	Commit string
	// Message is the commit's message, which names the pull request a merge took in.
	Message string
	Branch  string
	Files   fs.FS
	Skills  skillpack.Pack
	Lock    []byte
	// Tree is every file of the commit by path, each with its blob hash.
	Tree map[string]string
}

// tokenUser is the user name GitHub expects with an installation token.
const tokenUser = "x-access-token"

// specDir is the folder of task specs. With skills/ and repos/, it is all the portal reads from the home.
const specDir = "tasks/"

// Fetch makes a shallow clone of one branch into memory and reads tasks/, skills/ and repos/ from its tip. An error never
// names the token.
func Fetch(ctx context.Context, r Remote) (Snapshot, error) {
	if r.Commit != "" {
		return fetchCommit(ctx, r)
	}
	opts := &git.CloneOptions{
		URL: r.URL, Depth: 1, SingleBranch: true, Tags: git.NoTags,
		Auth: &http.BasicAuth{Username: tokenUser, Password: r.Token},
	}
	if r.Branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(r.Branch)
	}
	repo, err := git.CloneContext(ctx, memory.NewStorage(), nil, opts)
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch %s: %w", r.URL, Redact(err, r.Token))
	}
	snap, err := read(repo)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read %s: %w", r.URL, err)
	}
	return snap, nil
}

// Tip is the commit at the head of the branch, read from the server's list of refs, which transfers no files. An error
// never names the token.
func Tip(ctx context.Context, r Remote) (string, error) {
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: git.DefaultRemoteName, URLs: []string{r.URL}})
	refs, err := remote.ListContext(ctx, &git.ListOptions{Auth: &http.BasicAuth{Username: tokenUser, Password: r.Token}})
	if err != nil {
		return "", fmt.Errorf("list the refs of %s: %w", r.URL, Redact(err, r.Token))
	}
	byName := make(memory.ReferenceStorage, len(refs))
	for _, ref := range refs {
		byName[ref.Name()] = ref
	}
	name := plumbing.HEAD
	if r.Branch != "" {
		name = plumbing.NewBranchReferenceName(r.Branch)
	}
	tip, err := storer.ResolveReference(byName, name)
	if err != nil {
		return "", fmt.Errorf("%s of %s: %w", name, r.URL, err)
	}
	return tip.Hash().String(), nil
}

const pinnedRef = "refs/heads/pinned"

// fetchCommit fetches the one commit r names by its hash, whichever branch holds it, or none does any longer.
func fetchCommit(ctx context.Context, r Remote) (Snapshot, error) {
	repo, err := fetchOne(ctx, r, r.Commit, pinnedRef)
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch commit %s of %s: %w", r.Commit, r.URL, err)
	}
	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, pinnedRef)); err != nil {
		return Snapshot{}, fmt.Errorf("head: %w", err)
	}
	snap, err := read(repo)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read %s: %w", r.URL, err)
	}
	snap.Branch = ""
	return snap, nil
}

// Redact masks token in the text of err, keeping what it wraps.
func Redact(err error, token string) error {
	if token == "" {
		return err
	}
	return redacted{err: err, token: token}
}

// redacted is a fault whose text masks the token. It still unwraps to the fault, so a caller reads the status the host
// answered from it.
type redacted struct {
	err   error
	token string
}

func (r redacted) Error() string { return strings.ReplaceAll(r.err.Error(), r.token, "***") }
func (r redacted) Unwrap() error { return r.err }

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
	files, blobs := fstest.MapFS{}, map[string]string{}
	skills := skillpack.NewBuilder()
	var lock []byte
	err = tree.Files().ForEach(func(f *object.File) error {
		blobs[f.Name] = f.Hash.String()
		var err error
		switch {
		case f.Name == skillpack.LockFile:
			lock, err = contents(f)
		case strings.HasPrefix(f.Name, skillpack.Dir+"/"), strings.HasPrefix(f.Name, skillpack.ReposDir+"/"):
			skills.Add(skillFile(f))
			if strings.HasPrefix(f.Name, skillpack.ReposDir+"/") && strings.HasSuffix(f.Name, ".md") && f.Mode == filemode.Regular {
				files[f.Name] = &fstest.MapFile{}
				files[f.Name].Data, err = contents(f)
			}
		case strings.HasPrefix(f.Name, specDir):
			files[f.Name] = &fstest.MapFile{}
			files[f.Name].Data, err = contents(f)
		}
		return err
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("files of %s: %w", head.Hash(), err)
	}
	return Snapshot{Commit: head.Hash().String(), Message: commit.Message, Branch: head.Name().Short(), Files: files, Skills: skills.Pack(), Lock: lock, Tree: blobs}, nil
}

// FetchSkill fetches the one commit of a pin and packs its folder as the skill the pin names. An error is a fetch
// that may work later. A folder that is no skill, or is over the limits, is the pack's problem, which a later fetch
// of the same commit would only repeat.
func FetchSkill(ctx context.Context, r Remote, pin skillpack.Pin) (skillpack.Pack, error) {
	repo, err := fetchOne(ctx, r, pin.Commit, "refs/pin")
	if err != nil {
		return skillpack.Pack{}, fmt.Errorf("fetch %s at %s: %w", pin.Repo, pin.Commit, err)
	}
	commit, err := repo.CommitObject(plumbing.NewHash(pin.Commit))
	if err != nil {
		return skillpack.Pack{}, fmt.Errorf("commit %s of %s: %w", pin.Commit, pin.Repo, err)
	}
	tree, err := commit.Tree()
	if err == nil && pin.Path != "." {
		tree, err = tree.Tree(pin.Path)
	}
	if err != nil {
		return pin.Refused(pin.Path + " is not a folder at that commit"), nil
	}
	if _, err := tree.File("SKILL.md"); err != nil {
		return pin.Refused(pin.Path + " has no SKILL.md"), nil
	}
	b := skillpack.NewBuilder()
	err = tree.Files().ForEach(func(f *object.File) error {
		file := skillFile(f)
		file.Path = path.Join(pin.Path, f.Name)
		b.AddAs(pin.Name, f.Name, file)
		return nil
	})
	if err != nil {
		return skillpack.Pack{}, fmt.Errorf("files of %s at %s: %w", pin.Repo, pin.Commit, err)
	}
	p := b.Pack()
	if p.Problem != "" {
		return pin.Refused(strings.TrimSuffix(strings.TrimPrefix(p.Problem, "The skills are not placed: "), ".")), nil
	}
	return p, nil
}

// fetchOne fetches one commit by its hash into memory and stores it under ref. An error never names the token.
func fetchOne(ctx context.Context, r Remote, commit, ref string) (*git.Repository, error) {
	repo, err := git.Init(memory.NewStorage(), nil)
	if err != nil {
		return nil, fmt.Errorf("start a copy: %w", err)
	}
	remote, err := repo.CreateRemote(&config.RemoteConfig{Name: git.DefaultRemoteName, URLs: []string{r.URL}})
	if err != nil {
		return nil, fmt.Errorf("remote: %w", err)
	}
	err = remote.FetchContext(ctx, &git.FetchOptions{
		RefSpecs: []config.RefSpec{config.RefSpec(commit + ":" + ref)}, Depth: 1, Tags: git.NoTags,
		Auth: &http.BasicAuth{Username: tokenUser, Password: r.Token},
	})
	if err != nil {
		return nil, Redact(err, r.Token)
	}
	return repo, nil
}

func contents(f *object.File) ([]byte, error) {
	text, err := f.Contents()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Name, err)
	}
	return []byte(text), nil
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
