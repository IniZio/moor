package web

import (
	"slices"
	"strconv"
	"strings"
)

// line is the fold's one line: how many requests were blocked, then the hosts, such as "2 requests were blocked ·
// x.ai", with the third host on counted.
func (v blockedView) line() string {
	names := make([]string, 0, len(v.Hosts)+len(v.More))
	for _, h := range slices.Concat(v.Hosts, v.More) {
		names = append(names, h.Name)
	}
	if len(names) > 2 {
		names = append(names[:2], strconv.Itoa(len(names)-2)+" more")
	}
	if len(names) == 0 {
		return v.Title
	}
	return v.Title + " · " + strings.Join(names, ", ")
}
