package domain

// ResultGist is what a list shows of a task's newest result page without reading the page: its line, how its case rows
// came out in the task's words, and the worst outcome among them. Each is empty when the page has none.
type ResultGist struct {
	Line, Counts string
	Worst        Outcome
}
