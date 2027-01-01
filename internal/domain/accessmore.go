package domain

import (
	"reflect"
	"slices"
)

// GrantsMore is true when now adds an action, push path or push rule over was, as AccessChange says, "." alike in both.
func GrantsMore(was, now []ForgeGrant) bool {
	held, err := ResolveGrants(was, Repo{})
	if err != nil {
		return true
	}
	_, changes, err := Task{Repos: held}.AccessChange(now)
	return err != nil || slices.ContainsFunc(changes, func(c GrantChange) bool { return len(c.Added)+len(c.AddedPaths)+len(c.AddedPushes) > 0 })
}

// HostsMore is the lines of now that let through a request the lines of was do not, none when now gives no more. It
// errs toward more: an entry gives no more only when one line of was on a covering host and the same port holds its
// path, or every path, with each of its methods.
func HostsMore(was, now []HostAllow) []HostAllow {
	var out []HostAllow
	for _, h := range now {
		if slices.ContainsFunc(h.Allow, func(e Entry) bool { return !heldBy(was, h.Host, e) }) {
			out = append(out, h)
		}
	}
	return out
}

// OwnSpecMore says whether now, a proposed own spec of t, gives more access than was, its current one: a host line
// HostsMore finds, a GitHub grant AccessChange adds to what t holds, or any change but of the prompts. A model or harness
// change gives no access, yet waits: it does nothing for the running session, and a later start pays for it with no cap.
func (t Task) OwnSpecMore(was, now OwnSpec) bool {
	if len(HostsMore(was.Hosts, now.Hosts)) > 0 {
		return true
	}
	if _, changes, err := t.AccessChange(now.Forge); err != nil || slices.ContainsFunc(changes, GrantChange.adds) {
		return true
	}
	was.Prompt, was.ReviewPrompt, was.Hosts, was.Forge = now.Prompt, now.ReviewPrompt, now.Hosts, now.Forge
	return !reflect.DeepEqual(was, now)
}

func heldBy(was []HostAllow, host HostPort, e Entry) bool {
	return slices.ContainsFunc(was, func(o HostAllow) bool {
		return o.Host.Port == host.Port && o.Host.Host.Covers(host.Host) && slices.ContainsFunc(o.Allow, func(oe Entry) bool {
			return (oe.Path == e.Path || oe.Path == "/**") && !slices.ContainsFunc(e.Methods, func(m Method) bool { return !slices.Contains(oe.Methods, m) })
		})
	})
}
