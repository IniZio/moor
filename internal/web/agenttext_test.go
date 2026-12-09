package web

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// What an agent reads about publishing: the publish tool's description and inputs here, the Publishing section of the
// desk's contract and the publish tool paragraph of the images' notes. A result is a page to the agent. Where else the
// portal shows it is the portal's business, so these texts never say "comment" or "pull request". The rest of those
// files is about other things and may. The publish command's usage is held to the same words in cmd/publish.
var commentWords = regexp.MustCompile("(?i)comment|pull request")

func TestTheTextsAnAgentReadsAboutPublishingNameNeitherACommentNorAPullRequest(t *testing.T) {
	texts := agentTexts(t)
	if len(texts) != 3 {
		t.Fatalf("read %d texts, want 3", len(texts))
	}
	for name, text := range texts {
		for _, loc := range commentWords.FindAllStringIndex(text, -1) {
			t.Errorf("%s says %q: %q", name, text[loc[0]:loc[1]], text[max(0, loc[0]-60):min(len(text), loc[1]+40)])
		}
	}
}

// agentTexts are the publish tool's description with its inputs, and the two passages of the files, by name.
func agentTexts(t *testing.T) map[string]string {
	t.Helper()
	cs, err := desk(t, publishPortal(t, gatherOld{}, true), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, tool := range list.Tools {
		if schema, err := json.Marshal(tool.InputSchema); tool.Name == "publish" && err == nil {
			texts["the publish tool"] = tool.Description + "\n" + string(schema)
		}
	}
	for _, p := range []struct{ name, path, from, to string }{
		{"the Publishing section of images/desk/AGENTS.md", "../../images/desk/AGENTS.md", "## Publishing\n", "\n## "},
		{"the publish tool paragraph of images/README.md", "../../images/README.md", "- **The publish tool.**", "\n- **"},
	} {
		b, err := os.ReadFile(p.path)
		if err != nil {
			t.Fatal(err)
		}
		texts[p.name] = passage(t, p.name, string(b), p.from, p.to)
	}
	return texts
}

// passage is the text from the first from to the next to after it, so a test that finds none fails.
func passage(t *testing.T, name, text, from, to string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, from)
	if !ok {
		t.Fatalf("%s: found no %q", name, from)
	}
	section, _, _ := strings.Cut(rest, to)
	if strings.TrimSpace(section) == "" {
		t.Fatalf("%s is empty", name)
	}
	return from + section
}
