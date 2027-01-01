package web

import (
	"strings"
	"testing"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// htmx runs a <script> in the body it swaps in again on every swap and every back or forward, so a page's scripts load
// once from the layout head and bind as behaviours.
func TestNoPageCarriesAScriptOutsideTheLayoutHead(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]templ.Component{
		"home":             homeScreen(homeView{}),
		"connections":      connectionsPage(page{}, connectionsView{}),
		"repository spec":  repoSpecPage(page{}, repoHead{}, docView{}, ""),
		"saved task spec":  taskSpecPage(page{}, docView{}, specTryView{}, nil, repoMenu{}, []domain.SettingsEntry{}, personNames{}),
		"repositories":     repositoriesScreen(repositoriesView{}),
		"repository":       repositoryScreen(repositoryView{}),
		"repository keys":  repoKeysPage(page{}, repoHead{}, connectionsView{}),
		"editor":           editorPage(page{}, editorView{}),
		"run":              runPage(page{}, runView{}, ""),
		"saved tasks":      savedTasksPage(savedTasksView{}),
		"boxes":            boxesScreen(page{}, nil, "", "", false, repoMenu{}),
		"machines":         machinesScreen(machinesView{}),
		"saved task":       savedTaskPage(savedPageView{}),
		"inbox":            inboxScreen(inboxView{}),
		"watching":         repoWatchScreen(repoWatchView{Push: true}),
		"shadow pull":      shadowPullPage(page{}, shadowPullView{}),
		"your keys":        yourKeysPage(page{}, yourKeysView{}),
		"settings form":    settingsForm(page{}, settingsFormView{}),
		"settings YAML":    settingsYAMLPage(page{}, settingsYAMLView{}),
		"settings history": settingsHistoryPage(page{}, settingsHistoryView{}),
		"settings":         settingsIndex(page{}),
		"not found":        notFoundPage(page{}),
		"tasks":            tasksPage(tasksView{}),
		"saved task form":  taskSpecForm(page{}, specFormView{}),
		"compare":          comparePage(page{}, compareView{}),
		"box shell":        boxPageScreen(page{}, boxPageView{Part: partShell}),
		"box screen":       boxPageScreen(page{}, boxPageView{Part: partScreen}),
	} {
		head, body, ok := strings.Cut(htmlOf(t, c), "</head>")
		if !ok || !strings.Contains(head, `<script src="/static/htmx.min.js"`) {
			t.Errorf("the %s page is not drawn in the layout", name)
			continue
		}
		if n := strings.Count(body, "<script"); n != 0 {
			t.Errorf("the %s page carries %d <script> in its body: load it from the layout head in views.templ and bind it with moor.behaviour", name, n)
		}
	}
}
