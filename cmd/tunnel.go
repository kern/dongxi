package cmd

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// tunnelLabel identifies the login item to launchd.
const tunnelLabel = "io.github.kern.dongxi.tunnel"

var flagTunnelID string

// Tests replace these.
var (
	hostOS          = runtime.GOOS
	stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	readHidden      = func() ([]byte, error) { return term.ReadPassword(int(os.Stdin.Fd())) }
	// OpenAI holds each request open for 30 seconds if there is nothing to do.
	// Only then is it clear that the first one worked.
	tunnelConnectTimeout = 45 * time.Second
	tunnelStopTimeout    = 20 * time.Second
	tunnelWaitStep       = 250 * time.Millisecond
)

var tunnelIDPattern = regexp.MustCompile(`^tunnel_([a-z0-9]{4}_)?[a-z0-9]{32}$`)

var tunnelCmd = &cobra.Command{
	Use:   "tunnel",
	Short: "Connect the MCP server to ChatGPT (macOS)",
	Long: `Connect the MCP server to ChatGPT through OpenAI's Secure MCP Tunnel.

ChatGPT cannot start programs on your Mac. OpenAI's tunnel-client can: it runs
'dongxi mcp' and passes requests from ChatGPT to it. 'dongxi tunnel install'
sets it up as a login item, so it runs in the background.

This is optional. MCP clients on this computer can run 'dongxi mcp' directly.`,
}

var tunnelInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Run the tunnel in the background and at login",
	Long: `Run the tunnel in the background now and each time you log in.

First, install tunnel-client:

  brew install openai/tools/tunnel-client

Then create a tunnel and a restricted API key with the Tunnels permissions
Read and Use:

  https://platform.openai.com/settings/organization/tunnels
  https://platform.openai.com/settings/organization/api-keys

The command asks for the API key, or reads it from standard input. It is saved
as plain text in ~/.config/dongxi/tunnel.key, which only your user can read.

To replace the key or the tunnel, run the command again. Leave the key empty to
keep the saved one.

While the tunnel runs, ChatGPT can use every tool of the MCP server, including
the ones that change your to-dos. You can turn off tools in ChatGPT.`,
	Args: cobra.NoArgs,
	RunE: runTunnelInstall,
}

var tunnelStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show whether the tunnel is running and connected",
	Args:  cobra.NoArgs,
	RunE:  runTunnelStatus,
}

var tunnelUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Stop the tunnel and remove the login item and saved key",
	Args:  cobra.NoArgs,
	RunE:  runTunnelUninstall,
}

func init() {
	tunnelInstallCmd.Flags().StringVar(&flagTunnelID, "tunnel-id", "", "ID of the tunnel, starting with tunnel_ (required)")
	_ = tunnelInstallCmd.MarkFlagRequired("tunnel-id")
	tunnelCmd.AddCommand(tunnelInstallCmd, tunnelStatusCmd, tunnelUninstallCmd)
	rootCmd.AddCommand(tunnelCmd)
}

// tunnelFiles are the files that belong to the login item.
type tunnelFiles struct {
	key    string // OpenAI API key
	config string // tunnel-client profile
	url    string // address of tunnel-client's health server, written by it
	log    string
	plist  string // launchd job
}

func findTunnelFiles() (tunnelFiles, error) {
	if hostOS != "darwin" {
		return tunnelFiles{}, errors.New("dongxi tunnel only works on macOS. On other systems, use tunnel-client directly with the command 'dongxi mcp'")
	}
	dir, err := dongxi.ConfigDir()
	if err != nil {
		return tunnelFiles{}, err
	}
	home := filepath.Dir(filepath.Dir(dir))
	return tunnelFiles{
		key:    filepath.Join(dir, "tunnel.key"),
		config: filepath.Join(dir, "tunnel.yaml"),
		url:    filepath.Join(dir, "tunnel.url"),
		log:    filepath.Join(dir, "tunnel.log"),
		plist:  filepath.Join(home, "Library", "LaunchAgents", tunnelLabel+".plist"),
	}, nil
}

func (f tunnelFiles) installed() bool {
	_, err := os.Stat(f.plist)
	return err == nil
}

func runTunnelInstall(cmd *cobra.Command, args []string) error {
	files, err := findTunnelFiles()
	if err != nil {
		return err
	}
	if !tunnelIDPattern.MatchString(flagTunnelID) {
		return fmt.Errorf("invalid tunnel ID %q: copy the whole ID, starting with tunnel_", flagTunnelID)
	}
	if _, err := dongxi.LoadConfig(); err != nil {
		return err
	}
	client, err := exec.LookPath("tunnel-client")
	if err != nil {
		return errors.New("tunnel-client is not installed. Run 'brew install openai/tools/tunnel-client' first")
	}
	self, err := osExecutable()
	if err != nil {
		return fmt.Errorf("find dongxi executable: %w", err)
	}
	key, err := readTunnelKey(cmd, files.key)
	if err != nil {
		return err
	}

	cmd.SilenceUsage = true
	if err := stopTunnel(); err != nil {
		return err
	}
	// A leftover address could belong to another program by now.
	_ = os.Remove(files.url)
	for _, file := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{files.key, []byte(key), 0600},
		{files.config, tunnelConfig(files, flagTunnelID, self), 0600},
		{files.log, nil, 0600},
		{files.plist, tunnelPlist(files, client), 0644},
	} {
		if err := writeTunnelFile(file.path, file.data, file.mode); err != nil {
			return err
		}
	}
	if err := launchctl("bootstrap", launchdDomain(), files.plist); err != nil {
		return fmt.Errorf("start the login item: %w", err)
	}

	fmt.Fprintln(cmd.ErrOrStderr(), "Connecting to OpenAI. This can take up to 45 seconds...")
	status := waitForTunnel(files)
	if !status.Connected {
		return fmt.Errorf("the login item is installed, but the tunnel is not connected: %s. Check the tunnel ID, the API key, and your network, then run this command again. Log: %s", status.Problem, files.log)
	}
	if flagJSON {
		return printJSON(status)
	}
	fmt.Fprint(cmd.OutOrStdout(), `The tunnel is connected. It starts again each time you log in.

Next, in ChatGPT on the web:
  1. Open https://chatgpt.com/plugins, select +, then "Add custom MCP server".
  2. Under Connection, choose Tunnel and select your tunnel.
  3. Choose "No authentication", then create and install the plugin.
  4. Turn off the tools that you do not want ChatGPT to use.
`)
	return nil
}

func runTunnelStatus(cmd *cobra.Command, args []string) error {
	files, err := findTunnelFiles()
	if err != nil {
		return err
	}
	status := readTunnelStatus(files)
	if flagJSON {
		return printJSON(status)
	}
	out := cmd.OutOrStdout()
	if !status.Installed {
		fmt.Fprintln(out, "The tunnel is not installed. See 'dongxi tunnel install --help'.")
		return nil
	}
	if status.Connected {
		fmt.Fprintln(out, "The tunnel is running and connected to OpenAI.")
	} else {
		fmt.Fprintf(out, "The tunnel is not connected: %s.\n", status.Problem)
	}
	fmt.Fprintf(out, "Log: %s\n", files.log)
	return nil
}

func runTunnelUninstall(cmd *cobra.Command, args []string) error {
	files, err := findTunnelFiles()
	if err != nil {
		return err
	}
	cmd.SilenceUsage = true
	wasInstalled := files.installed()
	if err := stopTunnel(); err != nil {
		return err
	}
	// The plist goes last, so a failed uninstall can be repeated.
	for _, path := range []string{files.key, files.config, files.url, files.log, files.plist} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove tunnel file: %w", err)
		}
	}
	if flagJSON {
		return printJSON(map[string]bool{"uninstalled": wasInstalled})
	}
	if !wasInstalled {
		fmt.Fprintln(cmd.OutOrStdout(), "The tunnel is not installed.")
		return nil
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Removed the login item and the saved API key.\nThe tunnel and the key still exist at OpenAI. Delete them there if you no longer need them.")
	return nil
}

// readTunnelKey asks for the API key without showing it, or reads it from
// standard input. An empty key means the saved one.
func readTunnelKey(cmd *cobra.Command, saved string) (string, error) {
	var data []byte
	var err error
	if stdinIsTerminal() {
		fmt.Fprint(cmd.ErrOrStderr(), "OpenAI API key (hidden, or press Return to keep the saved key): ")
		data, err = readHidden()
		fmt.Fprintln(cmd.ErrOrStderr())
	} else {
		data, err = io.ReadAll(cmd.InOrStdin())
	}
	if err != nil {
		return "", fmt.Errorf("read API key: %w", err)
	}
	if key := strings.TrimSpace(string(data)); key != "" {
		return key, nil
	}
	data, err = os.ReadFile(saved)
	if os.IsNotExist(err) {
		return "", errors.New("no API key given")
	}
	if err != nil {
		return "", fmt.Errorf("read saved API key: %w", err)
	}
	return string(data), nil
}

// writeTunnelFile replaces a file, so that it always gets the given mode.
func writeTunnelFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("replace tunnel file: %w", err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		return fmt.Errorf("write tunnel file: %w", err)
	}
	return nil
}

// tunnelConfig returns the tunnel-client profile.
func tunnelConfig(files tunnelFiles, id, self string) []byte {
	// tunnel-client splits the command like a shell does.
	command := "'" + strings.ReplaceAll(self, "'", `'\''`) + "' mcp"
	return fmt.Appendf(nil, `# Written by 'dongxi tunnel install'.
config_version: 1
control_plane:
  base_url: "https://api.openai.com"
  tunnel_id: %s
  api_key: %s
health:
  listen_addr: "127.0.0.1:0"
  url_file: %s
log:
  level: warn
  format: json
mcp:
  commands:
    - channel: main
      command: %s
`, yamlString(id), yamlString("file:"+files.key), yamlString(files.url), yamlString(command))
}

// yamlString quotes a string for YAML, which accepts JSON strings.
func yamlString(s string) string {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	// A string can always be encoded.
	_ = enc.Encode(s)
	return strings.TrimSpace(out.String())
}

// tunnelPlist returns the launchd job that keeps tunnel-client running.
func tunnelPlist(files tunnelFiles, client string) []byte {
	text := func(s string) string {
		var out bytes.Buffer
		// Writing to a buffer cannot fail.
		_ = xml.EscapeText(&out, []byte(s))
		return "<string>" + out.String() + "</string>"
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	%s
	<key>ProgramArguments</key>
	<array>
		%s
		<string>run</string>
		<string>--profile-file</string>
		%s
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	%s
	<key>StandardErrorPath</key>
	%s
</dict>
</plist>
`, text(tunnelLabel), text(client), text(files.config), text(files.log), text(files.log))
}

func launchdDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func launchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// stopTunnel stops the login item if it is loaded, and waits until it is gone:
// launchd refuses to load a job that is still stopping.
func stopTunnel() error {
	service := launchdDomain() + "/" + tunnelLabel
	if launchctl("print", service) != nil {
		return nil
	}
	err := launchctl("bootout", service)
	for deadline := time.Now().Add(tunnelStopTimeout); time.Now().Before(deadline); time.Sleep(tunnelWaitStep) {
		if launchctl("print", service) != nil {
			return nil
		}
	}
	return errors.Join(errors.New("the tunnel did not stop"), err)
}

// tunnelStatus is what 'dongxi tunnel status' reports.
type tunnelStatus struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Connected bool   `json:"connected"`
	Problem   string `json:"problem,omitempty"`

	refused bool // OpenAI does not accept the key or tunnel, so waiting is pointless
}

func waitForTunnel(files tunnelFiles) tunnelStatus {
	deadline := time.Now().Add(tunnelConnectTimeout)
	for {
		status := readTunnelStatus(files)
		if status.Connected || status.refused || time.Now().After(deadline) {
			return status
		}
		time.Sleep(tunnelWaitStep)
	}
}

// readTunnelStatus asks tunnel-client whether it reaches OpenAI. Its "ready"
// state is not enough, because that is also true when OpenAI refuses the key.
func readTunnelStatus(files tunnelFiles) tunnelStatus {
	status := tunnelStatus{Installed: files.installed()}
	if !status.Installed {
		return status
	}
	status.Problem = "tunnel-client is not running"
	address, err := os.ReadFile(files.url)
	if err != nil {
		return status
	}
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(strings.TrimSpace(string(address)) + "/health?details=true")
	if err != nil {
		return status
	}
	defer resp.Body.Close()
	var health struct {
		Components map[string]struct {
			Status  string `json:"status"`
			Details struct {
				LastSuccess string `json:"last_success"`
				HTTPStatus  int    `json:"http_status"`
			} `json:"details"`
		} `json:"components"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		return status
	}
	status.Running = true
	openAI := health.Components["control-plane"]
	switch {
	case openAI.Status == "ok" && openAI.Details.LastSuccess != "":
		status.Connected, status.Problem = true, ""
	case openAI.Details.HTTPStatus != 0:
		code := openAI.Details.HTTPStatus
		status.Problem = fmt.Sprintf("OpenAI answered with HTTP status %d", code)
		status.refused = code == http.StatusBadRequest || code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusNotFound
	default:
		status.Problem = "no answer from OpenAI yet"
	}
	return status
}
