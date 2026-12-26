package server

import (
	"io"
	"net/http"

	"github.com/joalavedra/handoff/internal/core"
)

// importFile reads the request's body as a file of tasks: POST /api/import?name=<file name>&project=<id or
// name>&visibility=<for a new project>. It only says what would be made, until apply=1.
func (s *Server) importFile(w http.ResponseWriter, r *http.Request) {
	p := s.humanPrincipal(w, r)
	if p == nil {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, core.MaxFileBytes))
	if err != nil {
		writeErr(w, 413, "the file is too large, or was cut short")
		return
	}
	q := r.URL.Query()
	out, err := s.Svc.Import(r.Context(), p, core.ImportIn{File: q.Get("name"), Data: data, Project: q.Get("project"), Visibility: q.Get("visibility"), Apply: q.Get("apply") == "1"})
	if err != nil {
		writeCoreErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}
