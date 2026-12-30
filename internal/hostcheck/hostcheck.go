// Package hostcheck is what a host has of what moor's runner needs, as facts the runner reads, and the lines a person
// reads about them. The runner prints them before it joins, and the moor command reads them over SSH.
package hostcheck

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Facts are what one host has. Docker is empty when Docker answers for the runner's user, else what it said.
type Facts struct {
	Docker      string  `json:"docker"`
	KVM         bool    `json:"kvm"`
	Tun         bool    `json:"tun"`
	SwapFree    *uint64 `json:"swap_free,omitempty"`
	SwapFloor   uint64  `json:"swap_floor"`
	Processors  int     `json:"processors"`
	CPUFloor    int     `json:"cpu_floor"`
	UserManager bool    `json:"user_manager"`
	Linger      bool    `json:"linger"`
}

// Line is one need: whether the host has it, what the person reads, and whether its lack stops every task.
type Line struct {
	Need  string
	OK    bool
	Text  string
	Stops bool
}

func gib(b uint64) string { return strconv.FormatFloat(float64(b)/(1<<30), 'f', 1, 64) + " GiB" }

// Lines are the facts in the order a person reads them.
func (f Facts) Lines() []Line {
	swap := uint64(0)
	if f.SwapFree != nil {
		swap = *f.SwapFree
	}
	pick := func(ok bool, yes, no string) string {
		if ok {
			return yes
		}
		return no
	}
	return []Line{
		{"Docker", f.Docker == "", pick(f.Docker == "", "Docker answers for this user",
			"Docker does not answer for this user ("+f.Docker+"): install Docker, or add this user to the docker group"), true},
		{"/dev/kvm", f.KVM, pick(f.KVM, "/dev/kvm opens for this user",
			"/dev/kvm does not open for this user, and every Box is given it: turn on KVM (nested virtualisation on a VM) and add this user to the kvm group"), true},
		{"/dev/net/tun", f.Tun, pick(f.Tun, "/dev/net/tun opens for this user",
			"/dev/net/tun does not open for this user, and every Box is given it: load the tun module"), true},
		{"free swap", swap >= f.SwapFloor, pick(swap >= f.SwapFloor, "free swap "+gib(swap)+", at least the "+gib(f.SwapFloor)+" floor",
			"free swap "+gib(swap)+", under the "+gib(f.SwapFloor)+" floor: sleeping Boxes are stopped to free it. Add swap"), false},
		{"processors", f.Processors >= f.CPUFloor, pick(f.Processors >= f.CPUFloor, strconv.Itoa(f.Processors)+" processors, at least the floor of "+strconv.Itoa(f.CPUFloor),
			strconv.Itoa(f.Processors)+" processors, under the floor of "+strconv.Itoa(f.CPUFloor)+": tasks wait here for free processors"), false},
		{"user service manager", f.UserManager, pick(f.UserManager, "a systemd user manager answers",
			"no systemd user manager answers: join runs the runner in its shell, which stops when the shell closes"), false},
		{"linger", f.Linger, pick(f.Linger, "linger is on: the runner keeps running after you log out",
			"linger is off: the runner stops when you log out. Run loginctl enable-linger"), false},
	}
}

// Stopping is the needs whose lack stops every task, empty when the host can run one.
func (f Facts) Stopping() []string {
	var out []string
	for _, l := range f.Lines() {
		if !l.OK && l.Stops {
			out = append(out, l.Need)
		}
	}
	return out
}

// Short is the needs the host lacks that only hold tasks back.
func (f Facts) Short() []string {
	var out []string
	for _, l := range f.Lines() {
		if !l.OK && !l.Stops {
			out = append(out, l.Need)
		}
	}
	return out
}

// Print writes one line per need, yes or no first.
func (f Facts) Print(w io.Writer) error {
	for _, l := range f.Lines() {
		mark := "yes"
		if !l.OK {
			mark = "no "
		}
		if _, err := fmt.Fprintf(w, "%s  %s\n", mark, l.Text); err != nil {
			return fmt.Errorf("output: %w", err)
		}
	}
	return nil
}

// Summary says in one sentence what the host can do and what it is short of.
func (f Facts) Summary() string {
	if stop := f.Stopping(); len(stop) > 0 {
		return "It cannot run a task: it lacks " + strings.Join(stop, ", ") + "."
	}
	if short := f.Short(); len(short) > 0 {
		return "It can run tasks, short of " + strings.Join(short, ", ") + "."
	}
	return "It can run tasks and lacks nothing the check reads."
}
