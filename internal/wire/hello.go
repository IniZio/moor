package wire

import "encoding/json"

// Hello opens a link. OS and Arch name the runner's platform, which picks its release tarball. A runner that
// sends none cannot update itself.
type Hello struct {
	Runner string `json:"runner"`
	Proto  int    `json:"proto"`
	Build  string `json:"build"`
	OS     string `json:"os,omitempty"`
	Arch   string `json:"arch,omitempty"`
	// Content is what the release that holds this runner publishes as its .content file, none from an older runner.
	Content string `json:"content,omitempty"`
	// Facts are the JSON of what the runner read of its host, none from an older runner; the hello is read without strict decoding.
	Facts json.RawMessage `json:"facts,omitempty"`
}
