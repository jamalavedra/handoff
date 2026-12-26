package core

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"

	"golang.org/x/text/encoding/htmlindex"
)

const (
	mailBodyChars = 20000
	maxMailFiles  = 20
	maxMailParts  = 200
	maxMailDepth  = 10
)

type mailFile struct {
	name string
	data []byte
}

// inMail is what a task takes from a message.
type inMail struct {
	key          []byte // what tells it from other messages
	from         string // the one author's address, in lower case
	to           []string
	subject      string
	forged       bool // the receiving server says the sender's domain disowns it
	plain, html_ strings.Builder
	files        []mailFile
	parts        int
}

var mailWords = mime.WordDecoder{CharsetReader: charsetReader}

func charsetReader(charset string, r io.Reader) (io.Reader, error) {
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return nil, err
	}
	return enc.NewDecoder().Reader(r), nil
}

func decodeHeader(s string) string {
	d, err := mailWords.DecodeHeader(s)
	if err != nil {
		d = s
	}
	return cleanText(d)
}

// cleanText drops what a text column can't hold.
func cleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}

func readMail(raw []byte) (*inMail, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	m := &inMail{subject: decodeHeader(msg.Header.Get("Subject"))}
	parser := mail.AddressParser{WordDecoder: &mailWords}
	from, err := parser.ParseList(msg.Header.Get("From"))
	if err != nil || len(from) != 1 || len(msg.Header["From"]) != 1 {
		return nil, errors.New("no single sender")
	}
	m.from = strings.ToLower(from[0].Address)
	for _, h := range []string{"Delivered-To", "X-Original-To", "Envelope-To", "X-Forwarded-To", "To", "Cc"} {
		for _, v := range msg.Header[textproto.CanonicalMIMEHeaderKey(h)] {
			as, _ := parser.ParseList(v)
			for _, a := range as {
				m.to = append(m.to, a.Address)
			}
		}
	}
	// The receiving server puts its verdict on top; ones below came with the message.
	if ar := msg.Header["Authentication-Results"]; len(ar) > 0 {
		m.forged = strings.Contains(strings.ToLower(ar[0]), "dmarc=fail")
	}
	sum := sha256.Sum256([]byte(cmp.Or(strings.TrimSpace(msg.Header.Get("Message-Id")), string(raw))))
	m.key = sum[:]
	m.read(textproto.MIMEHeader(msg.Header), msg.Body, 0)
	return m, nil
}

// read collects a part's text and files. A broken part ends there: what came before it is kept.
func (m *inMail) read(h textproto.MIMEHeader, body io.Reader, depth int) {
	if m.parts++; m.parts > maxMailParts || depth > maxMailDepth {
		return
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil && kind == "" {
		kind = "text/plain"
	}
	if strings.HasPrefix(kind, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			p, err := mr.NextRawPart()
			if err != nil {
				return
			}
			m.read(p.Header, p, depth+1)
			if m.parts > maxMailParts {
				return
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	}
	if kind == "message/rfc822" { // forwarded as an attachment
		if msg, err := mail.ReadMessage(body); err == nil {
			for _, k := range []string{"From", "Date", "Subject"} {
				m.plain.WriteString(k + ": " + decodeHeader(msg.Header.Get(k)) + "\n")
			}
			m.plain.WriteString("\n")
			m.read(textproto.MIMEHeader(msg.Header), msg.Body, depth+1)
		}
		return
	}
	disposition, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	name := decodeHeader(cmp.Or(dparams["filename"], params["name"]))
	data, _ := io.ReadAll(body) // the message's own size bounds it
	if strings.HasPrefix(kind, "text/") && name == "" && disposition != "attachment" {
		if r, err := charsetReader(cmp.Or(params["charset"], "utf-8"), bytes.NewReader(data)); err == nil {
			if b, err := io.ReadAll(r); err == nil {
				data = b
			}
		}
		to := &m.plain
		if kind == "text/html" {
			to = &m.html_
		}
		to.WriteString(cleanText(string(data)) + "\n")
		return
	}
	if name == "" {
		name = "file"
		if exts, _ := mime.ExtensionsByType(kind); len(exts) > 0 {
			name += exts[0]
		}
	}
	m.files = append(m.files, mailFile{cleanFileName(name), data})
}

var (
	htmlHidden = regexp.MustCompile(`(?is)<(script|style|head|title)\b.*?</(script|style|head|title)\s*>|<!--.*?-->`)
	htmlBreak  = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|tr|li|h[1-6]|blockquote|table)\s*>`)
	blankLines = regexp.MustCompile(`\n\s*\n\s*\n+`)
)

func (m *inMail) text() string {
	t := m.plain.String()
	if strings.TrimSpace(t) == "" {
		t = strings.Join(strings.Fields(htmlHidden.ReplaceAllString(m.html_.String(), " ")), " ")
		t = html.UnescapeString(htmlTag.ReplaceAllString(htmlBreak.ReplaceAllString(t, "\n"), ""))
	}
	t = strings.ReplaceAll(cleanText(t), "\r\n", "\n")
	return strings.TrimSpace(blankLines.ReplaceAllString(t, "\n\n"))
}
