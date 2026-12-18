package web

import (
	"net/url"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// ownResultPage says addr is a result page of task id that the portal serves itself: its path, or that path under the
// portal's public URL public, which is how a publish records it. Any other address is outside moor and is not framed.
func ownResultPage(addr, public string, id domain.TaskID) bool {
	page := "/results/" + url.PathEscape(string(id)) + "/"
	return strings.HasPrefix(addr, page) || (public != "" && strings.HasPrefix(addr, public+page))
}

// outsideResult says the result page is published outside moor.
func (v runView) outsideResult() bool { return v.Result != nil && v.Result.URL != "" && !v.Result.Own }
