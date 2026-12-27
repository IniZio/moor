package wire

// SessionScan asks for the files of the launch's agent session as Harness declares them, none when it declares none.
type SessionScan struct {
	Fence
	Harness string `json:"harness"`
}

// SessionScanned is the files a session scan found, by their paths below the folder the launcher declares.
type SessionScanned struct {
	Files []SharedFile `json:"files"`
}

// SessionRestore is the saved session a reopened task's start puts back before its agent starts: each file by its path
// below the folder the launcher declares, its size and sha256, and an address that reads that one blob for a short
// while. The runner reads the session id from the paths, as the declaration named the files by it.
type SessionRestore struct {
	Files []SessionGet `json:"files"`
}

// SessionGet is one file of a saved session: GET URL with Header gives Size bytes that hash to SHA256.
type SessionGet struct {
	Path   string            `json:"path"`
	Size   int64             `json:"size"`
	SHA256 string            `json:"sha256"`
	URL    string            `json:"url"`
	Header map[string]string `json:"header,omitempty"`
}

// SessionUpload asks the runner to PUT files of the launch's agent session, each to its own address.
type SessionUpload struct {
	Fence
	Harness string      `json:"harness"`
	Puts    []ResultPut `json:"puts"`
}
