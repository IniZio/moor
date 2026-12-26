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

// SessionUpload asks the runner to PUT files of the launch's agent session, each to its own address.
type SessionUpload struct {
	Fence
	Harness string      `json:"harness"`
	Puts    []ResultPut `json:"puts"`
}
