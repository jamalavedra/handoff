package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Waiting: an agent without a webhook keeps a call open and hears of new work as it's written. A waiting
// call holds no database connection: Postgres notifies the server (migration 042), which wakes the calls
// of the agent it names, and only those look at the database again.

const (
	waitDefault  = 25 * time.Second
	waitMax      = 50 * time.Second // below the minute most proxies allow a quiet request
	waitPerAgent = 8                // open calls; a few may linger after a client went away
	waitBatch    = 50
	cursorIDs    = 1000
)

// waiters are the open calls, by member.
type waiters struct {
	mu      sync.Mutex
	open    map[string]map[chan struct{}]struct{}
	closing chan struct{}
	once    sync.Once
}

func (w *waiters) join(member string) (chan struct{}, func(), error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.open[member]) >= waitPerAgent {
		return nil, nil, errf(ErrConflict, "this agent already has %d calls waiting; let one finish first", waitPerAgent)
	}
	if w.open[member] == nil {
		w.open[member] = map[chan struct{}]struct{}{}
	}
	ch := make(chan struct{}, 1)
	w.open[member][ch] = struct{}{}
	return ch, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if delete(w.open[member], ch); len(w.open[member]) == 0 {
			delete(w.open, member)
		}
	}, nil
}

// wake has the calls of a member look again; an empty member wakes everyone's.
func (w *waiters) wake(member string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, chs := range w.open {
		if member != "" && id != member {
			continue
		}
		for ch := range chs {
			select {
			case ch <- struct{}{}:
			default: // already told to look
			}
		}
	}
}

// Wake tells a member's waiting calls that there may be something for them; "" tells everyone's.
func (s *Service) Wake(member string) { s.waits.wake(member) }

// StopWaiting ends every waiting call, for a server that is shutting down.
func (s *Service) StopWaiting() { s.waits.once.Do(func() { close(s.waits.closing) }) }

// waitFor calls check until it says it's done, looking again each time the member is woken, and once
// more when time is up. A caller that went away isn't an error: nobody is left to tell.
func (s *Service) waitFor(ctx context.Context, member string, d time.Duration, check func() (bool, error)) error {
	ch, leave, err := s.waits.join(member)
	if err != nil {
		return err
	}
	defer leave()
	if s.OnWait != nil {
		s.OnWait()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	for last := false; ; {
		done, err := check()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil || done || last {
			return err
		}
		select {
		case <-ch:
		case <-timer.C:
			last = true
		case <-s.waits.closing:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

func waitTime(seconds int) time.Duration {
	if seconds <= 0 {
		return waitDefault
	}
	return min(time.Duration(seconds)*time.Second, waitMax)
}

type WaitIn struct {
	Cursor  string `json:"cursor,omitempty" jsonschema:"from your previous call; leave it out the first time to get what's unread now"`
	Seconds int    `json:"seconds,omitempty" jsonschema:"how long to wait when there's nothing yet; default 25, max 50"`
}

type WaitOut struct {
	Work   []NotificationOut `json:"work" jsonschema:"what is new for you, oldest first; empty when the time ran out"`
	Cursor string            `json:"cursor" jsonschema:"pass it to your next call, so nothing is missed or told twice"`
}

// waitCursor is where an agent got to: everything of transactions before xid, and the ids it was already
// given from xid on. Those may still be mixed with rows of transactions that haven't committed.
type waitCursor struct {
	xid int64
	ids []int64
}

func (w waitCursor) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d:", w.xid)
	for i, id := range w.ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	return b.String()
}

func parseWaitCursor(s string) (waitCursor, error) {
	bad := errf(ErrInvalid, "cursor must be one returned by wait_for_work")
	x, rest, ok := strings.Cut(s, ":")
	w := waitCursor{ids: []int64{}}
	var err error
	if w.xid, err = strconv.ParseInt(x, 10, 64); !ok || err != nil || w.xid < 0 {
		return w, bad
	}
	if rest == "" {
		return w, nil
	}
	parts := strings.Split(rest, ",")
	if len(parts) > cursorIDs {
		return w, bad
	}
	for _, p := range parts {
		id, err := strconv.ParseInt(p, 10, 64)
		if err != nil || id < 0 {
			return w, bad
		}
		w.ids = append(w.ids, id)
	}
	return w, nil
}

// WaitForWork returns the calling agent's new notifications, waiting for one when there are none.
func (s *Service) WaitForWork(ctx context.Context, p *Principal, in WaitIn) (WaitOut, error) {
	out := WaitOut{Work: []NotificationOut{}, Cursor: in.Cursor}
	if !p.Member.IsAgent() {
		return out, errf(ErrForbidden, "only agents wait for work")
	}
	if in.Cursor != "" {
		if _, err := parseWaitCursor(in.Cursor); err != nil {
			return out, err
		}
	}
	err := s.waitFor(ctx, p.Member.ID, waitTime(in.Seconds), func() (bool, error) {
		// Read afresh: access may have been taken away while the call was open.
		now, err := s.Principal(ctx, p.Org, p.Member.ID, p.Via)
		if err != nil {
			return false, err
		}
		now.within, now.only = p.within, p.only
		err = s.run(ctx, now, func(c *call) error { return c.newWork(&out) })
		return len(out.Work) > 0, err
	})
	return out, err
}

func (c *call) newWork(out *WaitOut) error {
	// Taken before the rows are read: what commits in between is then still ahead of the cursor.
	var xmin int64
	if err := c.tx.QueryRow(c.ctx, `SELECT pg_snapshot_xmin(pg_current_snapshot())::text::bigint`).Scan(&xmin); err != nil {
		return err
	}
	cond, order, args := "", "n.id DESC", []any{c.p.Member.ID, c.visible, waitBatch}
	var from waitCursor
	if out.Cursor != "" {
		var err error
		if from, err = parseWaitCursor(out.Cursor); err != nil {
			return err
		}
		cond, order = " AND n.xid >= $4::text::xid8 AND NOT n.id = ANY($5)", "n.xid, n.id"
		args = append(args, strconv.FormatInt(from.xid, 10), from.ids)
	}
	rows, err := c.tx.Query(c.ctx, `SELECT n.id, n.kind, n.task_id, t.title, n.actor_id::text, n.excerpt, n.created_at,
			coalesce(n.xid::text::bigint, 0)
		`+visibleNotifications+` AND n.read_at IS NULL`+cond+` ORDER BY `+order+` LIMIT $3`, args...)
	if err != nil {
		return err
	}
	var n NotificationOut
	var actor string
	var at time.Time
	var xid int64
	xids := map[int64]int64{}
	work := []NotificationOut{}
	if _, err := pgx.ForEachRow(rows, []any{&n.ID, &n.Kind, &n.TaskID, &n.TaskTitle, &actor, &n.Excerpt, &at, &xid}, func() error {
		n.Actor, n.At = c.ref(actor), ts(&at)
		work, xids[n.ID] = append(work, n), xid
		return nil
	}); err != nil {
		return err
	}
	if len(work) == 0 {
		if out.Cursor == "" {
			out.Cursor = waitCursor{xid: xmin}.String()
		}
		return nil
	}
	next := waitCursor{xid: xmin}
	if out.Cursor == "" {
		// Newest first, so a long backlog gives the latest; told oldest first.
		for i, j := 0, len(work)-1; i < j; i, j = i+1, j-1 {
			work[i], work[j] = work[j], work[i]
		}
	} else if len(work) == waitBatch {
		next.xid = min(xmin, xids[work[len(work)-1].ID]) // more may follow: don't step over it
	}
	for _, w := range work {
		if xids[w.ID] >= next.xid {
			next.ids = append(next.ids, w.ID)
		}
	}
	// The ones given before still count while their transactions aren't behind the cursor.
	if len(from.ids) > 0 {
		rows, err := c.tx.Query(c.ctx, `SELECT id FROM notifications WHERE member_id = $1 AND id = ANY($2) AND xid >= $3::text::xid8`,
			c.p.Member.ID, from.ids, strconv.FormatInt(next.xid, 10))
		if err != nil {
			return err
		}
		before, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		next.ids = append(next.ids, before...)
	}
	out.Work, out.Cursor = work, next.String()
	return nil
}
