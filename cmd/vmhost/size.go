package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/adapter/kube"
)

const fallbackCPUs = 2

// fit sizes a guest's vCPUs, when the flags left them 0, to the CPU limit in the cgroup dir, rounded up. A pod without
// a limit gets the fallback.
func fit(cfg config, dir string) config {
	if cfg.cpus == 0 {
		cfg.cpus = guestCPUs(read(filepath.Join(dir, "cpu.max")))
	}
	return cfg
}

// podRoom says whether the cgroup's memory.max holds a guest of guest bytes with its page tables and the VMM.
func podRoom(max string, guest int64) error {
	n, err := strconv.ParseInt(max, 10, 64)
	if err != nil {
		return nil
	}
	if need := kube.VMLimit(guest); n < need {
		return fmt.Errorf("pod memory limit %d is below guest %d plus its page tables and VMM %d", n, guest, need-guest)
	}
	return nil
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
