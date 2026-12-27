package domain

import "strconv"

// Size is a memory size as a person reads it: MiB under a GiB, else GiB to one decimal.
func Size(b int64) string {
	if b < 1<<30 {
		return strconv.FormatInt(b>>20, 10) + " MiB"
	}
	return strconv.FormatFloat(float64(b)/(1<<30), 'f', 1, 64) + " GiB"
}
