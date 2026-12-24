package web

import (
	"net/http"
	"net/url"
	"strings"
)

// HomePage names the organisation's home repository and links its page on the forge. Both are empty for a home with no
// forge page, such as a folder.
type HomePage interface {
	HomePage() (name, url string)
}

// topOf fills what the avatar menu shows: who is signed in and where the organisation's home is.
func (s *server) topOf(r *http.Request, p page) page {
	p.Name = shortName(p.Person)
	if a, ok := accountOf(r.Context()); ok {
		p.Login = a.Login
	}
	if h, ok := s.deps.Home.(HomePage); ok {
		if name, u := h.HomePage(); name != "" {
			if u = safeURL(u); u != "" {
				p.HomeRepo, p.HomeURL = name, u
			}
		}
	}
	return p
}

// safeURL keeps a result page's address when it is a web address or a path on this site, and gives nothing for
// any other, since an agent chose it and a page must not link a script or a local file.
func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch {
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "":
		return raw
	case u.Scheme == "" && u.Host == "" && strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//"):
		return raw
	}
	return ""
}
