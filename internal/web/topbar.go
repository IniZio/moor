package web

import "net/http"

// HomePage names the organisation's home repository and links its page on the forge. Both are empty for a home with no
// forge page, such as a folder.
type HomePage interface {
	HomePage() (name, url string)
}

// topOf fills what the avatar menu shows: who is signed in and where the organisation's home is.
func (s *server) topOf(r *http.Request, p page) page {
	p.Name = p.Person
	if a, ok := accountOf(r.Context()); ok {
		p.Login = a.Login
		if a.Name != "" {
			p.Name = a.Name
		}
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
