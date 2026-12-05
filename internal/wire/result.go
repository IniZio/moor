package wire

// ResultScan asks for the files at Path on the launch's desk share: Path itself when it is a file, or every regular
// file below it when it is a folder.
type ResultScan struct {
	Fence
	Path string `json:"path"`
}

// ResultScanned is what a scan found: Dir, the folder the files' paths start from, and the files.
type ResultScanned struct {
	Dir   string       `json:"dir"`
	Files []SharedFile `json:"files"`
}

// SharedFile is one file on the desk's share: its path from the scan's Dir, its size and its sha256 in hex.
type SharedFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ResultUpload asks the runner to PUT files below Dir on the launch's desk share, each to its own address.
type ResultUpload struct {
	Fence
	Dir  string      `json:"dir"`
	Puts []ResultPut `json:"puts"`
}

// ResultPut is one file to upload: exactly Size bytes of Path, from the upload's Dir, to URL with Header.
type ResultPut struct {
	Path   string            `json:"path"`
	Size   int64             `json:"size"`
	URL    string            `json:"url"`
	Header map[string]string `json:"header,omitempty"`
}
