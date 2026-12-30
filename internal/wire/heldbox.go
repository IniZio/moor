package wire

const KindBoxMake Kind = "box.make"

// BoxMake makes the Box a person holds, keyed by its fence: its Box proxy, relay and Box on networks and volumes of their
// own, with no desk, the Box from the Box image with an empty work tree. A make of a Box the host has joins it.
type BoxMake struct {
	Fence
	Proxies ProxyAccess `json:"proxies"`
	Images  *Images     `json:"images,omitempty"`
}

type BoxMakeReply struct{}
