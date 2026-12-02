package domain

// Usage is what a task's agent spent, as its harness's session transcript tells: the tool calls it made, the tokens
// the model read and wrote less those read back from the prompt cache, and the model's id.
type Usage struct {
	Steps  int
	Tokens int64
	Model  string
}
