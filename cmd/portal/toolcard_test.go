package main

import (
	"net/http"
	"testing"
)

// toolSentence is the start of the card's sentence on a proposal that changes the tools of a repository's settings.
const toolSentence = "Every task start on this repository runs this program with the agent."

// toolCardOf proposes text as the repository settings of a running task over base and gives the task page.
func toolCardOf(t *testing.T, base, text string) reply {
	t.Helper()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, base)
	a.proposedSpec("41", "Change the settings", text)
	return a.do(get("Mia", "/tasks/41"))
}

// However the YAML spells the tools key, a proposal that adds a tool server shows the sentence on its card.
func TestEveryYAMLSpellingOfAnAddedToolShowsTheCardSentence(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"double quoted": specV1 + "\"tools\":\n  - name: wiki\n    run: openwiki mcp\n",
		"single quoted": specV1 + "'tools':\n  - name: wiki\n    run: openwiki mcp\n",
		"space before":  specV1 + "tools :\n  - name: wiki\n    run: openwiki mcp\n",
		"one line":      "{hosts: [download.redis.io], tools: [{name: wiki, run: openwiki mcp}]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			toolCardOf(t, specV1, text).has(t, http.StatusOK, toolSentence)
		})
	}
}

// A proposal that keeps the same tool, even written another way, shows no sentence about it.
func TestAProposalThatKeepsTheToolsShowsNoCardSentence(t *testing.T) {
	t.Parallel()
	base := specV1 + "tools:\n  - name: wiki\n    run: openwiki mcp\n"
	text := specFonts + "tools: [{name: wiki, run: openwiki mcp}]\n"
	page := toolCardOf(t, base, text)
	page.has(t, http.StatusOK, "fonts.example.com")
	page.lacks(t, toolSentence)
}
