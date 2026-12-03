// Command schemagen writes the JSON Schemas of the settings document, the task spec file and the repository spec for the portal's editor.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/invopop/jsonschema"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: schemagen <output dir>")
		os.Exit(2)
	}
	for name, s := range map[string]*jsonschema.Schema{"settings": yamlfile.SettingsSchema(), "task-spec": yamlfile.TaskSpecSchema(), "repo-spec": yamlfile.RepoSpecSchema()} {
		out, err := json.MarshalIndent(s, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(os.Args[1], name+".schema.json"), append(out, '\n'), 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "schemagen:", err)
			os.Exit(1)
		}
	}
}
