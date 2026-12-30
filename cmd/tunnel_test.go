package cmd

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

const (
	testTunnelID  = "tunnel_0123456789abcdef0123456789abcdef"
	healthyTunnel = `{"components":{"control-plane":{"status":"ok","details":{"last_success":"2026-01-01T00:00:00Z"}}}}`
	refusedTunnel = `{"components":{"control-plane":{"status":"degraded","details":{"http_status":401}}}}`
	newTunnel     = `{"components":{"control-plane":{"status":"unknown"}}}`
)

// fakeLaunchctl stands in for launchctl. A job is loaded while $FAKE/loaded
// exists. Loading it writes the health address, as tunnel-client does.
const fakeLaunchctl = `#!/bin/sh
echo "$@" >> "$FAKE/calls"
case "$1" in
print) [ -e "$FAKE/loaded" ] ;;
bootstrap)
  [ -e "$FAKE/refuse" ] && { echo "refused"; exit 5; }
  echo > "$FAKE/loaded"
  echo "$FAKE_HEALTH" > "$HOME/.config/dongxi/tunnel.url" ;;
bootout) [ -e "$FAKE/stuck" ] || rm "$FAKE/loaded" ;;
esac
`

// tunnelMac is a fake Mac with a login, launchctl, and tunnel-client.
type tunnelMac struct {
	t      *testing.T
	dir    string // state of the fake launchctl
	home   string
	files  tunnelFiles
	health string // response of the fake tunnel-client
}

func startTunnelMac(t *testing.T) *tunnelMac {
	t.Helper()
	mac := &tunnelMac{t: t, dir: t.TempDir(), home: t.TempDir(), health: healthyTunnel}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, mac.health)
	}))
	t.Cleanup(server.Close)
	bin := t.TempDir()
	mac.write(filepath.Join(bin, "launchctl"), fakeLaunchctl)
	mac.write(filepath.Join(bin, "tunnel-client"), "#!/bin/sh\n")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("HOME", mac.home)
	t.Setenv("FAKE", mac.dir)
	t.Setenv("FAKE_HEALTH", server.URL)

	origOS, origTerminal, origHidden := hostOS, stdinIsTerminal, readHidden
	origConnect, origStop, origStep := tunnelConnectTimeout, tunnelStopTimeout, tunnelWaitStep
	origID, origJSON := flagTunnelID, flagJSON
	t.Cleanup(func() {
		hostOS, stdinIsTerminal, readHidden = origOS, origTerminal, origHidden
		tunnelConnectTimeout, tunnelStopTimeout, tunnelWaitStep = origConnect, origStop, origStep
		flagTunnelID, flagJSON = origID, origJSON
	})
	hostOS = "darwin"
	stdinIsTerminal = func() bool { return false }
	tunnelConnectTimeout, tunnelStopTimeout, tunnelWaitStep = 50*time.Millisecond, 50*time.Millisecond, time.Millisecond
	flagTunnelID, flagJSON = testTunnelID, false

	if err := dongxi.SaveConfig(&dongxi.Config{Email: "a@example.com"}); err != nil {
		t.Fatal(err)
	}
	files, err := findTunnelFiles()
	if err != nil {
		t.Fatal(err)
	}
	mac.files = files
	return mac
}

func (m *tunnelMac) write(path, data string) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		m.t.Fatal(err)
	}
}

func (m *tunnelMac) read(path string) string {
	m.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		m.t.Fatal(err)
	}
	return string(data)
}

// block puts a directory that is not empty at path, so it cannot be replaced.
func (m *tunnelMac) block(path string) {
	m.t.Helper()
	_ = os.Remove(path)
	m.write(filepath.Join(path, "file"), "")
}

func (m *tunnelMac) run(run func(*cobra.Command, []string) error, stdin string) (string, error) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := run(cmd, nil)
	return out.String(), err
}

func (m *tunnelMac) install(key string) {
	m.t.Helper()
	if _, err := m.run(runTunnelInstall, key); err != nil {
		m.t.Fatal(err)
	}
}

func wantTunnelError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to contain %q", err, want)
	}
}

func TestTunnelLifecycle(t *testing.T) {
	mac := startTunnelMac(t)
	if out, err := mac.run(runTunnelStatus, ""); err != nil || !strings.Contains(out, "not installed") {
		t.Fatalf("status before install = %q, %v", out, err)
	}

	out, err := mac.run(runTunnelInstall, "sk-first\n")
	if err != nil || !strings.Contains(out, "The tunnel is connected") {
		t.Fatalf("install = %q, %v", out, err)
	}
	if strings.Contains(out, "sk-first") {
		t.Error("install printed the API key")
	}
	if key := mac.read(mac.files.key); key != "sk-first" {
		t.Errorf("saved key = %q", key)
	}
	for _, path := range []string{mac.files.key, mac.files.config, mac.files.log} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Errorf("%s: mode %v, %v; want 0600", path, info.Mode(), err)
		}
	}
	config := mac.read(mac.files.config)
	if !strings.Contains(config, testTunnelID) || !strings.Contains(config, `"file:`+mac.files.key+`"`) || strings.Contains(config, "sk-first") {
		t.Errorf("config = %s", config)
	}
	if plist := mac.read(mac.files.plist); !strings.Contains(plist, "/tunnel-client</string>") || strings.Contains(plist, "sk-first") {
		t.Errorf("plist = %s", plist)
	}
	if out, err := mac.run(runTunnelStatus, ""); err != nil || !strings.Contains(out, "running and connected") {
		t.Errorf("status = %q, %v", out, err)
	}

	// A second install stops the first, and keeps the key if none is given.
	mac.install("")
	if key := mac.read(mac.files.key); key != "sk-first" {
		t.Errorf("key after second install = %q", key)
	}
	if calls := mac.read(filepath.Join(mac.dir, "calls")); strings.Count(calls, "bootstrap") != 2 || strings.Count(calls, "bootout") != 1 {
		t.Errorf("launchctl calls = %s", calls)
	}

	if out, err := mac.run(runTunnelUninstall, ""); err != nil || !strings.Contains(out, "Removed") {
		t.Fatalf("uninstall = %q, %v", out, err)
	}
	for _, path := range []string{mac.files.key, mac.files.config, mac.files.url, mac.files.log, mac.files.plist} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s still exists", path)
		}
	}
	if _, err := dongxi.LoadConfig(); err != nil {
		t.Errorf("uninstall removed the login: %v", err)
	}
	if out, err := mac.run(runTunnelUninstall, ""); err != nil || !strings.Contains(out, "not installed") {
		t.Errorf("second uninstall = %q, %v", out, err)
	}
}

func TestTunnelJSON(t *testing.T) {
	mac := startTunnelMac(t)
	flagJSON = true
	for _, step := range []struct {
		run  func(*cobra.Command, []string) error
		want string
	}{
		{runTunnelInstall, `"connected": true`},
		{runTunnelStatus, `"running": true`},
		{runTunnelUninstall, `"uninstalled": true`},
		{runTunnelStatus, `"installed": false`},
	} {
		out := captureStdout(t, func() {
			if _, err := mac.run(step.run, "sk-key"); err != nil {
				t.Error(err)
			}
		})
		if !strings.Contains(out, step.want) {
			t.Errorf("output = %s, want %s", out, step.want)
		}
	}
}

func TestTunnelKeyFromTerminal(t *testing.T) {
	mac := startTunnelMac(t)
	stdinIsTerminal = func() bool { return true }
	readHidden = func() ([]byte, error) { return []byte("sk-typed"), nil }
	mac.install("")
	if key := mac.read(mac.files.key); key != "sk-typed" {
		t.Errorf("key = %q", key)
	}
	readHidden = func() ([]byte, error) { return nil, errors.New("interrupted") }
	_, err := mac.run(runTunnelInstall, "")
	wantTunnelError(t, err, "interrupted")
}

func TestTunnelStdinHelpers(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	orig := os.Stdin
	os.Stdin = file
	defer func() { os.Stdin = orig }()
	if stdinIsTerminal() {
		t.Error("the null device is not a terminal")
	}
	if _, err := readHidden(); err == nil {
		t.Error("reading a hidden line from the null device should fail")
	}
}

func TestTunnelInstallRefuses(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(*tunnelMac)
		want    string
	}{
		"other systems": {func(*tunnelMac) { hostOS = "linux" }, "only works on macOS"},
		"no home":       {func(m *tunnelMac) { m.t.Setenv("HOME", "") }, "find home directory"},
		"bad ID":        {func(*tunnelMac) { flagTunnelID = "tunnel_short" }, "invalid tunnel ID"},
		"no login": {func(m *tunnelMac) {
			_ = os.Remove(filepath.Join(m.home, ".config", "dongxi", "config.json"))
		}, "not logged in"},
		"no tunnel-client": {func(m *tunnelMac) { m.t.Setenv("PATH", m.dir) }, "brew install"},
		"no executable": {func(m *tunnelMac) {
			orig := osExecutable
			osExecutable = func() (string, error) { return "", errors.New("gone") }
			m.t.Cleanup(func() { osExecutable = orig })
		}, "find dongxi executable"},
		"unreadable saved key": {func(m *tunnelMac) { m.block(m.files.key) }, "read saved API key"},
		"no key":               {func(*tunnelMac) {}, "no API key given"},
	} {
		t.Run(name, func(t *testing.T) {
			mac := startTunnelMac(t)
			test.prepare(mac)
			_, err := mac.run(runTunnelInstall, "")
			wantTunnelError(t, err, test.want)
			if mac.files.installed() {
				t.Error("the login item was installed")
			}
		})
	}
}

func TestTunnelInstallFailures(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(*tunnelMac)
		want    string
	}{
		"launchd refuses": {func(m *tunnelMac) { m.write(filepath.Join(m.dir, "refuse"), "") }, "refused"},
		"old tunnel does not stop": {func(m *tunnelMac) {
			m.write(filepath.Join(m.dir, "loaded"), "")
			m.write(filepath.Join(m.dir, "stuck"), "")
		}, "did not stop"},
		"file cannot be replaced":  {func(m *tunnelMac) { m.block(m.files.config) }, "replace tunnel file"},
		"directory cannot be made": {func(m *tunnelMac) { m.write(filepath.Join(m.home, "Library"), "") }, "create directory"},
		"key refused":              {func(m *tunnelMac) { m.health = refusedTunnel }, "HTTP status 401"},
		"no answer":                {func(m *tunnelMac) { m.health = newTunnel }, "no answer from OpenAI"},
	} {
		t.Run(name, func(t *testing.T) {
			mac := startTunnelMac(t)
			test.prepare(mac)
			_, err := mac.run(runTunnelInstall, "sk-key")
			wantTunnelError(t, err, test.want)
		})
	}
}

func TestWriteTunnelFileError(t *testing.T) {
	err := writeTunnelFile(filepath.Join(t.TempDir(), strings.Repeat("x", 300)), nil, 0600)
	wantTunnelError(t, err, "tunnel file")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	wantTunnelError(t, writeTunnelFile(filepath.Join(dir, "file"), nil, 0600), "write tunnel file")
}

func TestTunnelStatusProblems(t *testing.T) {
	mac := startTunnelMac(t)
	mac.install("sk-key")
	check := func(want string) {
		t.Helper()
		out, err := mac.run(runTunnelStatus, "")
		if err != nil || !strings.Contains(out, "not connected: "+want) {
			t.Errorf("status = %q, %v; want %q", out, err, want)
		}
	}
	mac.health = refusedTunnel
	check("OpenAI answered with HTTP status 401")
	mac.health = "not JSON"
	check("tunnel-client is not running")
	mac.write(mac.files.url, "http://127.0.0.1:1")
	check("tunnel-client is not running")
	_ = os.Remove(mac.files.url)
	check("tunnel-client is not running")

	hostOS = "linux"
	_, err := mac.run(runTunnelStatus, "")
	wantTunnelError(t, err, "only works on macOS")
}

func TestTunnelUninstallFailures(t *testing.T) {
	mac := startTunnelMac(t)
	mac.install("sk-key")
	mac.write(filepath.Join(mac.dir, "stuck"), "")
	_, err := mac.run(runTunnelUninstall, "")
	wantTunnelError(t, err, "did not stop")
	if !mac.files.installed() {
		t.Error("the files of a running tunnel were removed")
	}

	_ = os.Remove(filepath.Join(mac.dir, "stuck"))
	mac.block(mac.files.log)
	_, err = mac.run(runTunnelUninstall, "")
	wantTunnelError(t, err, "remove tunnel file")

	hostOS = "linux"
	_, err = mac.run(runTunnelUninstall, "")
	wantTunnelError(t, err, "only works on macOS")
}

func TestTunnelFilesQuoteSpecialCharacters(t *testing.T) {
	files := tunnelFiles{key: `/a "b"/key`, config: "/a & b/<c>", url: "/u", log: "/l"}
	config := string(tunnelConfig(files, testTunnelID, "/it's here/dongxi"))
	for _, want := range []string{`command: "'/it'\\''s here/dongxi' mcp"`, `api_key: "file:/a \"b\"/key"`} {
		if !strings.Contains(config, want) {
			t.Errorf("config does not contain %s:\n%s", want, config)
		}
	}
	if plist := string(tunnelPlist(files, "/client")); !strings.Contains(plist, "<string>/a &amp; b/&lt;c&gt;</string>") {
		t.Errorf("plist = %s", plist)
	}
}
