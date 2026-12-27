package domain

// ChatSurface tells whether surface is a chat whose thread a task runs in, which takes what the agent did not pass to
// the reply tool. Only Slack is one. GitHub is not, as a pull request may be public, and a surface added later is not
// until it is named here.
func ChatSurface(surface string) bool {
	return surface == SurfaceSlack
}

// Root is the message a chat thread began with, where the answers of its task go: the origin of the thread's first line.
// Nil for a thread on no chat surface, such as a pull request on GitHub, whose comments may be read by anyone.
func (t Thread) Root() *Origin {
	if t.Line == nil || t.Line.Origin == nil || !ChatSurface(t.Line.Origin.Surface) {
		return nil
	}
	return t.Line.Origin
}

// Unasked is words a post carries that the agent did not pass to the reply tool: its last words of a turn, or a line a
// person typed in moor. Only UnaskedAt fills it, so no place but a chat thread gets it.
type Unasked struct{ words string }

// UnaskedAt is words as a post at to may carry them: as they are for a chat thread, and empty for any other place.
func UnaskedAt(to Origin, words string) Unasked {
	if !ChatSurface(to.Surface) {
		return Unasked{}
	}
	return Unasked{words: words}
}

// Words are the words, empty for none.
func (u Unasked) Words() string { return u.words }
