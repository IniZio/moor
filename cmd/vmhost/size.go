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
		cfg.memory = fallbackMemory
		if n, err := strconv.ParseInt(read(filepath.Join(dir, "memory.max")), 10, 64); err == nil && n > 2*vmmHeadroom {
			cfg.memory = strconv.FormatInt((n-vmmHeadroom)>>20, 10) + "M"
		}
	}
	if cfg.cpus == 0 {
		cfg.cpus = fallbackCPUs
		if f := strings.Fields(read(filepath.Join(dir, "cpu.max"))); len(f) == 2 {
			quota, qerr := strconv.ParseInt(f[0], 10, 64)
			period, perr := strconv.ParseInt(f[1], 10, 64)
			if qerr == nil && perr == nil && quota > 0 && period > 0 {
				cfg.cpus = int((quota + period - 1) / period)
			}
		}
	}
	return cfg
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}
