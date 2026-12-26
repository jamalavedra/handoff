// Package bridge keeps the coding tools on a person's own computer on the line with their workspace: it
// waits for work, runs Claude Code or Codex in the folder chosen for each, and brings back the answer.
//
// It is the last word on what happens on the computer. The server says who asked and for what; the folder,
// the mode, the time limit and who may ask are kept here, are changed only by commands run here, and are
// checked here again before anything starts.
package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	modeEdit = "edit" // changes files in its folder; runs nothing beyond it
	modeFull = "full" // runs any command, as the person would

	defaultLimit = 30  // minutes
	maxLimit     = 720 // minutes
)

// Agent is one tool on this computer, joined to one workspace.
type Agent struct {
	Tool         string   `json:"tool"`
	URL          string   `json:"url"`
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Key          string   `json:"key"`
	Owner        string   `json:"owner"` // email of the person who paired it
	Folder       string   `json:"folder"`
	Mode         string   `json:"mode"`
	LimitMinutes int      `json:"limit_minutes"`
	Allowed      []string `json:"allowed"` // emails of the others who may start it
}

// trusts says whether a person may start this agent. The server decides the same; this doesn't rely on it.
func (a *Agent) trusts(email string) bool {
	return email != "" && (strings.EqualFold(email, a.Owner) || slices.ContainsFunc(a.Allowed, func(e string) bool { return strings.EqualFold(e, email) }))
}

type config struct {
	Agents []*Agent `json:"agents"`
}

func (c *config) byID(id string) *Agent {
	for _, a := range c.Agents {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// find picks the agent a command names, by its tool or its name.
func (c *config) find(name string) (*Agent, error) {
	var match *Agent
	for _, a := range c.Agents {
		if strings.EqualFold(a.Name, name) {
			return a, nil
		}
		if strings.EqualFold(a.Tool, name) {
			if match != nil {
				return nil, fmt.Errorf("%s is paired with more than one workspace; use its name, as `handoff bridge status` shows it", name)
			}
			match = a
		}
	}
	if match == nil {
		return nil, fmt.Errorf("no agent called %q on this computer; `handoff bridge status` lists them", name)
	}
	return match, nil
}

// session is where a tool left a task, so the next message goes on from there.
type session struct {
	ID     string `json:"id"`
	Folder string `json:"folder"` // both tools keep sessions by folder
}

// store is the bridge's own directory. Its files hold keys, so only the person can read them.
type store struct{ dir string }

func defaultStore() (store, error) {
	d, err := os.UserConfigDir()
	return store{filepath.Join(d, "handoff-bridge")}, err
}

func (s store) path(name string) string { return filepath.Join(s.dir, name) }

func (s store) read(name string, v any) error {
	b, err := os.ReadFile(s.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s is damaged: %w", s.path(name), err)
	}
	return nil
}

// write replaces a file in one step, so a crash never leaves half of one. os.CreateTemp makes it 0600.
func (s store) write(name string, v any) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path(name))
}

func (s store) config() (*config, error) {
	c := &config{}
	return c, s.read("bridge.json", c)
}

func (s store) save(c *config) error { return s.write("bridge.json", c) }

// checkFolder resolves the folder a tool may work in. One that holds the person's whole home, or the
// bridge's own files, would let a tool that only edits files widen what it may do.
func (s store) checkFolder(folder string) (string, error) {
	abs, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("the folder %s doesn't exist", abs)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", abs)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	for _, p := range []string{home, s.dir} {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if within(real, p) || p == s.dir && within(p, real) {
			return "", fmt.Errorf("%s is too broad: choose the folder of one project", abs)
		}
	}
	return real, nil
}

// within says whether path is dir or somewhere under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
