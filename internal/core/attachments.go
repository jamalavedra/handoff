package core

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/joalavedra/handoff/internal/pdftext"
)

// Attachments are files on a task or a note. Whoever sees the task or note sees its files, and they
// go to the trash with it. Uploads and downloads are raw HTTP routes (server/files.go).

const (
	// MaxFileBytes is the most one file can hold.
	MaxFileBytes      = 10 << 20
	maxWorkspaceBytes = 1 << 30
	fileNameChars     = 200
	readTextBytes     = 100000
)

type AttachmentOut struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	ContentType string     `json:"content_type"`
	Size        int64      `json:"size" jsonschema:"bytes"`
	CreatedBy   *MemberRef `json:"created_by"`
	CreatedAt   string     `json:"created_at"`
	URL         string     `json:"url" jsonschema:"where to download it, with the same credentials"`
}

type attachmentRow struct {
	id, taskID, noteID, name, contentType, createdBy string
	size                                             int64
	createdAt                                        time.Time
}

const attachmentSelect = `SELECT id::text, coalesce(task_id, ''), coalesce(note_id, ''), name, content_type, size, created_by::text, created_at
	FROM attachments WHERE deleted_at IS NULL AND `

func scanAttachment(r pgx.Row) (attachmentRow, error) {
	var a attachmentRow
	return a, r.Scan(&a.id, &a.taskID, &a.noteID, &a.name, &a.contentType, &a.size, &a.createdBy, &a.createdAt)
}

func (c *call) attachmentOut(a attachmentRow) AttachmentOut {
	return AttachmentOut{ID: a.id, Name: a.name, ContentType: a.contentType, Size: a.size, CreatedBy: c.ref(a.createdBy),
		CreatedAt: ts(&a.createdAt), URL: c.s.Cfg.OrgURL(c.p.Org.Slug) + "/api/files/" + a.id}
}

// FileParent is the task or the note a file is attached to.
type FileParent struct {
	Task string `json:"task,omitempty" jsonschema:"task id"`
	Note string `json:"note,omitempty" jsonschema:"or a note id"`
}

// fileParent checks the caller can see the parent, live, and returns its note when it is one.
func (c *call) fileParent(in FileParent) (FileParent, *noteRow, error) {
	if (strings.TrimSpace(in.Task) == "") == (strings.TrimSpace(in.Note) == "") {
		return in, nil, errf(ErrInvalid, "say which task or which note, one of them")
	}
	if in.Note != "" {
		n, err := c.getNote(in.Note, false, false)
		if err != nil {
			return in, nil, err
		}
		return FileParent{Note: n.ID}, n, nil
	}
	t, err := c.getTask(in.Task, false, false)
	if err != nil {
		return in, nil, err
	}
	return FileParent{Task: t.ID}, nil, nil
}

// getAttachment finds a file on a live task or note the caller can see.
func (c *call) getAttachment(id string) (attachmentRow, *noteRow, error) {
	missing := errf(ErrNotFound, "no file %q (or you can't see it)", id)
	var uid pgtype.UUID
	if uid.Scan(strings.TrimSpace(id)) != nil {
		return attachmentRow{}, nil, missing
	}
	a, err := scanAttachment(c.tx.QueryRow(c.ctx, attachmentSelect+`id = $1`, uid))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = missing
		}
		return a, nil, err
	}
	_, note, err := c.fileParent(FileParent{Task: a.taskID, Note: a.noteID})
	if IsCode(err, ErrNotFound) {
		err = missing
	}
	return a, note, err
}

// fileEvent records a file coming or going in the history of what it's attached to.
func (c *call) fileEvent(taskID string, note *noteRow, kind, id, name string) error {
	data := map[string]any{"attachment_id": id, "file": name}
	if note != nil {
		return c.noteEvent(note, kind, data)
	}
	return c.event(taskID, kind, data)
}

// Upload is a file to attach.
type Upload struct {
	FileParent
	Name string
	Data []byte
}

func (s *Service) AddAttachment(ctx context.Context, p *Principal, in Upload) (AttachmentOut, error) {
	var out AttachmentOut
	if p.IsGuest() {
		return out, ErrGuest
	}
	if len(in.Data) > MaxFileBytes {
		return out, errf(ErrTooLarge, "files can be at most %d MB", MaxFileBytes>>20)
	}
	if len(in.Data) == 0 {
		return out, errf(ErrInvalid, "the file is empty")
	}
	name := cleanFileName(in.Name)
	kind := fileType(name, in.Data)
	if kind == "" {
		return out, errf(ErrInvalid, "%s can't be attached: use an image (PNG, JPEG, GIF, WebP), a PDF, an office file, text, CSV or a zip", name)
	}
	err := s.run(ctx, p, func(c *call) error {
		if err := p.require(ActUpdate); err != nil {
			return err
		}
		parent, note, err := c.fileParent(in.FileParent)
		if err != nil {
			return err
		}
		out, err = c.addAttachment(parent, note, name, kind, in.Data)
		return err
	})
	return out, err
}

// addAttachment stores a file whose name and kind were checked, if the workspace has room.
func (c *call) addAttachment(parent FileParent, note *noteRow, name, kind string, data []byte) (AttachmentOut, error) {
	var out AttachmentOut
	// Uploads to a workspace take turns, so together they can't pass its total.
	if _, err := c.tx.Exec(c.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('attachments:' || $1, 0))`, c.p.Org.ID); err != nil {
		return out, err
	}
	var used int64
	if err := c.tx.QueryRow(c.ctx, `SELECT coalesce(sum(size), 0)::bigint FROM attachments WHERE org_id = $1 AND deleted_at IS NULL`, c.p.Org.ID).Scan(&used); err != nil {
		return out, err
	}
	if used+int64(len(data)) > maxWorkspaceBytes {
		return out, errf(ErrTooLarge, "this workspace's files have reached their %d MB; delete some to make room", maxWorkspaceBytes>>20)
	}
	a := attachmentRow{name: name, contentType: kind, size: int64(len(data)), createdBy: c.p.Member.ID}
	if err := c.tx.QueryRow(c.ctx, `INSERT INTO attachments (org_id, task_id, note_id, name, content_type, size, data, created_by)
		VALUES ($1, nullif($2, ''), nullif($3, ''), $4, $5, $6, $7, $8) RETURNING id::text, created_at`,
		c.p.Org.ID, parent.Task, parent.Note, name, kind, a.size, data, c.p.Member.ID).Scan(&a.id, &a.createdAt); err != nil {
		return out, err
	}
	return c.attachmentOut(a), c.fileEvent(parent.Task, note, "file_added", a.id, name)
}

// File is an attachment with its bytes.
type File struct {
	AttachmentOut
	Data []byte
}

// Inline reports whether a browser may show the file in the page. Only raster images: anything that
// can carry a script (SVG, HTML, PDF) would run on the workspace's own address.
func (f File) Inline() bool { return strings.HasPrefix(f.ContentType, "image/") }

// GetFile is a file with its bytes. A guest gets only the ones the shared task shows them, in its text
// or in a message from the workspace: the rest of its files weren't given to them.
func (s *Service) GetFile(ctx context.Context, p *Principal, id string) (File, error) {
	var out File
	err := s.runShared(ctx, p, func(c *call) error {
		a, _, err := c.getAttachment(id)
		if err != nil {
			return err
		}
		if p.IsGuest() {
			var shown bool
			if err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM tasks WHERE id = $1 AND strpos(body, $2) > 0)
				OR EXISTS (SELECT 1 FROM comments c JOIN members m ON m.org_id = c.org_id AND m.id = c.author_id
					WHERE c.task_id = $1 AND c.deleted_at IS NULL AND m.role <> 'guest' AND strpos(c.body, $2) > 0)`,
				a.taskID, "/api/files/"+a.id).Scan(&shown); err != nil {
				return err
			}
			if !shown {
				return errf(ErrNotFound, "no file %q (or you can't see it)", id)
			}
		}
		out.AttachmentOut = c.attachmentOut(a)
		return c.tx.QueryRow(c.ctx, `SELECT data FROM attachments WHERE id = $1::uuid`, a.id).Scan(&out.Data)
	})
	return out, err
}

type AttachmentsOut struct {
	Attachments []AttachmentOut `json:"attachments" jsonschema:"oldest first"`
}

func (s *Service) ListAttachments(ctx context.Context, p *Principal, in FileParent) (AttachmentsOut, error) {
	out := AttachmentsOut{Attachments: []AttachmentOut{}}
	err := s.run(ctx, p, func(c *call) error {
		parent, _, err := c.fileParent(in)
		if err != nil {
			return err
		}
		where, id := "task_id = $1", parent.Task
		if parent.Note != "" {
			where, id = "note_id = $1", parent.Note
		}
		rows, err := c.tx.Query(c.ctx, attachmentSelect+where+` ORDER BY created_at, id`, id)
		if err != nil {
			return err
		}
		as, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (attachmentRow, error) { return scanAttachment(r) })
		for _, a := range as {
			out.Attachments = append(out.Attachments, c.attachmentOut(a))
		}
		return err
	})
	return out, err
}

type AttachmentIDIn struct {
	ID string `json:"id" jsonschema:"attachment id, from list_attachments"`
}

type ReadAttachmentOut struct {
	Attachment AttachmentOut `json:"attachment"`
	Text       string        `json:"text"`
	Truncated  bool          `json:"truncated,omitempty" jsonschema:"only the start of a long file is returned; the rest is at its url"`
}

func (s *Service) ReadAttachment(ctx context.Context, p *Principal, in AttachmentIDIn) (ReadAttachmentOut, error) {
	var out ReadAttachmentOut
	if p.IsGuest() {
		return out, ErrGuest
	}
	f, err := s.GetFile(ctx, p, in.ID)
	if err != nil {
		return out, err
	}
	if f.ContentType == "application/pdf" {
		text, more, err := pdftext.Extract(ctx, f.Data, readTextBytes)
		switch {
		case errors.Is(err, pdftext.ErrUnreadable), errors.Is(err, pdftext.ErrLocked), errors.Is(err, pdftext.ErrTooComplex):
			return out, errf(ErrInvalid, "%s can't be read here: %s", f.Name, err)
		case err != nil:
			return out, err
		case strings.TrimSpace(text) == "":
			return out, errf(ErrInvalid, "%s has no text in it: it's probably a scan or pictures", f.Name)
		}
		return ReadAttachmentOut{Attachment: f.AttachmentOut, Text: strings.ReplaceAll(text, "\x00", ""), Truncated: more}, nil
	}
	// UTF-16 is text too, but not to whoever reads this.
	if !strings.HasPrefix(f.ContentType, "text/") || bytes.IndexByte(f.Data, 0) >= 0 {
		return out, errf(ErrInvalid, "%s isn't a text file or a PDF (%s), so it can't be read here", f.Name, f.ContentType)
	}
	out.Attachment = f.AttachmentOut
	out.Truncated = len(f.Data) > readTextBytes
	out.Text = strings.ToValidUTF8(string(f.Data[:min(len(f.Data), readTextBytes)]), "")
	return out, nil
}

type DeleteAttachmentOut struct {
	Deleted bool `json:"deleted"`
}

// DeleteAttachment removes a file for good: whoever attached it can, and so can an admin.
func (s *Service) DeleteAttachment(ctx context.Context, p *Principal, in AttachmentIDIn) (DeleteAttachmentOut, error) {
	err := s.run(ctx, p, func(c *call) error {
		if err := p.require(ActDelete); err != nil {
			return err
		}
		a, note, err := c.getAttachment(in.ID)
		if err != nil {
			return err
		}
		if a.createdBy != p.Member.ID && !p.IsAdmin() {
			return errf(ErrForbidden, "only the person who attached it or an admin can delete a file")
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE attachments SET deleted_at = now(), data = '' WHERE id = $1::uuid`, a.id); err != nil {
			return err
		}
		return c.fileEvent(a.taskID, note, "file_removed", a.id, a.name)
	})
	return DeleteAttachmentOut{Deleted: err == nil}, err
}

// cleanFileName keeps a name's last part, without characters that hide or reorder what it says.
func cleanFileName(s string) string {
	s = path.Base(strings.ReplaceAll(strings.ToValidUTF8(s, ""), `\`, "/"))
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
	if s == "" || s == "." || s == "/" || s == ".." {
		return "file"
	}
	if n := utf8.RuneCountInString(s); n > fileNameChars {
		r, ext := []rune(s), []rune(path.Ext(s))
		if len(ext) > 10 {
			ext = nil
		}
		s = string(r[:fileNameChars-len(ext)]) + string(ext)
	}
	return s
}

// What a zip or an old office file is, by its extension. Nothing else in those wrappers (a jar, an
// installer) can be attached.
var (
	zipTypes = map[string]string{
		".zip":  "application/zip",
		".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		".odt":  "application/vnd.oasis.opendocument.text",
		".ods":  "application/vnd.oasis.opendocument.spreadsheet",
		".odp":  "application/vnd.oasis.opendocument.presentation",
	}
	oleTypes  = map[string]string{".doc": "application/msword", ".xls": "application/vnd.ms-excel", ".ppt": "application/vnd.ms-powerpoint"}
	textTypes = map[string]string{".csv": "text/csv", ".md": "text/markdown"}
)

// fileType is the type a file is stored and served as, read from its bytes and never from what the
// uploader claims, or "" when it can't be attached. SVG and HTML are text here: a type a browser
// would run is never even stored.
func fileType(name string, data []byte) string {
	ext := strings.ToLower(path.Ext(name))
	switch sniffed := http.DetectContentType(data); {
	case sniffed == "image/png", sniffed == "image/jpeg", sniffed == "image/gif", sniffed == "image/webp", sniffed == "application/pdf":
		return sniffed
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return zipTypes[ext]
	case bytes.HasPrefix(data, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")):
		return oleTypes[ext]
	case !isText(data):
		return ""
	}
	if t := textTypes[ext]; t != "" {
		return t
	}
	return "text/plain"
}

// isText: no bytes that only binary files have, all the way through, unless it says it's UTF-16.
func isText(data []byte) bool {
	if bytes.HasPrefix(data, []byte("\xFF\xFE")) || bytes.HasPrefix(data, []byte("\xFE\xFF")) {
		return true
	}
	return bytes.IndexFunc(data, func(r rune) bool {
		return r < 0x20 && !strings.ContainsRune("\t\n\r\f\x1b", r)
	}) < 0
}

// fileLink is a link or an inline image in a message that points at an attached file.
var fileLink = regexp.MustCompile(`!?\[([^\]]*)\]\(/api/files/[^)]*\)`)

// shownFile is where a text links to or shows an attached file.
var shownFile = regexp.MustCompile(`/api/files/([0-9a-f-]{36})`)

// copyShownFiles gives a repeating task's next occurrence its own copy of the files its text shows, so they
// outlive the finished one. With no room left the text keeps pointing at the old ones.
// shortcut: each occurrence stores the bytes again; share them when a daily task with big pictures fills the workspace.
func (c *call) copyShownFiles(from *taskRow, to string) error {
	body := from.Body
	for _, m := range shownFile.FindAllStringSubmatch(from.Body, -1) {
		if !strings.Contains(body, m[0]) {
			continue // shown twice, copied once
		}
		var id string
		err := c.tx.QueryRow(c.ctx, `INSERT INTO attachments (org_id, task_id, name, content_type, size, data, created_by)
			SELECT org_id, $3, name, content_type, size, data, created_by FROM attachments a WHERE id = $1::uuid AND task_id = $2 AND deleted_at IS NULL
				AND size + (SELECT coalesce(sum(size), 0) FROM attachments WHERE deleted_at IS NULL) <= $4
			RETURNING id::text`, m[1], from.ID, to, maxWorkspaceBytes).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		body = strings.ReplaceAll(body, m[0], "/api/files/"+id)
	}
	if body == from.Body {
		return nil
	}
	_, err := c.tx.Exec(c.ctx, `UPDATE tasks SET body = $2 WHERE id = $1`, to, body)
	return err
}
