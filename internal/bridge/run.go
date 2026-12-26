package bridge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

// Why a run ended before the tool did.
var (
	errLimit    = errors.New("time limit")
	errStopped  = errors.New("stopped from the task")
	errShutdown = errors.New("the bridge is stopping")
)

// minute is what a time limit counts in; tests shorten it.
var minute = time.Minute

type bridge struct {
	store
	computer string

	mu      sync.Mutex
	folders map[string]chan struct{} // held by the run working in each
}

func newBridge(s store) *bridge {
	return &bridge{store: s, computer: computerName(), folders: map[string]chan struct{}{}}
}

// run serves every paired agent until ctx ends, picking up ones paired meanwhile.
func (b *bridge) run(ctx context.Context) error {
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(b.path("bridge.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if ok, err := lock(f); err != nil {
		return err
	} else if !ok {
		return errors.New("the bridge is already running on this computer")
	}
	if c, err := b.config(); err != nil {
		return err
	} else if len(c.Agents) == 0 {
		return errors.New("nothing is paired yet; run `handoff bridge pair https://<your workspace>` first")
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	var mu sync.Mutex
	serving := map[string]bool{}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		c, err := b.config()
		if err != nil {
			slog.Error("bridge: settings", "err", err)
			c = &config{}
		}
		for _, a := range c.Agents {
			mu.Lock()
			known := serving[a.ID]
			serving[a.ID] = true
			mu.Unlock()
			if known {
				continue
			}
			wg.Go(func() {
				b.serve(ctx, a.ID)
				mu.Lock()
				defer mu.Unlock()
				delete(serving, a.ID)
			})
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func (b *bridge) agent(id string) *Agent {
	c, err := b.config()
	if err != nil {
		return nil
	}
	return c.byID(id)
}

func (b *bridge) report(a *Agent) core.BridgePollIn {
	return core.BridgePollIn{Computer: b.computer, Folder: a.Folder, Mode: a.Mode, LimitMinutes: a.LimitMinutes, Allowed: a.Allowed}
}

// job is the run in hand.
type job struct {
	id   string
	stop context.CancelCauseFunc
	done chan struct{}
}

// serve keeps one agent on the line: it waits for a run, works on it, and meanwhile listens for a stop.
// A change made with `handoff bridge set` or `allow` ends the open call, so it counts at once.
func (b *bridge) serve(ctx context.Context, id string) {
	var cur *job
	wait := time.Second
	quiet, fresh := false, true
	for ctx.Err() == nil {
		a := b.agent(id)
		if a == nil {
			break
		}
		in := b.report(a)
		in.Fresh = fresh
		// A call lost on the way is given up in time to renew the run's lease (90 seconds) with the next.
		pctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		var done chan struct{}
		if cur != nil {
			in.Run, done = cur.id, cur.done
		}
		var changed atomic.Bool
		go func() {
			look := time.NewTicker(time.Second)
			defer look.Stop()
			for {
				select {
				case <-done: // nothing left to stop: ask for the next one
					cancel()
					return
				case <-look.C:
					if !reflect.DeepEqual(b.agent(id), a) { // tell the workspace what was chosen
						changed.Store(true)
						cancel()
						return
					}
				case <-pctx.Done():
					return
				}
			}
		}()
		var out core.BridgePollOut
		err := a.call(pctx, http.MethodPost, "/api/bridge/poll", in, &out)
		cancel()
		if cur != nil {
			select {
			case <-cur.done:
				cur = nil
				continue
			default:
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if changed.Load() {
				continue
			}
			if !quiet {
				slog.Warn("bridge: can't reach the workspace; trying again", "agent", a.Name, "err", err)
				quiet = true
			}
			sleep(ctx, wait)
			wait = min(wait*2, 30*time.Second)
			continue
		}
		if quiet {
			slog.Info("bridge: back online", "agent", a.Name)
		}
		wait, quiet, fresh = time.Second, false, false
		if cur != nil && out.Stop {
			cur.stop(errStopped)
			<-cur.done
			cur = nil
		} else if cur == nil && out.Run != "" {
			jctx, stop := context.WithCancelCause(context.WithoutCancel(ctx))
			cur = &job{id: out.Run, stop: stop, done: make(chan struct{})}
			go func(j *job) {
				defer close(j.done)
				b.work(jctx, a, j.id)
			}(cur)
		}
	}
	if cur != nil {
		cur.stop(errShutdown)
		<-cur.done
	}
	if a := b.agent(id); a != nil {
		in := b.report(a)
		in.Leave = true
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = a.call(lctx, http.MethodPost, "/api/bridge/poll", in, nil)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// hold waits its turn for a folder: two tools in one would undo each other's work.
func (b *bridge) hold(ctx context.Context, folder string) (func(), error) {
	b.mu.Lock()
	turn := b.folders[folder]
	if turn == nil {
		turn = make(chan struct{}, 1)
		b.folders[folder] = turn
	}
	b.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// work does one run, from its turn in the folder to its answer in the chat.
func (b *bridge) work(ctx context.Context, a *Agent, id string) {
	folder, ferr := b.checkFolder(a.Folder)
	if ferr == nil {
		release, err := b.hold(ctx, folder)
		if err != nil {
			return
		}
		defer release()
	}
	// What was chosen while it waited for its turn counts.
	if a = b.agent(a.ID); a == nil {
		return
	}
	var w core.BridgeWork
	if err := a.call(ctx, http.MethodPost, "/api/bridge/runs/"+id+"/start", struct{}{}, &w); err != nil {
		slog.Warn("bridge: start", "agent", a.Name, "err", err)
		sleep(ctx, 2*time.Second)
		return
	}
	if w.Skip {
		return
	}
	slog.Info("bridge: working", "agent", a.Name, "task", w.Task.ID, "for", w.Email)
	res := core.BridgeResult{Outcome: "failed"}
	switch now, err := b.checkFolder(a.Folder); {
	case !a.trusts(w.Email):
		res.Body = "This computer doesn't let " + w.From.Name + " start me, so I haven't started. Its owner can, with `handoff bridge allow`."
	case err != nil:
		res.Body = "I can't work: " + err.Error() + ". Choose a folder on that computer with `handoff bridge set`."
	case now != folder:
		res.Body = "My folder was changed just now. Mention me again to start."
	default:
		a.Folder = folder
		res = b.do(ctx, a, id, w)
	}
	b.finish(ctx, a, id, res)
	slog.Info("bridge: ended", "agent", a.Name, "task", w.Task.ID, "outcome", res.Outcome)
}

// do runs the tool, going on from where it left this task if it worked on it before.
func (b *bridge) do(ctx context.Context, a *Agent, id string, w core.BridgeWork) core.BridgeResult {
	ctx, cancel := context.WithTimeoutCause(ctx, time.Duration(a.LimitMinutes)*minute, errLimit)
	defer cancel()
	res := core.BridgeResult{Outcome: "done"}
	trail := newTrail(ctx, a, id)
	defer trail.close()
	trail.add(step{Type: "thought", Text: "Started on " + b.computer})
	sessions := map[string]session{}
	key := a.ID + "/" + w.Task.ID
	if err := b.read("sessions-"+a.ID+".json", &sessions); err != nil {
		slog.Warn("bridge: sessions", "err", err) // it starts afresh, with the chat to go by
		sessions = map[string]session{}
	}
	before := ""
	if s := sessions[key]; s.Folder == a.Folder {
		before = s.ID
	}
	text := prompt(a, w, rand.Text())
	attempt := func(from string) (*reading, error) {
		r := &reading{folder: a.Folder, onStep: trail.add, onStart: func(sid string) {
			// Kept as soon as it's known: a run that is cut off can still be gone on with.
			sessions[key] = session{ID: sid, Folder: a.Folder}
			if err := b.write("sessions-"+a.ID+".json", sessions); err != nil {
				slog.Warn("bridge: sessions", "err", err)
			}
		}}
		return r, execute(ctx, a, from, text, r)
	}
	r, err := attempt(before)
	if err != nil && before != "" && r.session == "" && ctx.Err() == nil {
		// The session is gone from this computer. Nothing was done yet, so starting afresh repeats nothing.
		r, err = attempt("")
	}
	res.Steps, res.Body = trail.steps(), r.text
	switch {
	case errors.Is(err, errLimit):
		res.Outcome = "limit"
	case errors.Is(err, errStopped):
		res.Outcome = "stopped"
	case errors.Is(err, errShutdown):
		res.Outcome = "cut_off"
	case err != nil:
		slog.Warn("bridge: run failed", "agent", a.Name, "task", w.Task.ID, "err", err)
		res.Outcome, res.Body = "failed", fmt.Sprintf("I couldn't finish: %s stopped with “%s”. Mention me here to try again.", tools[a.Tool].name, short(err.Error()))
	}
	return res
}

// short is an error as the chat shows it: its last line, without a whole page of output.
func short(s string) string {
	last := ""
	for l := range splitLines(s) {
		last = l
	}
	if r := []rune(last); len(r) > 300 {
		last = string(r[:300]) + "…"
	}
	return last
}

// finish hands in the answer, trying for a while when the workspace can't be reached.
func (b *bridge) finish(ctx context.Context, a *Agent, id string, res core.BridgeResult) {
	patience := 15 * time.Minute
	if errors.Is(context.Cause(ctx), errShutdown) {
		patience = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
	defer cancel()
	for wait := time.Second; ; wait = min(wait*2, 30*time.Second) {
		err := a.call(ctx, http.MethodPost, "/api/bridge/runs/"+id+"/finish", res, nil)
		var refused *apiError
		if err == nil || errors.As(err, &refused) && refused.Status < 500 && refused.Status != http.StatusTooManyRequests {
			if refused != nil && refused.Status != http.StatusConflict {
				slog.Warn("bridge: answer refused", "agent", a.Name, "err", err)
			}
			return
		}
		if ctx.Err() != nil {
			slog.Error("bridge: couldn't hand in the answer", "agent", a.Name, "err", err)
			return
		}
		sleep(ctx, wait)
	}
}

const maxSteps = 60

// trail sends the tool's steps to the task as they happen, without ever holding the tool up, and keeps
// them for the answer.
type trail struct {
	ch   chan step
	drop context.CancelFunc
	gone chan struct{}
	kept []step
}

func newTrail(ctx context.Context, a *Agent, run string) *trail {
	ctx, cancel := context.WithCancel(ctx)
	t := &trail{ch: make(chan step, maxSteps), drop: cancel, gone: make(chan struct{})}
	go func() {
		defer close(t.gone)
		for s := range t.ch {
			sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = a.call(sctx, http.MethodPost, "/api/bridge/runs/"+run+"/step", s, nil) // a lost step only shows less
			cancel()
		}
	}()
	return t
}

func (t *trail) add(s step) {
	for _, p := range []*string{&s.Text, &s.Error} {
		if r := []rune(*p); len(r) > 400 {
			*p = string(r[:400])
		}
	}
	t.kept = append(t.kept, s)
	select {
	case t.ch <- s:
	default:
	}
}

func (t *trail) steps() []step { return t.kept[max(0, len(t.kept)-maxSteps):] }

func (t *trail) close() {
	close(t.ch)
	late := time.AfterFunc(3*time.Second, t.drop) // the answer matters more than the last steps
	<-t.gone
	late.Stop()
	t.drop()
}
