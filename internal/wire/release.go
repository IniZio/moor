package wire

// RunnerAsset is the name of the runner tarball of build for os and arch, as a release publishes it.
func RunnerAsset(build, os, arch string) string {
	return "moor-runner-" + build + "-" + os + "-" + arch + ".tar.gz"
}

// CLIAsset is the name of the moor command's tarball of build for os and arch, published beside the runner's.
func CLIAsset(build, os, arch string) string {
	return "moor-" + build + "-" + os + "-" + arch + ".tar.gz"
}

// SumLine is the line sha256sum writes for the file name, which a release's .sha256 file holds and its signature signs.
func SumLine(sha256, name string) []byte { return []byte(sha256 + "  " + name + "\n") }
