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
	// Who is the writer's id on the surface, where a note to them alone goes.
	Who string
	// Name is how the surface shows the writer, such as Kai.
	Name string
	// Text is what was written, with the mention removed and a leading repository name taken out.
	Text string
	// Named is the repository the first word named, nil when no word did.
	Named *Repo
	// Channel is the repositories whose settings name the channel the line was written in.
	Channel []Repo
	// Default is the repositories whose slack key marks them the default of the channel the line was written in.
	Default []Repo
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
	// Who is the presser's id on the surface, where a note to them alone goes.
	Who  string
	Repo Repo
}

// Thread is what moor holds of a conversation on a chat surface: the task it started, empty while it still asks which
// repository to start on or its starter has no agent key, and the person whose first line opened it, on whose key its
// task runs. Line is that first line, which a start waits with.
type Thread struct {
	Task      TaskID
	StartedBy Person
	Line      *MessageData
}

// Starter is how the surface shows the thread's starter, such as Kai, or their person when no line names them.
func (t Thread) Starter() string {
	if t.Line != nil && t.Line.Origin != nil && t.Line.Origin.Account != "" {
		return t.Line.Origin.Account
	}
	return string(t.StartedBy)
}

// SurfaceSlack is the Origin.Surface of a line written in Slack, as "Kai on Slack" reads it.
const SurfaceSlack = "Slack"

// What moor answers a said line it takes no request from, in the design's words.
const (
	// SaidNotMember answers a guest, an account of another workspace, a Slack Connect channel, an account with no email,
	// and an email no moor person has.
	SaidNotMember = "moor takes requests only from members of this workspace in its own channels."
	// SaidStopped answers a line in the thread of a task that was cancelled or superseded.
	SaidStopped = "This task was stopped and takes no messages. Open in moor to run it again."
)

// RefusedNoPerson is why a writer is refused whose email no moor person has. A person is matched by email alone, never by name.
const RefusedNoPerson = "an email no moor person has"

// SaidRefusedNote is what moor tells, to that writer alone, a said line it takes no request from: the sentence of
// SaidNotMember, why this one came from a writer it takes none from, and the one step that exists. Only an email no moor
// person has has a step. Where people sign in by email, which is how the portal knows them, they sign in at portal with
// that email. Under any other sign-in no Slack account is matched to a person, and the note says so and promises nothing.
func SaidRefusedNote(why, portal string, byEmail bool) string {
	note := SaidNotMember + " Your request came from " + why + "."
	switch {
	case why != RefusedNoPerson:
		return note
	case !byEmail:
		return note + " This moor does not sign people in by email, so it cannot match your Slack account to a person."
	case portal == "":
		return note + " Sign in to moor with the email of your Slack account, then mention moor again."
	}
	return note + " Sign in to moor at <" + portal + "> with the email of your Slack account, then mention moor again."
}

// SaidEnded answers, in the thread, a line its task refused because it failed, went unanswered or was stopped. It says
// what became of the task as its page does, and the two ways on: the page's Re-run button, or a new thread.
func SaidEnded(t Task) string {
	what, ok := endedWords[t.State]
	if !ok {
		what = "ended"
	}
	return "This task " + what + " and did not take your message. Press Re-run on its page, or mention moor in a new thread."
}

// endedWords is how SaidEnded tells what became of a task the page shows as Failed, Unanswered or Stopped.
var endedWords = map[State]string{Failed: "failed", Unanswered: "went unanswered", Cancelled: "was stopped", Superseded: "was stopped"}

// OnlyStarter answers a pick, or a line in a thread still waiting for its start, by anyone but the starter.
func OnlyStarter(t Thread) string {
	name := t.Starter()
	return "Only " + name + " can pick: the task runs on " + name + "'s key."
}

// Line is the said line as a line of its task's conversation, named by its delivery so a resend is the same line.
func (s Said) Line(delivery string) MessageData {
	return MessageData{
		Role: RolePerson, By: s.By, Text: s.Text, Source: SourceTyped, ID: "slack-" + delivery,
		Origin: &Origin{Surface: SurfaceSlack, Account: s.Name, Ref: s.Ref, URL: s.URL},
	}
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
	// RouteThread starts a task on no repository of its own, which may reach each of Choices, none for a channel no
	// repository names, and clones the one its work needs.
	RouteThread
)

// Starts tells whether the route starts a task.
func (k RouteKind) Starts() bool { return k == RouteStart || k == RouteThread }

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
// hears every other line. A thread still waiting for its start takes a new try only from its starter. Otherwise a
// repository the line names starts, then the one repository the channel marks its default, then the one repository
// the channel names; a channel that names several, with no one mark, starts on no repository of its own among them, and
// a channel that names none starts on no repository of its own with none to reach.
func RouteSaid(thread *Thread, s Said) Route {
	switch {
	case s.Refused != "":
		return Route{Kind: RouteRefuse, Why: s.Refused}
	// The owner's answer to who may add a line to someone else's task: any member of the workspace, on the starter's key.
	case thread != nil && thread.Task != "":
		return Route{Kind: RouteHear, Task: thread.Task}
	case thread != nil && s.By != thread.StartedBy:
		return Route{Kind: RouteRefuse, Why: OnlyStarter(*thread)}
	case s.Named != nil:
		return Route{Kind: RouteStart, Repo: *s.Named}
	case len(s.Default) == 1:
		return Route{Kind: RouteStart, Repo: s.Default[0]}
	case len(s.Channel) == 1:
		return Route{Kind: RouteStart, Repo: s.Channel[0]}
	case len(s.Channel) > 1:
		return Route{Kind: RouteThread, Choices: s.Channel}
	}
	return Route{Kind: RouteThread}
}

// RoutePick decides what a press of the repository choice does, given the thread it was pressed in, nil when moor holds
// none. Only the starter's press starts, since the task runs on the starter's key, and only while nothing started.
func RoutePick(thread *Thread, p Pick) Route {
	switch {
	case p.By == "":
		return Route{Kind: RouteRefuse, Why: SaidNotMember}
	case thread == nil:
		return Route{Kind: RouteRefuse, Why: "no thread asked which repository"}
	case p.By != thread.StartedBy:
		return Route{Kind: RouteRefuse, Why: OnlyStarter(*thread)}
	case thread.Task != "":
		return Route{Kind: RouteRefuse, Why: "task " + string(thread.Task) + " already started", Task: thread.Task}
	}
	return Route{Kind: RouteStart, Repo: p.Repo}
}
