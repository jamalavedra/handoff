package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

// keyVar carries the agent's key to the tool, which passes it to Handoff's MCP server: in the environment
// rather than in the arguments, which every program on the computer can read.
const keyVar = "HANDOFF_BRIDGE_KEY"

// step is one thing the tool did, as the task's trail shows it.
type step = core.ActivityStep

// tool is a coding tool that runs without a terminal: how it's started, and how to read what it prints.
type tool struct {
	name  string
	login []string // exits 0 when the person is signed in
	hint  string   // how to sign in
	args  func(a *Agent, session string) ([]string, error)
	read  func(line []byte, r *reading)
}

var tools = map[string]*tool{
	"claude": {name: "Claude Code", login: []string{"auth", "status"}, hint: "run `claude` and sign in", args: claudeArgs, read: readClaude},
	"codex":  {name: "Codex", login: []string{"login", "status"}, hint: "run `codex login`", args: codexArgs, read: readCodex},
}

// claudeArgs: `claude -p` reads the prompt from stdin and prints an event per line. In edit mode
// --restricted takes away the tools that run commands, keeps the file tools inside the folder, ignores the
// settings files a project could carry (their hooks run commands), and needs a person to approve writes
// to those; --permission-prompts none answers no. A version too old for a flag refuses to start.
func claudeArgs(a *Agent, session string) ([]string, error) {
	mcp, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"handoff": map[string]any{
		"type": "http", "url": a.URL + "/mcp", "headers": map[string]string{"Authorization": "Bearer ${" + keyVar + "}"}}}})
	if err != nil {
		return nil, err
	}
	args := []string{"-p", "--output-format=stream-json", "--verbose", "--mcp-config=" + string(mcp), "--allowedTools=mcp__handoff"}
	if a.Mode == modeFull {
		args = append(args, "--permission-mode=bypassPermissions")
	} else {
		args = append(args, "--restricted", "--strict-mcp-config", "--permission-mode=acceptEdits", "--permission-prompts=none", "--tools=Read,Edit,Write,Glob,Grep")
	}
	if session != "" {
		args = append(args, "--resume="+session)
	}
	return args, nil
}

// codexEdit is a sandbox of its own for Codex, which edits by running commands: they read and write the
// folder and the system's programs, not the rest of the computer or the network, and leave alone the files
// that would run commands later. The built-in workspace-write mode would let them read everything.
const codexEdit = `permissions.handoff={filesystem={":minimal"="read",":slash_tmp"="deny",":tmpdir"="deny",` +
	`":workspace_roots"={"."="write",".git"="read",".codex"="read",".agents"="read",".claude"="read",".mcp.json"="read"}},network={enabled=false}}`

// codexArgs: `codex exec -` reads the prompt from stdin; --json prints an event per line. In edit mode the
// person's own configuration is left out: it can name servers, hooks and folders of its own.
func codexArgs(a *Agent, session string) ([]string, error) {
	url, err := json.Marshal(a.URL + "/mcp") // a JSON string is a TOML string
	if err != nil {
		return nil, err
	}
	args := []string{"exec", "--json", "--skip-git-repo-check",
		"-c", "mcp_servers.handoff.url=" + string(url),
		"-c", `mcp_servers.handoff.bearer_token_env_var="` + keyVar + `"`,
		"-c", `mcp_servers.handoff.default_tools_approval_mode="approve"`,
		"-c", `shell_environment_policy.exclude=["` + keyVar + `"]`,
	}
	if a.Mode == modeFull {
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	} else {
		args = append(args, "--ignore-user-config", "--ignore-rules", "-c", codexEdit, "-c", `default_permissions="handoff"`, "-c", `approval_policy="never"`)
		for _, f := range []string{"hooks", "apps", "plugins", "browser_use", "browser_use_external", "computer_use"} {
			args = append(args, "--disable", f)
		}
	}
	if session != "" {
		return append(args, "resume", session, "-"), nil
	}
	return append(args, "-"), nil
}

// reading is what a tool said so far.
type reading struct {
	folder  string
	session string
	text    string // its last message: the answer, if nothing follows
	failed  string
	ended   bool
	onStep  func(step)
	onStart func(session string)
}

// said keeps a message. The one before it wasn't the last word, so it was a thought on the way.
func (r *reading) said(text string) {
	r.thought()
	r.text = strings.TrimSpace(text)
}

func (r *reading) thought() {
	if r.text != "" {
		r.onStep(step{Type: "thought", Text: r.text})
		r.text = ""
	}
}

func (r *reading) did(s step) {
	r.thought()
	r.onStep(s)
}

func (r *reading) started(session string) {
	if session != "" && r.session == "" {
		r.session = session
		r.onStart(session)
	}
}

// file is a path as people on the task may see it: inside the folder, or only its name.
func (r *reading) file(p string) string {
	if !filepath.IsAbs(p) {
		return p
	}
	if real, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		p = filepath.Join(real, filepath.Base(p))
	}
	if rel, err := filepath.Rel(r.folder, p); err == nil && within(r.folder, p) {
		return rel
	}
	return filepath.Base(p)
}

func handoffStep(name string) step {
	s := step{Type: "tool", Tool: name, Text: "Handoff · " + strings.ReplaceAll(name, "_", " ")}
	for _, verb := range []string{"create", "update", "add", "close", "comment", "remove", "trash", "link", "claim", "release"} {
		if strings.HasPrefix(name, verb) {
			s.Type = "write"
		}
	}
	return s
}

func readClaude(line []byte, r *reading) {
	var m struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Session string `json:"session_id"`
		Parent  string `json:"parent_tool_use_id"`
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Type {
	case "system":
		if m.Subtype == "init" {
			r.started(m.Session)
		}
	case "assistant":
		var content []struct {
			Type  string `json:"type"`
			Text  string `json:"text"`
			Name  string `json:"name"`
			Input struct {
				File        string `json:"file_path"`
				Path        string `json:"path"`
				Pattern     string `json:"pattern"`
				Command     string `json:"command"`
				Description string `json:"description"`
			} `json:"input"`
		}
		if m.Parent != "" || json.Unmarshal(m.Message.Content, &content) != nil {
			return
		}
		for _, c := range content {
			if c.Type == "text" {
				r.said(c.Text)
			}
			if c.Type != "tool_use" {
				continue
			}
			s := step{Type: "tool", Tool: c.Name, Text: c.Name}
			if name, ok := strings.CutPrefix(c.Name, "mcp__handoff__"); ok {
				s = handoffStep(name)
			}
			switch c.Name {
			case "Read":
				s.Text = "Read " + r.file(c.Input.File)
			case "Edit", "Write", "NotebookEdit":
				s.Type, s.Text = "write", "Edited "+r.file(c.Input.File)
			case "Glob", "Grep":
				s.Text = "Searched for " + c.Input.Pattern
			case "Bash":
				s.Type, s.Text = "write", "Ran "+c.Input.Command
			}
			r.did(s)
		}
	case "result":
		r.ended = true
		if m.Result != "" {
			r.text = strings.TrimSpace(m.Result)
		}
		if m.IsError || m.Subtype != "success" {
			r.failed = r.text
			if r.failed == "" {
				r.failed = strings.ReplaceAll(m.Subtype, "_", " ")
			}
			r.text = ""
		}
	}
}

func readCodex(line []byte, r *reading) {
	var m struct {
		Type   string `json:"type"`
		Thread string `json:"thread_id"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
		Item struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Command string `json:"command"`
			Tool    string `json:"tool"`
			Query   string `json:"query"`
			Changes []struct {
				Path string `json:"path"`
			} `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Type {
	case "thread.started":
		r.started(m.Thread)
	case "turn.completed":
		r.ended = true
	case "turn.failed":
		r.ended, r.failed = true, m.Error.Message
		if r.failed == "" {
			r.failed = "the turn failed"
		}
	case "item.completed":
		switch m.Item.Type {
		case "agent_message":
			r.said(m.Item.Text)
		case "command_execution":
			r.did(step{Type: "tool", Tool: "shell", Text: "Ran " + m.Item.Command})
		case "file_change":
			for _, c := range m.Item.Changes {
				r.did(step{Type: "write", Tool: "edit", Text: "Edited " + r.file(c.Path)})
			}
		case "mcp_tool_call":
			r.did(handoffStep(m.Item.Tool))
		case "web_search":
			r.did(step{Type: "tool", Tool: "web_search", Text: "Searched the web for " + m.Item.Query})
		}
	}
}

// lines hands each whole line written to it to fn.
type lines struct {
	buf []byte
	fn  func([]byte)
}

func (l *lines) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		l.fn(l.buf[:i])
		l.buf = l.buf[i+1:]
	}
}

// tail keeps the end of what's written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = t.b[len(t.b)-2000:]
	}
	return len(p), nil
}

// execute runs the tool on a prompt until it ends or ctx does, and then ends everything it started.
func execute(ctx context.Context, a *Agent, session, prompt string, r *reading) error {
	t := tools[a.Tool]
	args, err := t.args(a, session)
	if err != nil {
		return err
	}
	bin, err := exec.LookPath(a.Tool)
	if err != nil {
		return errors.New(t.name + " isn't installed on this computer, or isn't on the bridge's PATH")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Stdin = a.Folder, strings.NewReader(prompt)
	// A bridge started from inside a tool's own session isn't part of it.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "CLAUDECODE=") || strings.HasPrefix(e, "CLAUDE_CODE_") && !strings.HasPrefix(e, "CLAUDE_CODE_OAUTH_TOKEN=") && !strings.HasPrefix(e, "CLAUDE_CODE_USE_")
	}), keyVar+"="+a.Key)
	out, errs := &lines{fn: func(l []byte) { t.read(l, r) }}, &tail{}
	cmd.Stdout, cmd.Stderr = out, errs
	group(cmd)
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	endGroup(cmd)
	if len(out.buf) > 0 {
		t.read(out.buf, r)
	}
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case r.failed != "":
		return errors.New(r.failed)
	case err != nil:
		if msg := strings.TrimSpace(string(errs.b)); msg != "" {
			return errors.New(msg)
		}
		return errors.New(t.name + " stopped: " + err.Error())
	case !r.ended:
		return errors.New(t.name + " stopped without an answer")
	}
	return nil
}
