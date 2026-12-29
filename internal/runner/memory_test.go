package runner

import "testing"

const sampleMeminfo = `MemTotal:       32859708 kB
MemFree:         1002552 kB
MemAvailable:   21394420 kB
SwapCached:       102592 kB
SwapTotal:      25165816 kB
SwapFree:       13668980 kB
Dirty:               120 kB
`

func TestSwapFreeIsTheSwapFreeLineInBytesZeroWithNoSwapAndNilWithNoLine(t *testing.T) {
	if got := swapFree(sampleMeminfo); got == nil || *got != 13668980<<10 {
		t.Errorf("swap free of the sample is %v, want %d bytes", got, uint64(13668980)<<10)
	}
	if got := swapFree("MemAvailable: 100 kB\nSwapTotal:             0 kB\nSwapFree:              0 kB\n"); got == nil || *got != 0 {
		t.Errorf("swap free of a host with no swap is %v, want known and zero", got)
	}
	if got := swapFree("MemAvailable: 100 kB\n"); got != nil {
		t.Errorf("swap free with no SwapFree line is %d, want not known", *got)
	}
	if got := swapFree("SwapFree: lots kB\n"); got != nil {
		t.Errorf("swap free of a line that is no number is %d, want not known", *got)
	}
	if got, err := memAvailable(sampleMeminfo); err != nil || got != 21394420<<10 {
		t.Errorf("memory available of the sample is %d, %v, want %d", got, err, uint64(21394420)<<10)
	}
}
