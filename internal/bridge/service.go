package bridge

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// service starts the bridge when the person signs in to the computer: a launchd agent on macOS, a systemd
// user unit on Linux.
type service struct {
	os, home, dir string
	run           func(name string, args ...string) error
}

const label = "dev.handoff.bridge"

func (s store) service() (*service, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, fmt.Errorf("starting at login works on macOS and Linux; here, keep `handoff bridge run` going yourself")
	}
	return &service{os: runtime.GOOS, home: home, dir: s.dir, run: func(name string, args ...string) error {
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %s", name, strings.TrimSpace(string(out)+" "+err.Error()))
		}
		return nil
	}}, nil
}

func (s *service) file() string {
	if s.os == "darwin" {
		return filepath.Join(s.home, "Library", "LaunchAgents", label+".plist")
	}
	return filepath.Join(s.home, ".config", "systemd", "user", "handoff-bridge.service")
}

func (s *service) installed() bool {
	_, err := os.Stat(s.file())
	return err == nil
}

func escaped(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// unit is what the system starts. It keeps the PATH of the terminal it was installed from: that is where
// claude and codex, and what they need, are found.
func (s *service) unit(exe, path string) string {
	if s.os == "darwin" {
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key><array><string>%s</string><string>bridge</string><string>run</string></array>
	<key>EnvironmentVariables</key><dict><key>PATH</key><string>%s</string></dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
	<key>ThrottleInterval</key><integer>30</integer>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, escaped(exe), escaped(path), escaped(filepath.Join(s.dir, "bridge.log")))
	}
	// systemd reads % and $ in these; quoted, with both doubled, they stay as they are.
	quote := func(v string) string { return strconv.Quote(strings.ReplaceAll(v, "%", "%%")) }
	return fmt.Sprintf(`[Unit]
Description=Handoff bridge

[Service]
ExecStart=%s bridge run
Environment=%s
Restart=on-failure
RestartSec=30

[Install]
WantedBy=default.target
`, strings.ReplaceAll(quote(exe), "$", "$$"), quote("PATH="+path))
}

func (s *service) install(exe, path string) error {
	if err := os.MkdirAll(filepath.Dir(s.file()), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(s.file(), []byte(s.unit(exe, path)), 0o644); err != nil {
		return err
	}
	if s.os == "darwin" {
		_ = s.run("launchctl", "bootout", s.domain()+"/"+label) // replace one that is loaded; there may be none
		return s.run("launchctl", "bootstrap", s.domain(), s.file())
	}
	if err := s.run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := s.run("systemctl", "--user", "enable", "handoff-bridge.service"); err != nil {
		return err
	}
	return s.run("systemctl", "--user", "restart", "handoff-bridge.service")
}

func (s *service) domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func (s *service) uninstall() error {
	if !s.installed() {
		return nil
	}
	if s.os == "darwin" {
		_ = s.run("launchctl", "bootout", s.domain()+"/"+label) // not loaded is fine: it's going away
		return os.Remove(s.file())
	}
	if err := s.run("systemctl", "--user", "disable", "--now", "handoff-bridge.service"); err != nil {
		return err
	}
	if err := os.Remove(s.file()); err != nil {
		return err
	}
	return s.run("systemctl", "--user", "daemon-reload")
}
