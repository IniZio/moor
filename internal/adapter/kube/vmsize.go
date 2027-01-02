package kube

// VMOverhead is the memory a VM pod holds beyond its guest's RAM and page tables: cloud-hypervisor, moor-vmhost and
// their page cache. scripts/kube-proof.sh measures it as memory.peak less the guest.
const VMOverhead int64 = 512 << 20

// VMLimit is the memory request and limit of a VM pod whose guest has guest bytes of RAM.
func VMLimit(guest int64) int64 { return guest + guest/512 + VMOverhead }
