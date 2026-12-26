package bridge

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/mail"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
)

const Usage = `handoff bridge — let Claude Code and Codex on this computer work on your tasks

  handoff bridge pair https://acme.example.com [-folder DIR]   connect this computer (DIR: here, if left out)
  handoff bridge run                                           wait for work until you stop it
  handoff bridge install | uninstall                           start it when you sign in to this computer, or stop doing so
  handoff bridge status                                        what is connected, and what is wrong
  handoff bridge set claude|codex|NAME [-folder DIR] [-mode edit|full] [-limit MINUTES]
  handoff bridge allow|disallow maria@acme.com [claude|codex|NAME]   who else may start it (nobody, at first)
  handoff bridge unpair claude|codex|NAME                      forget it on this computer

In edit mode, the default, a tool changes files in its folder and nothing beyond it. In full mode it runs
any command, as you would. Only this computer can change that.
`

// Main runs one `handoff bridge` command.
func Main(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, Usage)
		return errors.New("say what to do")
	}
	if !supported {
		return errors.New("the bridge runs on macOS and Linux")
	}
	s, err := defaultStore()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return newBridge(s).command(ctx, os.Stdout, args[0], args[1:])
}

func (b *bridge) command(ctx context.Context, out io.Writer, cmd string, args []string) error {
	switch cmd {
	case "pair":
		fl := flag.NewFlagSet("pair", flag.ContinueOnError)
		folder := fl.String("folder", ".", "the folder the tools work in")
		rest, err := parse(fl, args, 1)
		if err != nil {
			return err
		}
		if err := b.pair(ctx, out, rest[0], *folder, openBrowser); err != nil {
			return err
		}
		fmt.Fprintln(out, "\nThey can change files in that folder and nothing beyond it, and only you can start them.\nNext: `handoff bridge install` to start this at login, or `handoff bridge run` to try it now.")
		return nil
	case "run":
		return b.run(ctx)
	case "install", "uninstall":
		sv, err := b.service()
		if err != nil {
			return err
		}
		if cmd == "uninstall" {
			if err := sv.uninstall(); err != nil {
				return err
			}
			fmt.Fprintln(out, "The bridge no longer starts at login, and is stopped.")
			return nil
		}
		if c, err := b.config(); err != nil {
			return err
		} else if len(c.Agents) == 0 {
			return errors.New("pair this computer first, with `handoff bridge pair`")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err := sv.install(exe, os.Getenv("PATH")); err != nil {
			return err
		}
		fmt.Fprintln(out, "The bridge is running, and starts when you sign in to this computer.")
		return nil
	case "status":
		return b.status(ctx, out)
	case "set":
		fl := flag.NewFlagSet("set", flag.ContinueOnError)
		folder := fl.String("folder", "", "the folder it works in")
		mode := fl.String("mode", "", "edit or full")
		limit := fl.Int("limit", 0, "minutes a run may take")
		rest, err := parse(fl, args, 1)
		if err != nil {
			return err
		}
		return b.change(rest[0], func(a *Agent) error {
			if *folder != "" {
				f, err := b.checkFolder(*folder)
				if err != nil {
					return err
				}
				a.Folder = f
			}
			switch *mode {
			case "":
			case modeEdit, modeFull:
				a.Mode = *mode
			default:
				return errors.New("mode is edit or full")
			}
			if *limit < 0 || *limit > maxLimit {
				return fmt.Errorf("the limit is 1 to %d minutes", maxLimit)
			}
			if *limit > 0 {
				a.LimitMinutes = *limit
			}
			fmt.Fprintf(out, "%s: %s mode in %s, at most %d minutes a run.\n", a.Name, a.Mode, a.Folder, a.LimitMinutes)
			if a.Mode == modeFull {
				fmt.Fprintf(out, "It can now run any command on this computer when %s asks it to.\n", people(a))
			}
			return nil
		})
	case "allow", "disallow":
		if len(args) == 0 || len(args) > 2 {
			return errors.New("say whose email")
		}
		email := strings.ToLower(args[0])
		if m, err := mail.ParseAddress(email); err != nil || m.Address != email {
			return fmt.Errorf("%q isn't an email address", args[0])
		}
		names := args[1:]
		if len(names) == 0 {
			c, err := b.config()
			if err != nil {
				return err
			}
			for _, a := range c.Agents {
				names = append(names, a.Name)
			}
		}
		if len(names) == 0 {
			return errors.New("nothing is paired yet")
		}
		for _, n := range names {
			if err := b.change(n, func(a *Agent) error {
				a.Allowed = slices.DeleteFunc(a.Allowed, func(e string) bool { return e == email })
				if cmd == "allow" {
					a.Allowed = append(a.Allowed, email)
				}
				fmt.Fprintf(out, "%s works for %s.\n", a.Name, people(a))
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	case "unpair":
		if len(args) != 1 {
			return errors.New("say which, as `handoff bridge status` shows it")
		}
		c, err := b.config()
		if err != nil {
			return err
		}
		a, err := c.find(args[0])
		if err != nil {
			return err
		}
		c.Agents = slices.DeleteFunc(c.Agents, func(x *Agent) bool { return x == a })
		if err := b.save(c); err != nil {
			return err
		}
		fmt.Fprintf(out, "This computer forgot %s. To remove the agent too, disconnect it on the Agents page.\n", a.Name)
		return nil
	}
	fmt.Fprint(os.Stderr, Usage)
	return fmt.Errorf("unknown command %q", cmd)
}

// parse reads flags before or after the n words a command takes.
func parse(fl *flag.FlagSet, args []string, n int) ([]string, error) {
	fl.SetOutput(io.Discard)
	var words []string
	for {
		if err := fl.Parse(args); err != nil {
			return nil, err
		}
		if fl.NArg() == 0 {
			break
		}
		words, args = append(words, fl.Arg(0)), fl.Args()[1:]
	}
	if len(words) != n {
		return nil, errors.New("run `handoff bridge` to see how it's used")
	}
	return words, nil
}

func (b *bridge) change(name string, fn func(*Agent) error) error {
	c, err := b.config()
	if err != nil {
		return err
	}
	a, err := c.find(name)
	if err != nil {
		return err
	}
	if err := fn(a); err != nil {
		return err
	}
	return b.save(c)
}

// people is who can start an agent.
func people(a *Agent) string { return strings.Join(append([]string{a.Owner}, a.Allowed...), ", ") }

func splitLines(s string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for l := range strings.Lines(s) {
			if l = strings.TrimSpace(l); l != "" && !yield(l) {
				return
			}
		}
	}
}

// running says whether a bridge holds the lock.
func (b *bridge) running() bool {
	f, err := os.OpenFile(b.path("bridge.lock"), os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	free, err := lock(f)
	return err == nil && !free
}

// status says what is connected and, in plain words, what keeps it from working. It fails if anything does.
func (b *bridge) status(ctx context.Context, out io.Writer) error {
	c, err := b.config()
	if err != nil {
		return err
	}
	if len(c.Agents) == 0 {
		return errors.New("nothing is paired yet; run `handoff bridge pair https://<your workspace>`")
	}
	wrong := 0
	bad := func(format string, a ...any) {
		wrong++
		fmt.Fprintf(out, "  ✗ "+format+"\n", a...)
	}
	fmt.Fprintf(out, "Bridge on %s\n", b.computer)
	if b.running() {
		fmt.Fprintln(out, "  ✓ running")
	} else {
		bad("not running, so no work starts: `handoff bridge install` starts it at login, `handoff bridge run` just now")
	}
	if sv, err := b.service(); err == nil && !sv.installed() {
		fmt.Fprintln(out, "  – doesn't start at login (`handoff bridge install`)")
	}
	for _, a := range c.Agents {
		fmt.Fprintf(out, "\n%s (%s) for %s\n", a.Name, a.Tool, a.URL)
		fmt.Fprintf(out, "  – %s mode in %s, at most %d minutes a run; started by %s\n", a.Mode, a.Folder, a.LimitMinutes, people(a))
		if _, err := b.checkFolder(a.Folder); err != nil {
			bad("%s; choose one with `handoff bridge set %s -folder DIR`", err, a.Tool)
		}
		t := tools[a.Tool]
		if bin, err := exec.LookPath(a.Tool); err != nil {
			bad("%s isn't installed, or isn't on your PATH", t.name)
		} else {
			tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := exec.CommandContext(tctx, bin, t.login...).Run()
			cancel()
			if err != nil {
				bad("%s isn't signed in: %s", t.name, t.hint)
			} else {
				fmt.Fprintf(out, "  ✓ %s is installed and signed in\n", t.name)
			}
		}
		nctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := a.call(nctx, http.MethodGet, "/api/bridge", struct{}{}, nil)
		cancel()
		var refused *apiError
		switch {
		case err == nil:
			fmt.Fprintln(out, "  ✓ the workspace knows this computer")
		case errors.As(err, &refused) && refused.Status == http.StatusUnauthorized:
			bad("the workspace disconnected this computer: pair it again with `handoff bridge pair %s`", a.URL)
		case errors.As(err, &refused):
			bad("the workspace answered: %s", refused.Msg)
		default:
			bad("can't reach the workspace; check the network (%s)", err)
		}
	}
	if wrong > 0 {
		return fmt.Errorf("%d to fix", wrong)
	}
	return nil
}
