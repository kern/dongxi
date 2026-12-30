package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

const (
	mcpCommandTimeout = 2 * time.Minute
	mcpMaxOutputBytes = 1 << 20
)

const mcpInstructions = `dongxi reads and edits the user's Things to-dos through Things Cloud.
Start with get_summary for areas, projects, tags, and today's tasks. Use list_tasks or query_items to find UUIDs before editing.
Prefer batch_update when changing several items: it validates every operation and applies them in one commit. Use its dry_run option to preview.
Dates are YYYY-MM-DD. In edit_item, move_item, and batch_update, omit a field to leave it unchanged and pass "" to clear it.`

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run an MCP server over stdio",
	Long: `Run a Model Context Protocol server over stdin and stdout.

The server uses the credentials saved by 'dongxi login'. MCP clients start it
for you; for example, with Claude Code:

  claude mcp add dongxi -- dongxi mcp

With --skip-sync, reads use only the local cache. With --sync, every tool call
contacts Things Cloud first.

Login, history reset, emptying the trash, tag deletion, and file export are not
available as tools.`,
	Args: cobra.NoArgs,
	RunE: runMCP,
}

func init() {
	rootCmd.AddCommand(mcpCmd)
}

// mcpTransport creates the server transport. Tests replace this.
var mcpTransport = func() mcp.Transport { return &mcp.StdioTransport{} }

func runMCP(cmd *cobra.Command, args []string) error {
	runner := &mcpRunner{exec: execSelf, skipSync: flagSkipSync, forceSync: flagSync}
	return newMCPServer(runner).Run(cmd.Context(), mcpTransport())
}

// cliCall is one dongxi invocation made on behalf of a tool call.
type cliCall struct {
	args  []string
	stdin []byte
}

// mcpRunner runs dongxi commands for tool calls. Commands run one at a time
// because they share the cache file and commit against the latest server index.
type mcpRunner struct {
	exec      func(ctx context.Context, call cliCall) ([]byte, error)
	skipSync  bool
	forceSync bool

	mu sync.Mutex
	// dirty is set once a write is attempted. Commands do not add their own
	// commits to the cache, so the next command must sync to see them.
	dirty bool
}

func (r *mcpRunner) run(ctx context.Context, call cliCall, write bool) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}

	syncing := !r.skipSync && (r.forceSync || r.dirty)
	global := []string{"--json"}
	if r.skipSync {
		global = append(global, "--skip-sync")
	} else if syncing {
		global = append(global, "--sync")
	}
	call.args = append(global, call.args...)

	// Finish a started command even if the client cancels: killing it could
	// truncate the cache or leave the outcome of a commit unknown.
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpCommandTimeout)
	defer cancel()
	out, err := r.exec(runCtx, call)
	if write {
		r.dirty = true
	} else if syncing && err == nil {
		r.dirty = false
	}
	if err != nil {
		return "", err
	}
	if len(out) > mcpMaxOutputBytes {
		note := "narrow the filters and try again"
		if write {
			note = "the change was applied"
		}
		return "", fmt.Errorf("result is too large to return (%d bytes): %s", len(out), note)
	}
	return strings.TrimSpace(string(out)), nil
}

// osExecutable finds the running executable. Tests replace this.
var osExecutable = os.Executable

// execSelf runs this executable as a child process. That keeps command output
// off the protocol stream and gives each call fresh flag values.
func execSelf(ctx context.Context, call cliCall) ([]byte, error) {
	exe, err := osExecutable()
	if err != nil {
		return nil, fmt.Errorf("find dongxi executable: %w", err)
	}
	return execCLI(ctx, exe, call)
}

func execCLI(ctx context.Context, exe string, call cliCall) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	c := exec.CommandContext(ctx, exe, call.args...)
	c.Stdin = bytes.NewReader(call.stdin)
	c.Stdout = &stdout
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("dongxi did not finish: %w", ctx.Err())
		}
		if msg := cliErrorMessage(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("run dongxi: %w", err)
	}
	return stdout.Bytes(), nil
}

// cliErrorMessage extracts the error from cobra's stderr, dropping usage text.
func cliErrorMessage(stderr string) string {
	msg, _, _ := strings.Cut(stderr, "\nUsage:")
	return strings.TrimSpace(strings.TrimPrefix(msg, "Error: "))
}

func mcpVersion(info *debug.BuildInfo, ok bool) string {
	if !ok || info.Main.Version == "" {
		return "dev"
	}
	return info.Main.Version
}

// cliArgs builds a command line. Values use --name=value, and positional
// arguments follow "--", so input that starts with a dash is never a flag.
type cliArgs []string

func (a *cliArgs) str(name, value string) {
	if value != "" {
		*a = append(*a, "--"+name+"="+value)
	}
}

func (a *cliArgs) opt(name string, value *string) {
	if value != nil {
		*a = append(*a, "--"+name+"="+*value)
	}
}

func (a *cliArgs) flag(name string, value bool) {
	if value {
		*a = append(*a, "--"+name)
	}
}

func (a cliArgs) with(positional ...string) cliCall {
	return cliCall{args: append(append(a, "--"), positional...)}
}

// toolKind sets a tool's annotations and whether it changes Things data.
type toolKind int

const (
	toolRead toolKind = iota
	toolAdd
	toolChange
)

// enums maps a property name to its allowed values. "items.name" addresses a
// property of the objects in the tool's array input.
type enums map[string][]any

func inputSchema[In any](allowed enums) *jsonschema.Schema {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	for name, values := range allowed {
		props := schema.Properties
		if array, field, nested := strings.Cut(name, "."); nested {
			props = props[array].Items.Properties
			name = field
		}
		props[name].Enum = values
	}
	return schema
}

func addCLITool[In any](s *mcp.Server, r *mcpRunner, kind toolKind, name, description string, allowed enums, build func(In) (cliCall, error)) {
	destructive := kind == toolChange
	openWorld := false
	tool := &mcp.Tool{
		Name:        name,
		Description: description,
		InputSchema: inputSchema[In](allowed),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    kind == toolRead,
			DestructiveHint: &destructive,
			OpenWorldHint:   &openWorld,
		},
	}
	mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		call, err := build(in)
		if err != nil {
			return nil, nil, err
		}
		out, err := r.run(ctx, call, kind != toolRead)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil, nil
	})
}

func newMCPServer(r *mcpRunner) *mcp.Server {
	s := mcp.NewServer(
		&mcp.Implementation{Name: "dongxi", Title: "Things (dongxi)", Version: mcpVersion(debug.ReadBuildInfo())},
		&mcp.ServerOptions{Instructions: mcpInstructions, Capabilities: &mcp.ServerCapabilities{}},
	)
	addMCPReadTools(s, r)
	addMCPWriteTools(s, r)
	return s
}

// joinList joins values for a comma-separated flag, which cannot escape commas.
func joinList(field string, values []string) (string, error) {
	for _, v := range values {
		if strings.Contains(v, ",") {
			return "", fmt.Errorf("%s entry %q must not contain a comma", field, v)
		}
	}
	return strings.Join(values, ","), nil
}

func batchCall(ops []batchOp, dryRun bool) (cliCall, error) {
	if len(ops) == 0 {
		return cliCall{}, errors.New("operations must not be empty")
	}
	stdin, err := json.Marshal(ops)
	args := cliArgs{"batch"}
	args.flag("dry-run", dryRun)
	return cliCall{args: args, stdin: stdin}, err
}
