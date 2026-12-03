package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// BoxAddr is the etc_hosts address that stands for the Box's own address.
const BoxAddr = "box"

// RepoSpec is the document of one repository: what its tasks need that the org settings cannot say. Every key is
// optional, and the zero value changes nothing. Secrets holds one Rule per credentialed host, its Credential the
// block's name; the value is stored apart from the text, so the document never holds one.
type RepoSpec struct {
	Hosts    []HostAllow
	EtcHosts []EtcHost
	// Setup is the one-line setup command, empty when the spec names none. There is no default.
	Setup   string
	Secrets []Rule
	// Read is the extra repositories added to the read set, fetched read only.
	Read []Repo
}

// HostAllow is a host this repository's tasks may reach with no credential, and the requests allowed to it.
type HostAllow struct {
	Host  HostPort
	Allow []Entry
}

// EtcHost is a name written to the Box's /etc/hosts. Addr is an IP address or BoxAddr.
type EtcHost struct {
	Name HostPattern
	Addr string
}

// DefaultHostAllow is what a host listed with no entries allows: reads.
func DefaultHostAllow() []Entry {
	return []Entry{{Methods: []Method{"GET", "HEAD"}, Path: "/**"}}
}

// RepoSpecSha is the SHA-256 of a spec's text, in hex, as repo_specs keeps it.
func RepoSpecSha(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Key is the repository as repo_specs keeps it, host/owner/name in lower case.
func (r Repo) Key() string { return strings.ToLower(string(r.Host) + "/" + string(r.Path)) }

// Validate refuses a spec a parser could not have made.
func (s RepoSpec) Validate() error {
	if strings.ContainsAny(s.Setup, "\r\n") {
		return fmt.Errorf("%w: setup is one line", ErrBadSettings)
	}
	seen := map[string]bool{}
	for _, r := range s.Secrets {
		if r.Credential == "" || seen[r.Credential] || len(r.Hosts) == 0 {
			return fmt.Errorf("%w: secret %q is repeated or incomplete", ErrBadSettings, r.Credential)
		}
		seen[r.Credential] = true
	}
	for _, e := range s.EtcHosts {
		if e.Addr != BoxAddr {
			if _, err := netip.ParseAddr(e.Addr); err != nil {
				return fmt.Errorf("%w: etc_hosts %q needs an IP address or %s", ErrBadSettings, e.Name, BoxAddr)
			}
		}
	}
	return nil
}

// RepoSpecWrite is one save of a repository's spec as version Base+1. The store refuses any other base with
// ErrStaleSettings.
type RepoSpecWrite struct {
	Repo Repo
	Base int
	Text string
	Note string
	By   Person
	At   time.Time
}

// RepoSpecSave is a whole document typed by a person for Repo, based on version Base.
type RepoSpecSave struct {
	Repo Repo
	SettingsSave
}
