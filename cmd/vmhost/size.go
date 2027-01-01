package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// vmmHeadroom is the pod memory that cloud-hypervisor, moor-vmhost and the readiness probes use beside the guest's RAM.
const vmmHeadroom = 256 << 20

const (
	fallbackMemory = "2048M"
	fallbackCPUs   = 2
)

// fit sizes a guest the flags left unsized to the pod's cgroup limits in dir: its memory the pod's limit less
// vmmHeadroom, its vCPUs the CPU limit rounded up. A pod without a limit gets the fallbacks.
func fit(cfg config, dir string) config {
	if cfg.memory == "" {
		cfg.memory = guestMemory(read(filepath.Join(dir, "memory.max")))
	}
	if cfg.cpus == 0 {
		cfg.cpus = guestCPUs(read(filepath.Join(dir, "cpu.max")))
	}
	return cfg
}

// guestMemory is the guest's memory for the cgroup's memory.max.
func guestMemory(max string) string {
	if n, err := strconv.ParseInt(max, 10, 64); err == nil && n > 2*vmmHeadroom {
		return strconv.FormatInt((n-vmmHeadroom)>>20, 10) + "M"
	}
	return fallbackMemory
}

// guestCPUs is the guest's vCPUs for the cgroup's cpu.max, "<quota> <period>" or "max <period>".
func guestCPUs(max string) int {
	f := strings.Fields(max)
	if len(f) != 2 {
		return fallbackCPUs
	}
	quota, qerr := strconv.ParseInt(f[0], 10, 64)
	period, perr := strconv.ParseInt(f[1], 10, 64)
	if qerr != nil || perr != nil || quota <= 0 || period <= 0 {
		return fallbackCPUs
	}
	return int((quota + period - 1) / period)
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}
