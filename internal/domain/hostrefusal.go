package domain

import (
	"slices"
	"strconv"
	"strings"
)

// Resource is what a refusal keeps a task from: a repository on its forge or a network host.
type Resource string

const (
	ResourceForge Resource = "forge"
	ResourceHost  Resource = "host"
)

// CloneMethod is the method of a refused forge_clone, a call of the portal's tool rather than a request.
const CloneMethod Method = "forge_clone"

// reasonResources are the resource each reason refuses: a host's own reasons a hosts line lifts, and the forge's a forge
// grant lifts, or no line for a built-in refusal.
var reasonResources = map[DenyReason]Resource{
	DenyHost: ResourceHost, DenyRequest: ResourceHost, DenyAsk: ResourceHost,
	DenyForge: ResourceForge, DenyGraphQL: ResourceForge, DenyMerge: ResourceForge, DenyPush: ResourceForge,
	DenyProtected: ResourceForge, DenyShadow: ResourceForge, DenyShadowSlow: ResourceForge, DenyPullOwn: ResourceForge,
}

// Classified is the hit with the resource it was refused and the grant it lacks: its host for a host, read for a
// repository the task's forge actions do not grant, and none for a built-in refusal.
func (h BlockedHit) Classified() BlockedHit {
	h.Resource, h.Grant = reasonResources[h.Reason], ""
	switch {
	case h.Resource == ResourceHost:
		h.Grant = h.Host
	case h.Reason == DenyForge:
		h.Grant = string(ForgeRead)
	}
	return h
}

// CloneRefused is the report of task's forge_clone of repo, which its forge actions do not grant a read of.
func CloneRefused(task TaskID, repo Repo) BlockedHit {
	return BlockedHit{Task: task, Proxy: DeskProxy, Host: string(repo.Host), Port: DefaultPort, Method: CloneMethod, Path: "/" + string(repo.Path), Reason: DenyForge}.Classified()
}

// HostRefusal is the four lines a request meets when no task, repository or org rule allows method on path at host: url
// is its address without the query, and spec is Task.SpecRef of the task, as ForgeRefusal takes it.
func HostRefusal(spec SpecName, method Method, url string, host HostPort, path string) string {
	_, last := proposal(spec)
	return hostRefusalHead(method, url, host, path) + last + " List every refusal in this task: the refused tool\n"
}

// BoxHostRefusal is HostRefusal for a held Box, whose refusal a person reads in a shell: it ends on the commands that
// allow the request rather than the agent's propose tool. portal is the portal's address, empty when it has none.
func BoxHostRefusal(box BoxName, portal string, method Method, url string, host HostPort, path string) string {
	last := "This Box's lines do not allow it. To allow it: moor box blocked " + string(box) + ", then moor box allow " + string(box) + " <id>"
	if portal != "" {
		last += ", or open " + strings.TrimRight(portal, "/") + "/boxes/" + string(box) + " (Refused requests)"
	}
	return hostRefusalHead(method, url, host, path) + last + ".\n"
}

// hostRefusalHead is the three lines of a host refusal that name the request, the host and the narrowest line.
func hostRefusalHead(method Method, url string, host HostPort, path string) string {
	return "moor refused " + string(method) + " " + url + "\n" +
		"host " + host.String() + ": no task, repository or org rule allows " + string(method) + " " + path + " on it\n" +
		"Narrowest line: " + hostsLine(method, host, path) + "\n"
}

// hostsLine is the narrowest task spec hosts line that allows method on path at host: the host alone, which allows GET
// and HEAD on any path, off the forge, and else the method and path.
func hostsLine(method Method, host HostPort, path string) string {
	if (method == "GET" || method == "HEAD") && !slices.Contains(forgeHosts, host.Host) {
		return "permissions.hosts: [" + host.String() + "]"
	}
	entry := string(method) + " " + path
	if _, err := ParseEntry(entry); err != nil || strings.ContainsAny(path, "*{}") {
		return "none, a hosts line cannot name the path " + path
	}
	return "permissions.hosts: {" + host.String() + ": [" + strconv.Quote(entry) + "]}"
}
