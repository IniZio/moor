package domain

// Said is what a chat surface's adapter read from one message that addressed the bot, checked at the boundary: nothing
// of the surface's own shapes is left in it. Thread keys the conversation, so every line of a thread reaches the same
// task, and Ref says where a reply or a reaction to this line goes.
type Said struct {
	// Thread is the key of the conversation, such as T/C/root-ts for Slack: the workspace, the channel and the first
	// message of the thread.
	Thread string
	// Ref is where an answer or a reaction to this line goes: channel, thread root and this message.
	Ref string
	// By is the moor person who wrote it: the account's email. It is empty when Refused.
	By Person
	// Name is how the surface shows the writer, such as Kai.
	Name string
	// Text is what was written, with the mention removed and a leading repository name taken out.
	Text string
	// Named is the repository the first word named, nil when no word did.
	Named *Repo
	// Channel is the repositories whose settings name the channel the line was written in.
	Channel []Repo
	// URL is the address of the message on the surface.
	URL string
	// Refused is why moor takes no request from this writer, in a person's words: a guest account, a Slack Connect
	// channel, an account with no email. The route decides what to say; the line is kept so it can.
	Refused string
}

// Pick is a press of a button that chose a repository for a thread that was asking which. By is empty when the
// presser is not a person moor takes requests from.
type Pick struct {
	Thread string
	By     Person
	Repo   Repo
}

// Thread is what moor holds of a conversation on a chat surface: the task it started, empty while it still asks which
// repository to start on.
type Thread struct {
	Task TaskID
}

// RouteKind is where a said line goes.
type RouteKind uint8

const (
	// RouteHear passes the line to the thread's task, which reopens, holds or steers.
	RouteHear RouteKind = iota + 1
	// RouteStart starts a task on Repo.
	RouteStart
	// RouteAsk offers Choices and waits for a pick. No Choices means every repository the organisation allows.
	RouteAsk
	// RouteRefuse takes no request, and Why says why.
	RouteRefuse
)

// Route is what RouteSaid decided. Only the fields of its Kind are set.
type Route struct {
	Kind    RouteKind
	Task    TaskID
	Repo    Repo
	Choices []Repo
	Why     string
}

// RouteSaid decides where a said line goes, given the thread it was written in, nil for the first line of one. A
// refused writer is refused first, so a guest cannot steer a task by writing in its thread. A thread with a task
// hears every other line. Otherwise a repository the line names starts, then the one repository the channel names; a
// channel that names several asks which of them, and a channel that names none asks among all.
func RouteSaid(thread *Thread, s Said) Route {
	switch {
	case s.Refused != "":
		return Route{Kind: RouteRefuse, Why: s.Refused}
	case thread != nil && thread.Task != "":
		return Route{Kind: RouteHear, Task: thread.Task}
	case s.Named != nil:
		return Route{Kind: RouteStart, Repo: *s.Named}
	case len(s.Channel) == 1:
		return Route{Kind: RouteStart, Repo: s.Channel[0]}
	}
	return Route{Kind: RouteAsk, Choices: s.Channel}
}
