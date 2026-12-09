package web

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// What an agent reads about publishing: the publish tool's description and inputs here, the desk's contract and the
// images' notes. A result is a page to the agent. Where else the portal shows it is the portal's business, so these
// texts never say "comment" or "pull request". The publish command's usage is held to the same words in cmd/publish.
var commentWords = regexp.MustCompile("(?i)comment|pull request")

func TestTheTextsAnAgentReadsNameNeitherACommentNorAPullRequest(t *testing.T) {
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

// agentTexts are the publish tool's description with its inputs, and the two files, by name.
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
	for name, path := range map[string]string{"images/desk/AGENTS.md": "../../images/desk/AGENTS.md", "images/README.md": "../../images/README.md"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		texts[name] = string(b)
	}
	return texts
}
