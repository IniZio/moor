package web

import (
	"slices"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

// grantSays is an Allow choice's description: what it grants over rows, the requests it decides, all to host, then for
// whom. This task allows each request on t's rows alone; this repository writes each request to the settings of the
// repository t started on, which only tasks started there read; this saved task writes the lines TaskSpecLine makes to
// the spec t runs from, read at once by t through its settled rows, and by a re-run when that spec is t's own.
func grantSays(action, host string, rows []domain.BlockedRequest, t domain.Task) string {
	switch action {
	case "allow_task":
		return onlyThese(host, rows) + ", for this task."
	case "allow_repo":
		return onlyThese(host, rows) + ", for every task started on " + t.Repo.Name() + "."
	}
	whom := "this task and its re-runs"
	if t.Spec != nil {
		whom = "every task from " + string(t.Spec.Name)
	}
	return specGrant(host, rows) + ", for " + whom + ". This task gets it now."
}

// onlyThese is the requests themselves, or the whole host when one is a refused tunnel, whose entry opens it whole.
func onlyThese(host string, rows []domain.BlockedRequest) string {
	if slices.ContainsFunc(rows, func(b domain.BlockedRequest) bool { return b.Entry == domain.AnyText }) {
		return "Every request to " + host
	}
	return theseRequests("Only", distinct(rows))
}

// distinct counts the different requests among rows: the same request refused in several tasks is one.
func distinct(rows []domain.BlockedRequest) int {
	var seen []string
	for _, b := range rows {
		if !slices.Contains(seen, b.Entry) {
			seen = append(seen, b.Entry)
		}
	}
	return len(seen)
}

// specGrant is what the saved task's lines grant: off the forge's hosts every read on the host, with each refused write
// beside it; on a forge host the refused requests alone.
func specGrant(host string, rows []domain.BlockedRequest) string {
	reads := domain.DefaultHostAllow()[0].String()
	for _, b := range rows {
		line, _ := b.TaskSpecLine()
		if len(line.Allow) == 0 || line.Allow[0].String() != reads {
			return theseRequests("Only", distinct(rows))
		}
	}
	writes := distinct(slices.DeleteFunc(slices.Clone(rows), func(b domain.BlockedRequest) bool {
		line, _ := b.TaskSpecLine()
		return len(line.Allow) < 2
	}))
	if writes == 0 {
		return "Every read on " + host
	}
	return "Every read on " + host + ", plus " + theseRequests("", writes)
}

func theseRequests(lead string, n int) string {
	what := "this request"
	if n > 1 {
		what = "these " + strconv.Itoa(n) + " requests"
	}
	if lead == "" {
		return what
	}
	return lead + " " + what
}
