package server

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

// upload attaches the request's body to a task or note: POST /api/uploads?task=<id>&name=<file name>.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	p := s.apiPrincipal(w, r)
	if p == nil {
		return
	}
	// One byte over the limit is enough to know it's too big.
	data, err := io.ReadAll(io.LimitReader(r.Body, core.MaxFileBytes+1))
	if err != nil {
		writeErr(w, 400, "the upload was cut short")
		return
	}
	q := r.URL.Query()
	out, err := s.Svc.AddAttachment(r.Context(), p, core.Upload{
		FileParent: core.FileParent{Task: q.Get("task"), Note: q.Get("note")}, Name: q.Get("name"), Data: data})
	if err != nil {
		writeCoreErr(w, err)
		return
	}
	writeJSON(w, 201, out)
}

// file serves an attachment. It's someone's upload on the workspace's own address, so nothing in it
// may run: only raster images show in the page, everything else downloads.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	p := s.anyPrincipal(w, r) // GetFile gives a guest only what their task shows
	if p == nil {
		return
	}
	f, err := s.Svc.GetFile(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeCoreErr(w, err)
		return
	}
	disposition := "attachment"
	if f.Inline() {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	// Other workspaces are on sibling addresses: they can't embed it with the viewer's cookies.
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// Asked for again each time, so losing access takes effect; an unchanged file costs a 304.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+f.ID+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.Data))
}
