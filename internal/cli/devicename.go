package cli

import "os"

func deviceName() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "moor"
	}
	return "moor on " + host
}
