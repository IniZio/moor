package wire

// ImagesOffer names the images to fetch, and in Keep the images a live task's lock names, which stay.
type ImagesOffer struct {
	Images
	Keep []string `json:"keep,omitempty"`
}

// Images are the images of a task's parts. An empty one is the runner's own, from its flags.
type Images struct {
	Box   string `json:"box,omitempty"`
	Desk  string `json:"desk,omitempty"`
	Relay string `json:"relay,omitempty"`
	Proxy string `json:"proxy,omitempty"`
}
