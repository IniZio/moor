package web

import (
	"net/http"
)

func (s *server) topOf(_ *http.Request, p page) page { return p }
