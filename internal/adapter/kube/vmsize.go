package kube

// VMOverhead is the memory a VM pod holds beyond its guest's RAM and page tables: cloud-hypervisor, moor-vmhost and
// their dirty page cache. Measured at 2Gi and 4Gi guests, anon+kernel+dirty peaked 161Mi past guest+guest/512 (142Mi of
// it dirty cache at boot); 256Mi is that plus 25%, rounded up to 64Mi. memory.peak cannot measure it: clean cache fills
// the pod to its limit and is reclaimed.
const VMOverhead int64 = 256 << 20

// VMLimit is the memory request and limit of a VM pod whose guest has guest bytes of RAM.
func VMLimit(guest int64) int64 { return guest + guest/512 + VMOverhead }

// GuestReserve is the guest RAM its Box leaves to the desk, the proxies and dockerd: measured at 1273Mi, plus 20%.
const GuestReserve int64 = 1536 << 20
