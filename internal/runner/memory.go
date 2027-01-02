package runner

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/wire"
)

// report answers with the host's available memory, free swap and free processors. The runner runs on the host, and a
// container without lxcfs reads the host's /proc/meminfo too, so the numbers are the host's. A Config.Memory tells no swap.
func (r *Runner) report(st Stream) error {
	if err := decode(st, &wire.RunnerReport{}); err != nil {
		return err
	}
	rep := wire.RunnerReportReply{NotHost: r.cfg.TasksElsewhere}
	var err error
	if read := r.cfg.Memory; read != nil {
		rep.MemAvailable, err = read()
	} else {
		rep.MemAvailable, rep.SwapFree, err = hostMemory()
	}
	if err != nil {
		return err
	}
	if free, ok := r.cpu.free(); ok {
		rep.CPUFree = &free
	}
	return reply(st, rep)
}

func hostMemory() (uint64, *uint64, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, nil, fmt.Errorf("read meminfo: %w", err)
	}
	avail, err := memAvailable(string(b))
	if err != nil {
		return 0, nil, err
	}
	return avail, swapFree(string(b)), nil
}

// memAvailable is the MemAvailable line of a /proc/meminfo, in bytes.
func memAvailable(meminfo string) (uint64, error) {
	bytes, ok, err := meminfoBytes(meminfo, "MemAvailable")
	if err == nil && !ok {
		err = errors.New("meminfo: no MemAvailable line")
	}
	return bytes, err
}

// swapFree is the SwapFree line of a /proc/meminfo, in bytes, and nil for no readable line.
func swapFree(meminfo string) *uint64 {
	bytes, ok, err := meminfoBytes(meminfo, "SwapFree")
	if err != nil || !ok {
		return nil
	}
	return &bytes
}

// SwapFree is the SwapFree line of a /proc/meminfo, in bytes, and nil for no readable line.
func SwapFree(meminfo string) *uint64 { return swapFree(meminfo) }

func meminfoBytes(meminfo, name string) (uint64, bool, error) {
	for line := range strings.Lines(meminfo) {
		v, ok := strings.CutPrefix(line, name+":")
		if !ok {
			continue
		}
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("meminfo: %w", err)
		}
		return kb << 10, true, nil
	}
	return 0, false, nil
}
