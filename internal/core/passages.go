package core

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// Comments about a passage of a task's text or a note. The passage is kept as it read when someone
// selected it, and matched to the text by its letters and digits alone, so markdown marks, list bullets
// and spacing make no difference.

const (
	passageChars = 500
	beforeChars  = 60
)

// PassageRef is the part of the text a comment is about.
type PassageRef struct {
	Text    string `json:"text"`
	Before  string `json:"before,omitempty" jsonschema:"the words just before it, to find the right place"`
	Changed bool   `json:"changed,omitempty" jsonschema:"the text doesn't say this any more"`
}

var (
	listMark  = regexp.MustCompile(`(?m)^[ \t>]*(?:[-*+]|\d+[.)])[ \t]+(?:\[[ xX]\][ \t]+)?`)
	fenceLine = regexp.MustCompile("(?m)^[ \t]*(?:```|~~~).*$")
)

// passageKey is what's compared: the letters and digits of markdown as it reads.
func passageKey(md string) string {
	md = fenceLine.ReplaceAllString(listMark.ReplaceAllString(md, ""), "")
	return lettersOnly(mdLink.ReplaceAllString(md, "$1"))
}

func lettersOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// newPassage checks a selection against the text it's from; nil when there is none.
func newPassage(text, passage, before string) (*PassageRef, error) {
	if strings.TrimSpace(passage) == "" {
		return nil, nil
	}
	p := &PassageRef{Text: strings.Join(strings.Fields(passage), " ")}
	if len([]rune(p.Text)) > passageChars {
		return nil, errf(ErrInvalid, "a passage can be at most %d characters", passageChars)
	}
	if r := []rune(strings.Join(strings.Fields(before), " ")); len(r) > 0 {
		p.Before = string(r[max(0, len(r)-beforeChars):])
	}
	if k := lettersOnly(p.Text); k == "" || !strings.Contains(passageKey(text), k) {
		return nil, errf(ErrInvalid, "the text doesn't say that (any more); select the passage again")
	}
	return p, nil
}

// readPassage is a stored passage, against the text as it is now.
func readPassage(text string, passage *string, before string) *PassageRef {
	if passage == nil {
		return nil
	}
	return &PassageRef{Text: *passage, Before: before, Changed: !strings.Contains(passageKey(text), lettersOnly(*passage))}
}

// columns is a passage as the database keeps it.
func (p *PassageRef) columns() (*string, string) {
	if p == nil {
		return nil, ""
	}
	return &p.Text, p.Before
}

// ---- comments on notes ----

type NoteCommentOut struct {
	ID        string      `json:"id"`
	Author    *MemberRef  `json:"author"`
	Body      string      `json:"body"`
	Passage   *PassageRef `json:"passage,omitempty" jsonschema:"the part of the note it's about"`
	CreatedAt string      `json:"created_at"`
}

func (c *call) noteComments(r *noteRow) ([]NoteCommentOut, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT id::text, author_id::text, body, passage, passage_before, created_at FROM note_comments WHERE note_id = $1 ORDER BY created_at, id`, r.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (NoteCommentOut, error) {
		var o NoteCommentOut
		var author, before string
		var passage *string
		var at time.Time
		err := row.Scan(&o.ID, &author, &o.Body, &passage, &before, &at)
		o.Author, o.Passage, o.CreatedAt = c.ref(author), readPassage(r.Body, passage, before), ts(&at)
		return o, err
	})
}

type CommentNoteIn struct {
	Note    string `json:"note" jsonschema:"note id"`
	Body    string `json:"body"`
	Passage string `json:"passage,omitempty" jsonschema:"the part of the note it's about, as it reads"`
	Before  string `json:"before,omitempty" jsonschema:"a few words just before the passage"`
}

// CommentNote adds a comment to a note. People mentioned in it who can see the note are told; an agent
// works in tasks' chats, not here.
func (s *Service) CommentNote(ctx context.Context, p *Principal, in CommentNoteIn) (NoteDetailOut, error) {
	err := s.run(ctx, p, func(c *call) error {
		if err := p.require(ActUpdate); err != nil {
			return err
		}
		r, err := c.getNote(in.Note, false, false)
		if err != nil {
			return err
		}
		body, err := cleanComment(in.Body)
		if err != nil {
			return err
		}
		about, err := newPassage(r.Body, in.Passage, in.Before)
		if err != nil {
			return err
		}
		passage, before := about.columns()
		if _, err := c.tx.Exec(c.ctx, `INSERT INTO note_comments (org_id, note_id, author_id, body, passage, passage_before) VALUES ($1, $2, $3, $4, $5, $6)`,
			p.Org.ID, r.ID, p.Member.ID, body, passage, before); err != nil {
			return err
		}
		for _, m := range c.mentioned(body) {
			if m.IsAgent() || m.Role == roleGuest || m.ID == p.Member.ID || !seesProject(c.projects[r.ProjectID], m, m) {
				continue
			}
			if err := c.notifyNote(m, r.ID, body); err != nil {
				return err
			}
		}
		return c.noteEvent(r, "note_commented", nil)
	})
	if err != nil {
		return NoteDetailOut{}, err
	}
	return s.GetNote(ctx, p, NoteIDIn{ID: in.Note})
}

// DeleteNoteComment takes a comment off a note, with the notifications that quote it: its author can,
// and so can an admin.
func (s *Service) DeleteNoteComment(ctx context.Context, p *Principal, in CommentIDIn) (NoteDetailOut, error) {
	var note string
	err := s.run(ctx, p, func(c *call) error {
		if err := p.require(ActUpdate); err != nil {
			return err
		}
		var author string
		var at time.Time
		err := c.tx.QueryRow(c.ctx, `SELECT note_id, author_id::text, created_at FROM note_comments WHERE id::text = $1 FOR UPDATE`, strings.TrimSpace(in.Comment)).Scan(&note, &author, &at)
		var r *noteRow
		if err == nil {
			r, err = c.getNote(note, false, false)
		}
		if errors.Is(err, pgx.ErrNoRows) || IsCode(err, ErrNotFound) {
			return errf(ErrNotFound, "no comment %q", in.Comment)
		}
		if err != nil {
			return err
		}
		if author != p.Member.ID && !p.IsAdmin() {
			return errf(ErrForbidden, "only its author or an admin can delete a comment")
		}
		if _, err := c.tx.Exec(c.ctx, `DELETE FROM note_comments WHERE id::text = $1`, strings.TrimSpace(in.Comment)); err != nil {
			return err
		}
		// Written in one transaction, so they share their time.
		if _, err := c.tx.Exec(c.ctx, `DELETE FROM notifications WHERE note_id = $1 AND actor_id = $2 AND created_at = $3`, note, author, at); err != nil {
			return err
		}
		return c.noteEvent(r, "note_comment_deleted", nil)
	})
	if err != nil {
		return NoteDetailOut{}, err
	}
	return s.GetNote(ctx, p, NoteIDIn{ID: note})
}
