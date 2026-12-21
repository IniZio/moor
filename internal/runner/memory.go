package runner

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/wire"
)

// report answers with the host's available memory and free processors. The runner runs on the host, not in a container, and a container
// without lxcfs reads the host's /proc/meminfo too, so the number is the host's.
func (r *Runner) report(st Stream) error {
	if err := decode(st, &wire.RunnerReport{}); err != nil {
		return err
	}
	read := r.cfg.Memory
	if read == nil {
		read = hostMemory
	}
	mem, err := read()
	if err != nil {
		return err
	}
	rep := wire.RunnerReportReply{MemAvailable: mem}
	if free, ok := r.cpu.free(); ok {
		rep.CPUFree = &free
	}
	return reply(st, rep)
}

func hostMemory() (uint64, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, fmt.Errorf("read meminfo: %w", err)
	}
	return memAvailable(string(b))
}

// memAvailable is the MemAvailable line of a /proc/meminfo, in bytes.
func memAvailable(meminfo string) (uint64, error) {
	for line := range strings.Lines(meminfo) {
		v, ok := strings.CutPrefix(line, "MemAvailable:")
		if !ok {
			continue
		}
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("meminfo: %w", err)
		}
		return kb << 10, nil
	}
	return 0, errors.New("meminfo: no MemAvailable line")
}
