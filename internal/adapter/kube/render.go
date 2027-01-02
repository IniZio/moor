package kube

import (
	"encoding/json"
	"strconv"
	"strings"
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

// PodSpec describes one task's pod and its Docker-data volume.
type PodSpec struct {
	Prefix  string // product prefix: names and moor.product label
	Task    string
	Run     string // fence triple, as strings
	Gen     string
	Box     string
	Image   string // the boxhost image, or the vmhost image for ShapeVM
	Shape   string // ShapeBoxhost (or empty) or ShapeVM
	Memory  string
	CPU     string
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
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": p.Name(), "labels": p.labels()},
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
				"resources": map[string]any{"limits": map[string]any{"memory": p.Memory, "cpu": p.CPU, "devic.es/kvm": 1}},
				"volumeMounts": []any{
					map[string]any{"name": "docker", "mountPath": "/var/lib/moor"},
					map[string]any{"name": "tun", "mountPath": "/dev/net/tun"},
					map[string]any{"name": "scratch", "mountPath": "/var/lib/moor-scratch"},
				},
			}},
			"volumes": []any{
				map[string]any{"name": "docker", "persistentVolumeClaim": map[string]any{"claimName": p.Name()}},
				map[string]any{"name": "tun", "hostPath": map[string]any{"path": "/dev/net/tun", "type": "CharDevice"}},
				map[string]any{"name": "scratch", "emptyDir": scratchDir(p.Memory)},
			},
		},
	}
}

// scratchDir is the node-local room a snapshot of the guest takes before it is packed onto the claim: the pod's
// memory and a GiB. A memory limit in another unit leaves the room unbounded.
func scratchDir(memory string) map[string]any {
	if n, err := strconv.Atoi(strings.TrimSuffix(memory, "Gi")); err == nil && strings.HasSuffix(memory, "Gi") {
		return map[string]any{"sizeLimit": strconv.Itoa(n+1) + "Gi"}
	}
	if n, err := strconv.Atoi(strings.TrimSuffix(memory, "Mi")); err == nil && strings.HasSuffix(memory, "Mi") {
		return map[string]any{"sizeLimit": strconv.Itoa(n+1024) + "Mi"}
	}
	return map[string]any{}
}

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
