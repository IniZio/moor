package web

import (
	"encoding/json"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// approvalToken redeems an approval once. A sign-in gets the person's session; a host is added as the person who
// approved it, only now, so a host that never comes back for its answer leaves no row, and gets what its join needs.
func (s *server) approvalToken(w http.ResponseWriter, r *http.Request, a Approvals) {
	var in struct {
		DeviceCode string             `json:"device_code"`
		For        domain.ApprovalFor `json:"for"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || in.DeviceCode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Send the device_code as JSON."})
		return
	}
	d, session, err := a.ApprovalFinish(r.Context(), in.DeviceCode, in.For)
	ends := signInEnds
	if in.For == domain.ApprovalHost {
		ends = hostEnds
	}
	if err != nil || in.For != domain.ApprovalHost {
		writeFinished(w, r, err, ends, map[string]string{"token": session, "login": string(d.Person)})
		return
	}
	e, err := s.deps.Machines.Add(r.Context(), d.Person)
	writeFinished(w, r, err, hostEnds, map[string]any{"id": e.Machine.ID, "token": e.Token, "key": e.Key, "args": e.Args})
}
