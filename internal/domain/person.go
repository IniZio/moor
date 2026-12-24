package domain

import (
	"strings"
	"unicode"
)

// Person is who started, saved or enrolled something, as the store keeps it. Its shape is one of PersonKind's, which
// Kind reads; nothing else looks inside the text.
type Person string

// PersonKind is the shape of a Person.
type PersonKind uint8

const (
	// PersonNamed is the name a sign-in proxy's header gave, kept as it came. Own sign-in rewrites it once at cutover.
	PersonNamed PersonKind = iota
	// PersonForge is a forge account, <forge host>/<user id>, such as github.com/1234567.
	PersonForge
	// PersonService is automation with no person, service:<name>.
	PersonService
	// PersonEvent is an event that started a task with nobody behind it, event:<source>.
	PersonEvent
	// PersonSeed saved the settings a deployment started with.
	PersonSeed
)

const (
	servicePrefix = "service:"
	// SeedPerson saved the first settings, from the deployment's seed file.
	SeedPerson Person = "seed"
	// agentName is the password user automation signed in as behind the proxy.
	agentName = "agent"
)

// TerminalPerson is a line typed into a task's terminal, which an older desk image passed on as an answer, so stored
// asks may still name it. Anyone at the terminal typed it, the task's agent included.
const TerminalPerson Person = "terminal"

// Decides tells whether p is a person signed in as themselves, the only one who decides a proposal.
func (p Person) Decides() bool {
	k := p.Kind()
	return (k == PersonNamed || k == PersonForge) && p != "" && p != TerminalPerson && p != agentName
}

// EventPerson is the starter of a task that an event started with nobody running it by hand.
func EventPerson(source EventSource) Person { return Person(EventStarterPrefix + string(source)) }

// ServicePerson is the automation named name.
func ServicePerson(name string) Person { return Person(servicePrefix + name) }

// Kind reads the shape of p.
func (p Person) Kind() PersonKind {
	s := string(p)
	switch {
	case p == SeedPerson:
		return PersonSeed
	case strings.HasPrefix(s, EventStarterPrefix):
		return PersonEvent
	case strings.HasPrefix(s, servicePrefix) && len(s) > len(servicePrefix):
		return PersonService
	}
	host, id, ok := strings.Cut(s, "/")
	if ok && host != "" && !strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || r == '@' || r == ',' }) &&
		id != "" && strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
		return PersonForge
	}
	return PersonNamed
}

// Event is the source of an event starter.
func (p Person) Event() (EventSource, bool) {
	if p.Kind() != PersonEvent {
		return "", false
	}
	return EventSource(strings.TrimPrefix(string(p), EventStarterPrefix)), true
}

// Service is the name of a service identity.
func (p Person) Service() (string, bool) {
	if p.Kind() != PersonService {
		return "", false
	}
	return strings.TrimPrefix(string(p), servicePrefix), true
}

// Forge is the host and user id of a forge account.
func (p Person) Forge() (host, id string, ok bool) {
	if p.Kind() != PersonForge {
		return "", "", false
	}
	host, id, _ = strings.Cut(string(p), "/")
	return host, id, true
}

// EmailCutover is p under OIDC sign-in, whose person is their email: a name the sign-in proxy gave as email and id
// becomes the email, the proxy's agent user becomes the agent service, and every other shape stays, so a second
// cutover changes nothing.
func (p Person) EmailCutover() Person {
	switch {
	case p.Kind() != PersonNamed:
		return p
	case p == agentName:
		return ServicePerson(agentName)
	}
	if email, _, ok := strings.Cut(string(p), ","); ok && strings.Contains(email, "@") {
		return Person(email)
	}
	return p
}

// Cutover is p under own sign-in: the proxy's agent user becomes the agent service, any other name the proxy gave
// becomes owner, and every other shape stays, so a second cutover changes nothing.
func (p Person) Cutover(owner Person) Person {
	switch {
	case p == "" || p.Kind() != PersonNamed:
		return p
	case p == agentName:
		return ServicePerson(agentName)
	}
	return owner
}
