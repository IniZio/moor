package skillpack

import (
	"errors"
	"fmt"
	"io/fs"
)

// ReadFS reads skills/ and repos/ of a home that is a folder, which is read again on every call.
func ReadFS(home fs.FS) Pack {
	b := NewBuilder()
	for _, root := range []string{Dir, ReposDir} {
		if err := walk(b, home, root); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Pack{Problem: "The skills are not placed: " + root + "/ could not be read: " + err.Error() + "."}
		}
	}
	return b.Pack()
}

func walk(b *Builder, home fs.FS, root string) error {
	err := fs.WalkDir(home, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", p, err)
		}
		b.Add(File{
			Path: p, Size: info.Size(), Exec: info.Mode()&0o111 != 0, Symlink: info.Mode()&fs.ModeSymlink != 0,
			Read: func() ([]byte, error) { return fs.ReadFile(home, p) },
		})
		return nil
	})
	if err != nil {
		return fmt.Errorf("walk %s: %w", root, err)
	}
	return nil
}
