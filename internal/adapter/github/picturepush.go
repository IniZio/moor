package github

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// pushTimeout bounds one push, which carries up to domain.MaxShownPicturesBytes.
const pushTimeout = time.Minute

// pushPictures makes ref of the repository at url hold files alone and gives the commit. It is one push, since GitHub's API takes a call of about
// a second for each picture and refuses many at once.
func pushPictures(ctx context.Context, c *github.Client, url, ref string, files []domain.PictureFile, message string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	token, err := installationToken(ctx, c)
	if err != nil {
		return "", err
	}
	st := memory.NewStorage()
	commit, err := pictureCommit(st, files, message)
	if err != nil {
		return "", fmt.Errorf("make the pictures' commit: %w", err)
	}
	if err := st.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(ref), commit)); err != nil {
		return "", fmt.Errorf("name the pictures' commit: %w", err)
	}
	// Pictures are compressed already, so looking for deltas between them only costs time.
	cfg := config.NewConfig()
	cfg.Pack.Window = 0
	if err := st.SetConfig(cfg); err != nil {
		return "", fmt.Errorf("set up the push: %w", err)
	}
	err = git.NewRemote(st, &config.RemoteConfig{Name: "origin", URLs: []string{url}}).PushContext(ctx, &git.PushOptions{
		RefSpecs: []config.RefSpec{config.RefSpec("+" + ref + ":" + ref)},
		Auth:     &githttp.BasicAuth{Username: "x-access-token", Password: token},
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return "", fmt.Errorf("push %s: %w", ref, err)
	}
	return commit.String(), nil
}

func installationToken(ctx context.Context, c *github.Client) (string, error) {
	tr, ok := c.Client().Transport.(*ghinstallation.Transport)
	if !ok {
		return "", errors.New("the client holds no installation's token")
	}
	token, err := tr.Token(ctx)
	if err != nil {
		return "", fmt.Errorf("mint a token to push with: %w", err)
	}
	return token, nil
}

// gitURL is where git reaches the repository: beside the API on GitHub Enterprise, at github.com for api.github.com.
func gitURL(api, owner, name string) string {
	web := strings.TrimSuffix(strings.TrimSuffix(api, "/"), "/api/v3")
	if api == domain.GitHubAPI {
		web = "https://" + string(domain.DefaultRepoHost)
	}
	return web + "/" + owner + "/" + name + ".git"
}

func pictureCommit(st storer.EncodedObjectStorer, files []domain.PictureFile, message string) (plumbing.Hash, error) {
	root := pictureTree{}
	for _, f := range files {
		blob := &plumbing.MemoryObject{}
		blob.SetType(plumbing.BlobObject)
		if _, err := blob.Write(f.Body); err != nil {
			return plumbing.ZeroHash, fmt.Errorf("write %s: %w", f.Path, err)
		}
		hash, err := st.SetEncodedObject(blob)
		if err != nil {
			return plumbing.ZeroHash, fmt.Errorf("keep %s: %w", f.Path, err)
		}
		root.put(f.Path, hash)
	}
	tree, err := root.store(st, "")
	if err != nil {
		return plumbing.ZeroHash, err
	}
	by := object.Signature{Name: "moor", Email: "moor@localhost", When: time.Now()}
	return storeObject(st, &object.Commit{Author: by, Committer: by, Message: message, TreeHash: tree})
}

// pictureTree is the entries of each folder, by the folder's path and then their name. The root is "".
type pictureTree map[string]map[string]object.TreeEntry

func (p pictureTree) put(file string, blob plumbing.Hash) {
	p.add(file, object.TreeEntry{Name: path.Base(file), Mode: filemode.Regular, Hash: blob})
}

func (p pictureTree) add(at string, e object.TreeEntry) {
	dir := strings.TrimSuffix(strings.TrimSuffix(at, e.Name), "/")
	if p[dir] == nil {
		p[dir] = map[string]object.TreeEntry{}
		if dir != "" {
			p.add(dir, object.TreeEntry{Name: path.Base(dir), Mode: filemode.Dir})
		}
	}
	p[dir][e.Name] = e
}

// store writes the tree of dir and of every folder below it.
func (p pictureTree) store(st storer.EncodedObjectStorer, dir string) (plumbing.Hash, error) {
	entries := slices.Collect(maps.Values(p[dir]))
	for i, e := range entries {
		if e.Mode != filemode.Dir {
			continue
		}
		hash, err := p.store(st, path.Join(dir, e.Name))
		if err != nil {
			return plumbing.ZeroHash, err
		}
		entries[i].Hash = hash
	}
	slices.SortFunc(entries, func(a, b object.TreeEntry) int { return strings.Compare(sortName(a), sortName(b)) })
	return storeObject(st, &object.Tree{Entries: entries})
}

// sortName is what git orders a tree's entries by: a folder sorts as if its name ended in a slash.
func sortName(e object.TreeEntry) string {
	if e.Mode == filemode.Dir {
		return e.Name + "/"
	}
	return e.Name
}

func storeObject(st storer.EncodedObjectStorer, o object.Object) (plumbing.Hash, error) {
	enc := st.NewEncodedObject()
	if err := o.Encode(enc); err != nil {
		return plumbing.ZeroHash, fmt.Errorf("encode a %s: %w", o.Type(), err)
	}
	hash, err := st.SetEncodedObject(enc)
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("keep a %s: %w", o.Type(), err)
	}
	return hash, nil
}
