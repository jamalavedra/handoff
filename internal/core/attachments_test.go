package core_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
	"github.com/joalavedra/handoff/internal/testutil"
)

const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func (e *env) attach(p *core.Principal, on core.FileParent, name, data string) (core.AttachmentOut, error) {
	return e.s.AddAttachment(e.ctx, p, core.Upload{FileParent: on, Name: name, Data: []byte(data)})
}

func (e *env) mustAttach(t *testing.T, p *core.Principal, on core.FileParent, name, data string) core.AttachmentOut {
	t.Helper()
	a, err := e.attach(p, on, name, data)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (e *env) files(t *testing.T, p *core.Principal, on core.FileParent) []core.AttachmentOut {
	t.Helper()
	l, err := e.s.ListAttachments(e.ctx, p, on)
	if err != nil {
		t.Fatal(err)
	}
	return l.Attachments
}

// The stored type comes from the bytes: nothing a browser would run is ever stored as such.
func TestAttachmentTypes(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "types")
	on := core.FileParent{Task: e.create(t, admin, core.NewTask{Title: "Files"})[0].ID}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	for _, c := range []struct{ name, data, want string }{
		{"shot.png", png, "image/png"},
		{"photo.jpg", "\xFF\xD8\xFF\xE0\x00\x10JFIF\x00", "image/jpeg"},
		{"a.gif", "GIF89a\x01\x00", "image/gif"},
		{"a.webp", "RIFF\x24\x00\x00\x00WEBPVP8 ", "image/webp"},
		{"contract.pdf", "%PDF-1.7\n\x00\x01", "application/pdf"},
		{"deal.DOCX", "PK\x03\x04\x14\x00", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"old.xls", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1\x00", "application/vnd.ms-excel"},
		{"all.zip", "PK\x03\x04\x14\x00", "application/zip"},
		{"list.csv", "a,b\n1,2\n", "text/csv"},
		{"caf\xc3\xa9.csv", "caf\xe9,1\n", "text/csv"}, // Windows-1252, as spreadsheets still export
		{"notes.md", "# Hi", "text/markdown"},
		{"BMW.txt", "BMW and MINI", "text/plain"}, // starts like a bitmap
		// What it claims to be doesn't matter.
		{"logo.svg", svg, "text/plain"},
		{"logo.png", svg, "text/plain"},
		{"page.html", "<!doctype html><script>alert(1)</script>", "text/plain"},
		{"page.html", png, "image/png"},
		// Not on the list.
		{"tool.jar", "PK\x03\x04\x14\x00", ""},
		{"setup.exe", "MZ\x90\x00\x03", ""},
		{"setup.txt", "MZ\x90\x00\x03", ""},
		{"late.txt", strings.Repeat("a", 5000) + "\x00", ""},
		{"photo.heic", "\x00\x00\x00\x18ftypheic", ""},
		{"empty.txt", "", ""},
	} {
		a, err := e.attach(admin, on, c.name, c.data)
		if c.want == "" {
			if !core.IsCode(err, core.ErrInvalid) {
				t.Errorf("%s accepted: %+v %v", c.name, a, err)
			}
		} else if err != nil || a.ContentType != c.want || a.Name != c.name || a.Size != int64(len(c.data)) {
			t.Errorf("%s: %+v %v, want %s", c.name, a, err, c.want)
		}
	}
	for in, want := range map[string]string{
		"../../etc/passwd": "passwd", `C:\docs\plan.txt`: "plan.txt", "": "file", "..": "file", "a\r\nb\x00.txt": "ab.txt",
		"invoice\u202Etxt.exe": "invoicetxt.exe", strings.Repeat("é", 300) + ".txt": strings.Repeat("é", 196) + ".txt",
	} {
		if a, err := e.attach(admin, on, in, "x"); err != nil || a.Name != want {
			t.Errorf("name %q: %q %v, want %q", in, a.Name, err, want)
		}
	}
}

func TestAttachmentsFollowTheirTaskOrNote(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "files")
	bob, other := e.person(t, admin, "bob"), e.org(t, "otherfiles")
	if _, err := e.s.CreateProject(e.ctx, admin, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	task := e.create(t, admin, core.NewTask{Title: "Pay", Project: "Board"})[0]
	note, err := e.s.CreateNote(e.ctx, admin, core.CreateNoteIn{Project: "Board", Title: "Salaries"})
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []core.FileParent{{Task: task.ID}, {Note: note.Note.ID}} {
		a := e.mustAttach(t, admin, on, "pay.csv", "bob,1")
		if got := e.files(t, admin, on); len(got) != 1 || got[0].ID != a.ID || got[0].CreatedBy.ID != admin.Member.ID || !strings.HasSuffix(got[0].URL, "/api/files/"+a.ID) {
			t.Fatalf("list: %+v", got)
		}
		if f, err := e.s.GetFile(e.ctx, admin, a.ID); err != nil || string(f.Data) != "bob,1" {
			t.Fatalf("get: %q %v", f.Data, err)
		}
		// Whoever can't see the project, or is in another workspace, finds nothing.
		for _, p := range []*core.Principal{bob, other} {
			_, e1 := e.s.GetFile(e.ctx, p, a.ID)
			_, e2 := e.s.ReadAttachment(e.ctx, p, core.AttachmentIDIn{ID: a.ID})
			_, e3 := e.s.DeleteAttachment(e.ctx, p, core.AttachmentIDIn{ID: a.ID})
			_, e4 := e.s.ListAttachments(e.ctx, p, on)
			_, e5 := e.attach(p, on, "x.txt", "x")
			for i, err := range []error{e1, e2, e3, e4, e5} {
				if !core.IsCode(err, core.ErrNotFound) {
					t.Fatalf("%s, call %d: %v", p.Member.Name, i+1, err)
				}
			}
			if strings.Contains(e1.Error(), task.ID) || strings.Contains(e1.Error(), note.Note.ID) {
				t.Fatalf("the refusal names what it's on: %v", e1)
			}
		}
		// Trashed with it, and back with it.
		trash := func() error { _, err := e.s.Trash(e.ctx, admin, core.TrashIn{ID: task.ID}); return err }
		restore := func() error { _, err := e.s.Restore(e.ctx, admin, core.TaskIDIn{ID: task.ID}); return err }
		if on.Note != "" {
			trash = func() error { _, err := e.s.TrashNote(e.ctx, admin, core.NoteIDIn{ID: on.Note}); return err }
			restore = func() error { _, err := e.s.RestoreNote(e.ctx, admin, core.NoteIDIn{ID: on.Note}); return err }
		}
		if err := trash(); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.GetFile(e.ctx, admin, a.ID); !core.IsCode(err, core.ErrNotFound) {
			t.Fatalf("file of a trashed %+v: %v", on, err)
		}
		if _, err := e.attach(admin, on, "x.txt", "x"); !core.IsCode(err, core.ErrNotFound) {
			t.Fatalf("attached to the trash: %v", err)
		}
		if err := restore(); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.GetFile(e.ctx, admin, a.ID); err != nil {
			t.Fatalf("after restoring: %v", err)
		}
	}
	for _, on := range []core.FileParent{{}, {Task: task.ID, Note: note.Note.ID}} {
		if _, err := e.attach(admin, on, "x.txt", "x"); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("attached to %+v: %v", on, err)
		}
	}
	for _, id := range []string{"", "nope", "00000000-0000-0000-0000-000000000000"} {
		if _, err := e.s.GetFile(e.ctx, admin, id); !core.IsCode(err, core.ErrNotFound) {
			t.Fatalf("file %q: %v", id, err)
		}
	}
	// The table itself is closed without the workspace set.
	var n int
	if err := e.s.DB.Pool.QueryRow(e.ctx, `SELECT count(*) FROM attachments`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unscoped query saw %d files (%v)", n, err)
	}
}

func TestDeleteAttachment(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "unfile")
	bob, carol := e.person(t, admin, "bob"), e.person(t, admin, "carol")
	reader := e.agent(t, admin, "Reader", &core.Permissions{Projects: []string{"*"}, Actions: []string{core.ActRead}})
	on := core.FileParent{Task: e.create(t, admin, core.NewTask{Title: "Files"})[0].ID}
	if _, err := e.attach(reader, on, "x.txt", "x"); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("read-only agent attached: %v", err)
	}
	a, b := e.mustAttach(t, bob, on, "a.txt", "one"), e.mustAttach(t, bob, on, "b.txt", "two")
	del := func(p *core.Principal, id string) error {
		_, err := e.s.DeleteAttachment(e.ctx, p, core.AttachmentIDIn{ID: id})
		return err
	}
	for _, p := range []*core.Principal{carol, reader} {
		if err := del(p, a.ID); !core.IsCode(err, core.ErrForbidden) {
			t.Fatalf("%s deleted bob's file: %v", p.Member.Name, err)
		}
	}
	if err := del(bob, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := del(admin, b.ID); err != nil {
		t.Fatalf("admin: %v", err)
	}
	if err := del(bob, a.ID); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	if _, err := e.s.GetFile(e.ctx, bob, a.ID); !core.IsCode(err, core.ErrNotFound) || len(e.files(t, bob, on)) != 0 {
		t.Fatalf("still there: %v", err)
	}
	if ev := e.lastEvent(t, admin, on.Task, "file_added"); ev.Data["file"] == nil || ev.Actor.ID != bob.Member.ID {
		t.Fatalf("event: %+v", ev)
	}
	if ev := e.lastEvent(t, admin, on.Task, "file_removed"); ev.Data["file"] != "b.txt" || ev.Actor.ID != admin.Member.ID {
		t.Fatalf("event: %+v", ev)
	}
	// Its bytes are gone, not just hidden.
	var left int
	if err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT coalesce(sum(length(data)), 0) FROM attachments`).Scan(&left)
	}); err != nil || left != 0 {
		t.Fatalf("%d bytes left (%v)", left, err)
	}
}

func TestAttachmentLimits(t *testing.T) {
	e := setup(t)
	admin, other := e.org(t, "full"), e.org(t, "roomy")
	on := core.FileParent{Task: e.create(t, admin, core.NewTask{Title: "Files"})[0].ID}
	big := strings.Repeat("a", core.MaxFileBytes)
	if _, err := e.attach(admin, on, "big.txt", big+"a"); !core.IsCode(err, core.ErrTooLarge) {
		t.Fatalf("over the limit: %v", err)
	}
	a := e.mustAttach(t, admin, on, "big.txt", big)
	// Fill the workspace to 5 bytes short of its total.
	resize := func(left int) {
		t.Helper()
		if err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(e.ctx, `UPDATE attachments SET size = $2 WHERE id = $1::uuid`, a.ID, 1<<30-left)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	resize(5)
	if _, err := e.attach(admin, on, "x.txt", "123456"); !core.IsCode(err, core.ErrTooLarge) {
		t.Fatalf("past the workspace's total: %v", err)
	}
	e.mustAttach(t, admin, on, "x.txt", "12345")
	// Another workspace has its own; deleting makes room.
	e.mustAttach(t, other, core.FileParent{Task: e.create(t, other, core.NewTask{Title: "Files"})[0].ID}, "x.txt", "123456")
	if _, err := e.s.DeleteAttachment(e.ctx, admin, core.AttachmentIDIn{ID: a.ID}); err != nil {
		t.Fatal(err)
	}
	e.mustAttach(t, admin, on, "y.txt", "123456")
}

func TestAgentReadsAttachments(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "readfiles")
	bot := e.agent(t, admin, "Acme Bot", nil)
	on := core.FileParent{Task: e.create(t, admin, core.NewTask{Title: "Summarise the contract"})[0].ID}
	read := func(id string) (core.ReadAttachmentOut, error) {
		return e.s.ReadAttachment(e.ctx, bot, core.AttachmentIDIn{ID: id})
	}
	e.mustAttach(t, admin, on, "contract.md", "# Terms\n30 days")
	got := e.files(t, bot, on)
	if len(got) != 1 || got[0].Name != "contract.md" {
		t.Fatalf("list: %+v", got)
	}
	if r, err := read(got[0].ID); err != nil || r.Text != "# Terms\n30 days" || r.Truncated || r.Attachment.ID != got[0].ID {
		t.Fatalf("read: %+v %v", r, err)
	}
	// A long one comes back as its start, never ending in half a character.
	long := e.mustAttach(t, admin, on, "long.txt", "a"+strings.Repeat("é", 60000))
	if r, err := read(long.ID); err != nil || !r.Truncated || r.Text != "a"+strings.Repeat("é", 49999) {
		t.Fatalf("long: %d bytes, truncated %v, %v", len(r.Text), r.Truncated, err)
	}
	for name, data := range map[string]string{"shot.png": png, "c.pdf": "%PDF-1.7", "utf16.txt": "\xFF\xFEh\x00i\x00"} {
		if _, err := read(e.mustAttach(t, admin, on, name, data).ID); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("%s read as text: %v", name, err)
		}
	}
}

// A message that carries a file reads as the file's name wherever only its start shows.
func TestFileLinksInPreviews(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "fileping")
	bob := e.person(t, admin, "bob")
	task := e.create(t, admin, core.NewTask{Title: "Files"})[0]
	e.say(t, admin, core.CommentIn{ID: task.ID, Body: "@bob ![shot.png](/api/files/1) and [plan.pdf](/api/files/2), see [docs](https://example.com)"})
	if n := unread(t, e, bob); len(n.Notifications) != 1 || n.Notifications[0].Excerpt != "@bob shot.png and plan.pdf, see [docs](https://example.com)" {
		t.Fatalf("inbox: %+v", n)
	}
}

func TestReadPDF(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "pdfs")
	bob := e.person(t, admin, "Bob")
	e.project(t, admin, "Board", "private")
	on := core.FileParent{Task: e.create(t, admin, core.NewTask{Title: "Lease", Project: "Board"})[0].ID}
	page := func(s string) string { return "BT /F1 12 Tf 72 720 Td (" + s + ") Tj ET" }
	lease := e.mustAttach(t, admin, on, "lease.pdf", string(testutil.PDF(page("Notice period: 60 days"), page("Signed"))))
	out, err := e.s.ReadAttachment(e.ctx, admin, core.AttachmentIDIn{ID: lease.ID})
	if err != nil || out.Truncated || !strings.Contains(out.Text, "Notice period: 60 days") || !strings.Contains(out.Text, "Signed") {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := e.s.ReadAttachment(e.ctx, bob, core.AttachmentIDIn{ID: lease.ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("bob read a private project's PDF: %v", err)
	}
	long := e.mustAttach(t, admin, on, "long.pdf", string(testutil.PDF(page(strings.Repeat("word ", 30000)))))
	if out, err := e.s.ReadAttachment(e.ctx, admin, core.AttachmentIDIn{ID: long.ID}); err != nil || !out.Truncated || len(out.Text) > 100000 {
		t.Fatalf("long: %d bytes, truncated %v, %v", len(out.Text), out.Truncated, err)
	}
	for name, data := range map[string]string{"scan.pdf": string(testutil.PDF("")), "broken.pdf": "%PDF-1.7\nnope"} {
		f := e.mustAttach(t, admin, on, name, data)
		if _, err := e.s.ReadAttachment(e.ctx, admin, core.AttachmentIDIn{ID: f.ID}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
