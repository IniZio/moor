package yamlfile

import (
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// uniqueName turns a file whose spec name an earlier file has into a problem entry. firstWith remembers,
// by lower-cased name, the file that has each name first.
func uniqueName(f domain.SpecFile, firstWith map[string]string) domain.SpecFile {
	if !f.Valid() {
		return f
	}
	key := strings.ToLower(string(f.Spec.Name))
	first, dup := firstWith[key]
	if !dup {
		firstWith[key] = f.File
		return f
	}
	return domain.SpecFile{File: f.File, Problem: fmt.Sprintf("the name %q is already used by %s", f.Spec.Name, first)}
}

// StoredSpecs reads the saved specs of the portal's store, each with its version. A file that does not parse is
// listed with its problem, and so is a file whose spec name another file already has, compared without case.
func StoredSpecs(stored []domain.StoredSpec) []domain.SpecFile {
	out := make([]domain.SpecFile, len(stored))
	firstWith := map[string]string{}
	for i, s := range stored {
		out[i] = uniqueName(ParseSpecFile(s.File, []byte(s.Text)), firstWith)
		out[i].Version, out[i].Paused = s.N, s.Paused
	}
	return out
}

// ParseSpecFile reads data as the task spec in file, or gives the file with its problem.
func ParseSpecFile(file string, data []byte) domain.SpecFile {
	spec, err := ParseTaskSpec(data)
	if err != nil {
		return domain.SpecFile{File: file, Problem: strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")}
	}
	return domain.SpecFile{File: file, Spec: spec}
}
