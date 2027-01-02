package kube

import (
	"encoding/json"
	"strconv"
)

// Pod shapes. ShapeBoxhost runs the task's dockerd in a privileged pod of its own user namespace.
// ShapeVM runs only cloud-hypervisor in the old nexus executor's shape, and the guest VM runs the dockerd.
const (
	ShapeBoxhost = "boxhost"
	ShapeVM      = "vm"
)

// vmGuestDrainSeconds is how long a VM pod gets to hibernate its guest onto the claim, or else shut it down.
const vmGuestDrainSeconds = 300

// vmSupplementalGroup is the node's kvm group, which owns /dev/kvm.
const vmSupplementalGroup = 994

// DiskLabel marks a pod whose moor-vmhost may be asked for its disk: an older one boots a second VM on the live disk.
const DiskLabel = "moor.disk"

// PodSpec describes one task's pod and its Docker-data volume.
type PodSpec struct {
	Prefix  string // product prefix: names and moor.product label
	Task    string
	Run     string // fence triple, as strings
	Gen     string
	Box     string
	Image   string // the boxhost image, or the vmhost image for ShapeVM
	Shape   string // ShapeBoxhost (or empty) or ShapeVM
	Memory  string // boxhost memory limit; the vm shape sizes its pod from Guest
	CPU     string
	Guest   int64 // ShapeVM: guest RAM in bytes, from which the pod's memory is computed
	Storage string
}

// Name is the pod and PVC name.
func (p PodSpec) Name() string { return p.Prefix + "-" + p.Task }

func (p PodSpec) labels() map[string]any {
	return map[string]any{
		"moor.product": p.Prefix,
		"moor.task":    p.Task,
		"moor.run":     p.Run,
		"moor.gen":     p.Gen,
		"moor.box":     p.Box,
	}
}

// BoxPod renders the pod manifest (JSON, which kubectl reads as YAML).
func BoxPod(p PodSpec) []byte {
	if p.Shape == ShapeVM {
		return render(p.vmPod())
	}
	return render(map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": p.Name(), "labels": p.labels()},
		"spec": map[string]any{
			"hostUsers":                     false,
			"automountServiceAccountToken":  false,
			"terminationGracePeriodSeconds": 30,
			"containers": []any{map[string]any{
				"name":            "boxhost",
				"image":           p.Image,
				"securityContext": map[string]any{"privileged": true},
				"readinessProbe": map[string]any{
					"exec":          map[string]any{"command": []any{"docker", "info"}},
					"periodSeconds": 1, "timeoutSeconds": 5,
				},
				"resources":    map[string]any{"limits": map[string]any{"memory": p.Memory, "cpu": p.CPU}},
				"volumeMounts": []any{map[string]any{"name": "docker", "mountPath": "/var/lib/docker"}},
			}},
			"volumes": []any{map[string]any{
				"name":                  "docker",
				"persistentVolumeClaim": map[string]any{"claimName": p.Name()},
			}},
		},
	})
}

// vmPod is the VM shape: the host user namespace as root, not privileged, with only the capabilities
// cloud-hypervisor needs for its tap device and mounts, and /dev/kvm from the device plugin.
func (p PodSpec) vmPod() map[string]any {
	labels := p.labels()
	labels[DiskLabel] = "told"
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": p.Name(), "labels": labels},
		"spec": map[string]any{
			"hostUsers":                     true,
			"automountServiceAccountToken":  false,
			"terminationGracePeriodSeconds": vmGuestDrainSeconds,
			"securityContext":               map[string]any{"supplementalGroups": []any{vmSupplementalGroup}},
			"containers": []any{map[string]any{
				"name":  "vmhost",
				"image": p.Image,
				"securityContext": map[string]any{
					"privileged":               false,
					"allowPrivilegeEscalation": false,
					"runAsUser":                0,
					"seccompProfile":           map[string]any{"type": "RuntimeDefault"},
					"capabilities": map[string]any{
						"drop": []any{"ALL"},
						"add":  []any{"NET_ADMIN", "SYS_ADMIN", "SETFCAP"},
					},
				},
				"readinessProbe": map[string]any{
					"exec":          map[string]any{"command": []any{"moor-vmhost", "ready"}},
					"periodSeconds": 1, "timeoutSeconds": 5,
				},
				"args":      []any{"-memory", strconv.FormatInt(p.Guest>>20, 10) + "M", "-cpus", p.CPU},
				"resources": vmResources(p),
				"volumeMounts": []any{
					map[string]any{"name": "docker", "mountPath": "/var/lib/moor"},
					map[string]any{"name": "tun", "mountPath": "/dev/net/tun"},
					map[string]any{"name": "scratch", "mountPath": "/var/lib/moor-scratch"},
				},
			}},
			"volumes": []any{
				map[string]any{"name": "docker", "persistentVolumeClaim": map[string]any{"claimName": p.Name()}},
				map[string]any{"name": "tun", "hostPath": map[string]any{"path": "/dev/net/tun", "type": "CharDevice"}},
				map[string]any{"name": "scratch", "emptyDir": map[string]any{"sizeLimit": mib(p.Guest+1<<30) + "Mi"}},
			},
		},
	}
}

// vmCPURequest is the processors a VM pod reserves. A Box is idle most of the time, so it may use p.CPU and reserves less.
const vmCPURequest = "1"

// vmResources holds the pod to the limit computed from its guest: it requests all of its memory, so it is never
// killed for memory the guest was promised.
func vmResources(p PodSpec) map[string]any {
	of := func(cpu string) map[string]any {
		return map[string]any{"memory": mib(VMLimit(p.Guest)) + "Mi", "cpu": cpu, "devic.es/kvm": 1}
	}
	return map[string]any{"requests": of(vmCPURequest), "limits": of(p.CPU)}
}

// mib is n bytes in whole MiB, rounded up.
func mib(n int64) string { return strconv.FormatInt((n+1<<20-1)>>20, 10) }

// BoxPVC renders the volume claim that holds the pod's /var/lib/docker.
func BoxPVC(p PodSpec) []byte {
	size := p.Storage
	if size == "" {
		size = "20Gi"
	}
	return render(map[string]any{
		"apiVersion": "v1",
		"kind":       "PersistentVolumeClaim",
		"metadata":   map[string]any{"name": p.Name(), "labels": p.labels()},
		"spec": map[string]any{
			"accessModes": []any{"ReadWriteOnce"},
			"resources":   map[string]any{"requests": map[string]any{"storage": size}},
		},
	})
}

func render(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}
