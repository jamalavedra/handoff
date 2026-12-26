package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

const maxMailBytes = 40 << 20 // 25 MB, what providers take, with room for how it's encoded in a form

// mailSlots bounds the memory that callers who haven't proved who they are can hold.
var mailSlots = make(chan struct{}, 4)

// mailInbound takes one raw message from the server's mail provider: as the body, signed like our own
// webhooks, or as Mailgun's raw-message form, signed its way. Providers send again on anything but 200 and
// 406, so 406 is a message that will never be accepted.
func (s *Server) mailInbound(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.MailDomain == "" || s.Cfg.MailSecret == "" {
		writeErr(w, 404, "this server doesn't receive mail")
		return
	}
	select {
	case mailSlots <- struct{}{}:
		defer func() { <-mailSlots }()
	default:
		writeErr(w, 503, "busy; send it again")
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, maxMailBytes)
	var raw []byte
	var to string
	var signed bool
	switch kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind {
	case "application/x-www-form-urlencoded", "multipart/form-data":
		raw, to = []byte(r.PostFormValue("body-mime")), r.PostFormValue("recipient")
		t, token := r.PostFormValue("timestamp"), r.PostFormValue("token")
		// It sends again for eight hours.
		signed = s.mailSigned(t, []byte(t+token), r.PostFormValue("signature"), 12*time.Hour)
	default:
		var err error
		if raw, err = io.ReadAll(r.Body); err != nil {
			writeErr(w, 413, "too large, or cut short")
			return
		}
		t, sig, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("X-Handoff-Signature"), "t="), ",v1=")
		signed = s.mailSigned(t, append([]byte(t+"."), raw...), sig, 5*time.Minute)
	}
	if !signed {
		writeErr(w, 401, "bad signature")
		return
	}
	task, err := s.Svc.ReceiveMail(r.Context(), raw, to)
	if core.IsCode(err, core.ErrForbidden) || core.IsCode(err, core.ErrInvalid) {
		writeErr(w, 406, "not accepted")
		return
	}
	if err != nil {
		slog.Error("mail in", "err", err)
		writeErr(w, 500, "internal error")
		return
	}
	writeJSON(w, 200, map[string]string{"task": task})
}

// mailSigned checks an HMAC-SHA256 made with the mail secret, no older than the given age.
func (s *Server) mailSigned(at string, msg []byte, sig string, age time.Duration) bool {
	sec, err := strconv.ParseInt(at, 10, 64)
	if d := time.Since(time.Unix(sec, 0)); err != nil || d > age || d < -5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.Cfg.MailSecret))
	mac.Write(msg)
	got, err := hex.DecodeString(sig)
	return err == nil && hmac.Equal(got, mac.Sum(nil))
}
