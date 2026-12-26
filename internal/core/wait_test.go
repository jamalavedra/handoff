package core_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

func titles(w core.WaitOut) []string {
	out := []string{}
	for _, n := range w.Work {
		out = append(out, n.TaskTitle)
	}
	return out
}

func (e *env) wait(t *testing.T, p *core.Principal, cursor string) core.WaitOut {
	t.Helper()
	out, err := e.s.WaitForWork(e.ctx, p, core.WaitIn{Cursor: cursor, Seconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWaitForWorkTellsEachOnce(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "acme")
	bot, other := e.agent(t, admin, "Bot", nil), e.agent(t, admin, "Other", nil)
	e.create(t, admin, core.NewTask{Title: "one", Assignee: "Bot"}, core.NewTask{Title: "not mine", Assignee: "Other"})
	first := e.wait(t, bot, "")
	if fmt.Sprint(titles(first)) != "[one]" {
		t.Fatalf("first: %v", titles(first))
	}
	if again := e.wait(t, bot, first.Cursor); len(again.Work) != 0 {
		t.Fatalf("told twice: %v", titles(again))
	}
	// More than one answer holds: each comes once, in order.
	tasks := []core.NewTask{}
	for i := range 50 {
		tasks = append(tasks, core.NewTask{Title: fmt.Sprintf("t%d", i), Assignee: "Bot"})
	}
	e.create(t, admin, tasks...)
	e.create(t, admin, core.NewTask{Title: "last", Assignee: "Bot"})
	seen, cursor := map[string]int{}, first.Cursor
	for range 3 {
		w := e.wait(t, bot, cursor)
		for _, x := range titles(w) {
			seen[x]++
		}
		cursor = w.Cursor
	}
	if len(seen) != 51 || seen["last"] != 1 || seen["t0"] != 1 {
		t.Fatalf("seen %d: %v", len(seen), seen)
	}
	for _, bad := range []string{"x", "1", "1:a", "-1:", ":"} {
		if _, err := e.s.WaitForWork(e.ctx, bot, core.WaitIn{Cursor: bad}); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("cursor %q: %v", bad, err)
		}
	}
	if _, err := e.s.WaitForWork(e.ctx, admin, core.WaitIn{}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("a person waited: %v", err)
	}
	_ = other
}

// A notification whose transaction commits after a later one's is still told.
func TestWaitForWorkSeesLateCommits(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "acme")
	bot := e.agent(t, admin, "Bot", nil)
	task := e.create(t, admin, core.NewTask{Title: "slow"})[0]
	start := e.wait(t, bot, "")
	inserted, commit, done := make(chan bool), make(chan bool), make(chan error)
	go func() {
		done <- e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(e.ctx, `INSERT INTO notifications (org_id, member_id, kind, task_id, actor_id) VALUES ($1, $2, 'mention', $3, $4)`,
				admin.Org.ID, bot.Member.ID, task.ID, admin.Member.ID)
			inserted <- true
			<-commit
			return err
		})
	}()
	<-inserted
	e.create(t, admin, core.NewTask{Title: "quick", Assignee: "Bot"})
	w := e.wait(t, bot, start.Cursor)
	if fmt.Sprint(titles(w)) != "[quick]" {
		t.Fatalf("before the slow one commits: %v", titles(w))
	}
	close(commit)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	w = e.wait(t, bot, w.Cursor)
	if fmt.Sprint(titles(w)) != "[slow]" {
		t.Fatalf("after: %v", titles(w))
	}
	if w = e.wait(t, bot, w.Cursor); len(w.Work) != 0 {
		t.Fatalf("told twice: %v", titles(w))
	}
}

func TestWaitForWorkIsBoundedAndCancelled(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "acme")
	bot := e.agent(t, admin, "Bot", nil)
	ctx, cancel := context.WithCancel(e.ctx)
	ended := make(chan error, 8)
	listening := make(chan bool, 100)
	e.s.OnWait = func() { listening <- true }
	for range 8 {
		go func() { _, err := e.s.WaitForWork(ctx, bot, core.WaitIn{Seconds: 50}); ended <- err }()
		<-listening
	}
	if _, err := e.s.WaitForWork(e.ctx, bot, core.WaitIn{}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("ninth call: %v", err)
	}
	cancel()
	for range 8 {
		select {
		case err := <-ended:
			if err != nil {
				t.Fatalf("cancelled call: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a cancelled call goes on")
		}
	}
	go func() { _, err := e.s.WaitForWork(e.ctx, bot, core.WaitIn{Seconds: 50}); ended <- err }()
	<-listening
	e.s.StopWaiting()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waits for the call")
	}
}
