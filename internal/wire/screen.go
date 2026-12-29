package wire

// BoxScreen opens a viewer on the display of the launch's running Box Name, main when it names none. After the empty
// reply the stream carries raw RFB bytes both ways. A watcher's input is dropped in the Box; Steer passes it on. Closing
// the stream ends the viewer.
type BoxScreen struct {
	Fence
	Name  string `json:"name,omitempty"`
	Steer bool   `json:"steer,omitempty"`
}
