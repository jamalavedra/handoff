package server

import (
	"fmt"
	"html"
	"net/http"
)

const plainPage = `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><title>Daily email</title>
<div style="font:16px system-ui;max-width:24rem;margin:20vh auto;padding:0 1rem;text-align:center">%s</div>`

// unsubscribePage asks for a click: mail scanners that open links only send GETs.
func (s *Server) unsubscribePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, plainPage, `<form method="post"><p>Stop the daily email from `+html.EscapeString(orgFrom(r).Name)+
		`?</p><button style="font:inherit;padding:.6rem 1.4rem">Stop it</button></form>`)
}

// unsubscribe is that click, or a mail app's own unsubscribe button.
func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := s.Svc.StopDigest(r.Context(), orgFrom(r), q.Get("m"), q.Get("s")); err != nil {
		writeCoreErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, plainPage, "<p>Done: you won't get the daily email any more. You can turn it on again in Settings.</p>")
}
