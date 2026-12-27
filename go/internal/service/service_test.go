package service

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderPlist(t *testing.T) {
	home := "/Users/test user"
	plist := string(RenderPlist(Spec{Home: home, Provider: "deepseek", Port: 9000}))
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<string>" + BinaryPath(home) + "</string>",
		"<string>serve</string>",
		"<string>--host</string>",
		"<string>127.0.0.1</string>",
		"<string>--port</string>",
		"<string>9000</string>",
		"<string>--provider</string>",
		"<string>deepseek</string>",
		"<key>RunAtLoad</key>",
		"<key>KeepAlive</key>",
		"<string>" + StdoutLogPath(home) + "</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist missing %q\n%s", want, plist)
		}
	}
	if want := "/Users/test user/Library/LaunchAgents/" + Label + ".plist"; PlistPath(home) != want {
		t.Errorf("PlistPath = %q, want %q", PlistPath(home), want)
	}
}

func TestRenderPlistDefaults(t *testing.T) {
	plist := string(RenderPlist(Spec{Home: "/tmp/h"}))
	if !strings.Contains(plist, "<string>8787</string>") {
		t.Errorf("default port missing:\n%s", plist)
	}
	if strings.Contains(plist, "--provider") {
		t.Errorf("provider should be omitted when empty:\n%s", plist)
	}
	if !strings.Contains(plist, defaultPATH) {
		t.Errorf("default PATH missing:\n%s", plist)
	}
}

func TestParsePID(t *testing.T) {
	out := "com.summaryboyk.server = {\n\tactive count = 1\n\tpid = 4242\n\tpath = /x\n}\n"
	if got := parsePID(out); got != 4242 {
		t.Fatalf("parsePID = %d", got)
	}
	if got := parsePID("no pid here"); got != 0 {
		t.Fatalf("parsePID missing = %d", got)
	}
}

func TestUninstallRemovesFiles(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(BinaryPath(home)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(BinaryPath(home), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(PlistPath(home)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PlistPath(home), []byte("plist"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(LogDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(StdoutLogPath(home), []byte("log"), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls []string
	m := &Manager{Home: home, UID: 501, Run: func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}}
	if err := m.Uninstall(false); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if len(calls) == 0 || !strings.Contains(calls[0], "bootout gui/501/"+Label) {
		t.Fatalf("expected bootout call, got %v", calls)
	}
	if _, err := os.Stat(BinaryPath(home)); !os.IsNotExist(err) {
		t.Errorf("binary still exists")
	}
	if _, err := os.Stat(PlistPath(home)); !os.IsNotExist(err) {
		t.Errorf("plist still exists")
	}
	if _, err := os.Stat(LogDir(home)); err != nil {
		t.Errorf("logs should be kept without purge: %v", err)
	}
	if err := m.Uninstall(true); err != nil {
		t.Fatalf("Uninstall purge: %v", err)
	}
	if _, err := os.Stat(LogDir(home)); !os.IsNotExist(err) {
		t.Errorf("logs should be removed with purge")
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestInstallAndStatusWithStub(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "summaryboyk")
	if err := os.WriteFile(src, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)

	var calls []string
	healthy := false
	m := &Manager{
		Home: home, UID: 501,
		Run: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if len(args) >= 2 && args[0] == "bootstrap" {
				healthy = true
			}
			if len(args) >= 2 && args[0] == "print" {
				return "pid = 777\n", nil
			}
			return "", nil
		},
		Probe: func(host string, port int) error {
			if !healthy {
				return errors.New("connection refused")
			}
			return nil
		},
		HealthTimeout: 200 * time.Millisecond,
		PortWait:      200 * time.Millisecond,
	}

	res, err := m.Install(src, Spec{Home: home, Provider: "deepseek", Host: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if res.PID != 777 {
		t.Errorf("PID = %d", res.PID)
	}
	data, err := os.ReadFile(res.BinaryPath)
	if err != nil || string(data) != "#!/bin/sh\n" {
		t.Fatalf("binary copy wrong: %v %q", err, data)
	}
	if _, err := os.Stat(res.PlistPath); err != nil {
		t.Fatalf("plist missing: %v", err)
	}
	if _, err := os.Stat(res.StdoutLog); err != nil {
		if !os.IsNotExist(err) {
			t.Fatalf("unexpected log error: %v", err)
		}
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"bootout gui/501/" + Label, "bootstrap gui/501", res.PlistPath, "print gui/501/" + Label} {
		if !strings.Contains(joined, want) {
			t.Errorf("launchctl calls missing %q:\n%s", want, joined)
		}
	}

	st := m.Status("127.0.0.1", port)
	if !st.BinaryInstalled || !st.PlistPresent || !st.Loaded || !st.Healthy || st.PID != 777 {
		t.Errorf("unexpected status: %+v", st)
	}
}

func TestInstallFailsWhenHealthNeverComes(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "summaryboyk")
	if err := os.WriteFile(src, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	var bootedOut bool
	m := &Manager{
		Home: home, UID: 501,
		Run: func(name string, args ...string) (string, error) {
			if len(args) >= 2 && args[0] == "bootout" {
				bootedOut = true
			}
			return "", nil
		},
		Probe: func(host string, port int) error {
			return errors.New("connection refused")
		},
		HealthTimeout: 150 * time.Millisecond,
		PortWait:      200 * time.Millisecond,
	}
	if _, err := m.Install(src, Spec{Home: home, Port: port}); err == nil {
		t.Fatal("expected install to fail when health check never passes")
	}
	if !bootedOut {
		t.Error("expected bootout after failed health check")
	}
}

func TestInstallFailsWhenPortOccupied(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "summaryboyk")
	if err := os.WriteFile(src, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &Manager{
		Home: home, UID: 501,
		Run:           func(name string, args ...string) (string, error) { return "", nil },
		Probe:         func(host string, port int) error { return nil },
		PortWait:      150 * time.Millisecond,
		HealthTimeout: 150 * time.Millisecond,
	}
	_, err = m.Install(src, Spec{Home: home, Port: port})
	if err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("expected port-in-use error, got %v", err)
	}
}
