// Package pdftext reads the text of a PDF nobody vouches for. The parser runs in a child process of this
// same binary: a file made to loop or to unpack into gigabytes costs a killed child, not the server, and
// the child has neither the server's environment (its secrets) nor its database.
package pdftext

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
)

const (
	childEnv  = "HANDOFF_PDF_CHILD"
	timeLimit = 10 * time.Second
	memLimit  = 512 << 20
)

// Exit codes of the child.
const (
	exitUnreadable = 3
	exitMemory     = 4
	exitLocked     = 5
)

var (
	ErrUnreadable = errors.New("it can't be read as a PDF")
	ErrTooComplex = errors.New("it takes too long or too much memory to read")
	ErrLocked     = errors.New("it's protected with a password")
)

// slots bounds how many files are read at once.
var slots = make(chan struct{}, 2)

// The child takes over before main (or a test's main) starts.
func init() {
	if os.Getenv(childEnv) == "1" {
		os.Exit(child(os.Stdin, os.Stdout))
	}
}

// Extract is the file's text, at most limit bytes of it, and whether there was more. A scan has none.
func Extract(ctx context.Context, data []byte, limit int) (string, bool, error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	kctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	cmd := exec.CommandContext(kctx, exe)
	cmd.Env = []string{childEnv + "=1"}
	cmd.Stdin = bytes.NewReader(data)
	out := &head{limit: limit + 1}
	cmd.Stdout = out
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	text, more := out.String(), out.Len() > limit
	if more {
		text = text[:limit]
	}
	text = strings.ToValidUTF8(text, "")
	var exit *exec.ExitError
	switch {
	case more: // enough was read; how the rest went doesn't matter
		return text, true, nil
	case ctx.Err() != nil:
		return "", false, ctx.Err()
	case kctx.Err() != nil:
		return "", false, ErrTooComplex
	case errors.As(err, &exit):
		switch exit.ExitCode() {
		case exitMemory:
			return "", false, ErrTooComplex
		case exitLocked:
			return "", false, ErrLocked
		}
		return "", false, ErrUnreadable
	}
	return text, false, err
}

// head keeps the first bytes written to it, then ends the writer.
type head struct {
	bytes.Buffer
	limit int
}

func (h *head) Write(p []byte) (int, error) {
	if room := h.limit - h.Len(); len(p) > room {
		h.Buffer.Write(p[:room])
		return room, io.ErrShortWrite
	}
	return h.Buffer.Write(p)
}

func child(in io.Reader, out io.Writer) (code int) {
	go func() {
		var m runtime.MemStats
		for {
			if runtime.ReadMemStats(&m); m.Sys-m.HeapReleased > memLimit {
				os.Exit(exitMemory)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	defer func() {
		if recover() != nil {
			code = exitUnreadable
		}
	}()
	data, err := io.ReadAll(in)
	if err != nil {
		return exitUnreadable
	}
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if errors.Is(err, pdf.ErrInvalidPassword) {
		return exitLocked
	}
	if err != nil {
		return exitUnreadable
	}
	read := false
	for i := 1; i <= r.NumPage(); i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		// A page that can't be read doesn't take the others with it.
		text, err := p.GetPlainText(nil)
		if err != nil {
			continue
		}
		read = true
		if _, err := io.WriteString(out, strings.TrimSpace(text)+"\n\n"); err != nil {
			return 0
		}
	}
	if !read {
		return exitUnreadable
	}
	return 0
}
