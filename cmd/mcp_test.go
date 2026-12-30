package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectMCP serves r over an in-memory transport and returns a client session.
func connectMCP(t *testing.T, r *mcpRunner) *mcp.ClientSession {
	t.Helper()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(r).Connect(context.Background(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); ss.Wait() })
	return cs
}

func callMCP(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: got %d content blocks, want 1", name, len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

type object = map[string]any

func TestMCPToolCommands(t *testing.T) {
	tests := []struct {
		tool  string
		in    object
		want  []string
		stdin string
	}{
		{tool: "get_summary", want: []string{"summary"}},
		{tool: "list_tasks", in: object{"filter": "today", "project": "P", "area": "A", "tag": "T"},
			want: []string{"list", "--filter=today", "--project=P", "--area=A", "--tag=T"}},
		{tool: "query_items", want: []string{"query"}},
		{tool: "query_items", in: object{
			"pattern": "-x", "field": "title", "type": "task", "status": "any", "destination": "today",
			"area": "A", "project": "P", "tag": "T",
			"scheduled_after": "2026-01-01", "scheduled_before": "2026-01-02",
			"deadline_after": "2026-01-03", "deadline_before": "2026-01-04",
			"created_after": "2026-01-05", "created_before": "2026-01-06",
			"closed_after": "2026-01-07", "closed_before": "2026-01-08",
			"has_notes": true, "has_checklist": true, "has_tags": true, "has_deadline": true,
			"no_area": true, "no_project": true, "no_tags": true, "repeating": true,
			"overdue": true, "due_soon": true, "include_trashed": true, "count": true},
			want: []string{"query", "--field=title", "--type=task", "--status=any", "--destination=today",
				"--area=A", "--project=P", "--tag=T",
				"--scheduled-after=2026-01-01", "--scheduled-before=2026-01-02",
				"--deadline-after=2026-01-03", "--deadline-before=2026-01-04",
				"--created-after=2026-01-05", "--created-before=2026-01-06",
				"--closed-after=2026-01-07", "--closed-before=2026-01-08",
				"--has-notes", "--has-checklist", "--has-tags", "--has-deadline",
				"--no-area", "--no-project", "--no-tags", "--repeating",
				"--overdue", "--due-soon", "--include-trashed", "--count", "--", "-x"}},
		{tool: "get_item", in: object{"uuid": "U"}, want: []string{"show", "--", "U"}},
		{tool: "list_projects", in: object{"filter": "open", "area": "A"}, want: []string{"projects", "--filter=open", "--area=A"}},
		{tool: "list_areas", want: []string{"areas"}},
		{tool: "list_tags", want: []string{"tags"}},
		{tool: "list_upcoming", want: []string{"upcoming"}},
		{tool: "list_logbook", want: []string{"logbook"}},
		{tool: "list_logbook", in: object{"limit": 0, "closed_after": "2026-01-01", "closed_before": "2026-02-01", "group_by": "area"},
			want: []string{"logbook", "--limit=0", "--closed-after=2026-01-01", "--closed-before=2026-02-01", "--group-by=area"}},
		{tool: "create_item", in: object{
			"title": "--json", "type": "task", "notes": "N", "destination": "today", "evening": true,
			"area": "A", "project": "P", "heading": "H", "scheduled": "2026-01-01", "deadline": "2026-01-02",
			"tags": []string{"T1", "T2"}, "checklist": []string{"a", "b"}},
			want: []string{"create", "--title=--json", "--type=task", "--note=N", "--destination=today", "--evening",
				"--area=A", "--project=P", "--heading=H", "--scheduled=2026-01-01", "--deadline=2026-01-02",
				"--tags=T1,T2", "--checklist=a,b"}},
		{tool: "create_area", in: object{"title": "X"}, want: []string{"create-area", "--title=X"}},
		{tool: "create_tag", in: object{"title": "X", "shortcut": "x"}, want: []string{"create-tag", "--title=X", "--shortcut=x"}},
		{tool: "duplicate_item", in: object{"uuid": "U"}, want: []string{"duplicate", "--", "U"}},
		{tool: "add_checklist_item", in: object{"task_uuid": "U", "title": "--a, b"}, want: []string{"checklist", "add", "--", "U", "--a, b"}},
		{tool: "edit_item", in: object{"uuid": "U"}, want: []string{"edit", "--", "U"}},
		{tool: "edit_item", in: object{"uuid": "U", "title": "X", "notes": "", "scheduled": "", "deadline": "2026-01-01", "evening": false},
			want: []string{"edit", "--title=X", "--note=", "--scheduled=", "--deadline=2026-01-01", "--evening=false", "--", "U"}},
		{tool: "move_item", in: object{"uuid": "U", "area": "", "project": "P", "heading": "H", "destination": "evening"},
			want: []string{"move", "--area=", "--project=P", "--heading=H", "--destination=evening", "--", "U"}},
		{tool: "set_status", in: object{"uuids": []string{"U", "V"}, "status": "completed"}, want: []string{"complete", "--", "U", "V"}},
		{tool: "set_status", in: object{"uuids": []string{"U"}, "status": "cancelled"}, want: []string{"cancel", "--", "U"}},
		{tool: "set_status", in: object{"uuids": []string{"U"}, "status": "completed", "open_todos": "cancel"}, want: []string{"complete", "--open-todos=cancel", "--", "U"}},
		{tool: "set_status", in: object{"uuids": []string{"U"}, "status": "open"}, want: []string{"reopen", "--", "U"}},
		{tool: "trash_items", in: object{"uuids": []string{"U"}}, want: []string{"trash", "--", "U"}},
		{tool: "restore_items", in: object{"uuids": []string{"U"}}, want: []string{"untrash", "--", "U"}},
		{tool: "batch_update", in: object{"dry_run": true, "operations": []object{
			{"op": "move", "uuid": "U", "area": "", "destination": "someday"}, {"op": "tag", "uuid": "U", "tag": "T"}}},
			want:  []string{"batch", "--dry-run"},
			stdin: `[{"op":"move","uuid":"U","area":"","destination":"someday"},{"op":"tag","uuid":"U","tag":"T"}]`},
		{tool: "set_repeat", in: object{"uuid": "U", "every": "2 weekly", "type": "completion", "days": "mon,wed", "end_date": "2026-12-31", "end_count": 3},
			want: []string{"repeat", "--every=2 weekly", "--type=completion", "--days=mon,wed", "--end-date=2026-12-31", "--end-count=3", "--", "U"}},
		{tool: "reorder_item", in: object{"uuid": "U", "after": "A", "before": "B", "top": true, "bottom": true, "today": true},
			want: []string{"reorder", "--after=A", "--before=B", "--top", "--bottom", "--today", "--", "U"}},
		{tool: "edit_checklist_item", in: object{"uuid": "U", "title": "X"}, want: []string{"checklist", "edit", "--", "U", "X"}},
		{tool: "complete_checklist_item", in: object{"uuid": "U"}, want: []string{"checklist", "complete", "--", "U"}},
		{tool: "remove_checklist_item", in: object{"uuid": "U"}, want: []string{"checklist", "remove", "--", "U"}},
	}

	var got cliCall
	cs := connectMCP(t, &mcpRunner{exec: func(_ context.Context, call cliCall) ([]byte, error) {
		got = call
		return []byte("{}\n"), nil
	}})

	tested := map[string]bool{}
	for _, tt := range tests {
		tested[tt.tool] = true
		t.Run(tt.tool, func(t *testing.T) {
			got = cliCall{}
			if text, isErr := callMCP(t, cs, tt.tool, tt.in); isErr || text != "{}" {
				t.Fatalf("result = %q, error = %v", text, isErr)
			}
			// Skip the global flags, which TestMCPRunnerSync covers.
			args := got.args
			for len(args) > 0 && strings.HasPrefix(args[0], "--") {
				args = args[1:]
			}
			if !reflect.DeepEqual([]string(args), tt.want) {
				t.Errorf("args = %q\nwant   %q", args, tt.want)
			}
			if string(got.stdin) != tt.stdin {
				t.Errorf("stdin = %s, want %s", got.stdin, tt.stdin)
			}

			// The command and every flag must exist in the real CLI.
			command, rest, err := rootCmd.Find(tt.want)
			if err != nil || command == rootCmd {
				t.Fatalf("no command for %q: %v", tt.want, err)
			}
			for _, arg := range rest {
				if arg == "--" {
					break
				}
				name, _, _ := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
				if command.Flags().Lookup(name) == nil {
					t.Errorf("%s has no --%s flag", command.Name(), name)
				}
			}
		})
	}

	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if !tested[tool.Name] {
			t.Errorf("tool %s has no test case", tool.Name)
		}
		if tool.Description == "" {
			t.Errorf("tool %s has no description", tool.Name)
		}
		readOnly := strings.HasPrefix(tool.Name, "get_") || strings.HasPrefix(tool.Name, "list_") || strings.HasPrefix(tool.Name, "query_")
		if tool.Annotations.ReadOnlyHint != readOnly {
			t.Errorf("tool %s: readOnlyHint = %v", tool.Name, tool.Annotations.ReadOnlyHint)
		}
	}
}

func TestMCPRejectsInvalidInput(t *testing.T) {
	cs := connectMCP(t, &mcpRunner{exec: func(context.Context, cliCall) ([]byte, error) {
		t.Error("command ran despite invalid input")
		return nil, nil
	}})
	tests := []struct {
		name, tool string
		in         object
	}{
		{"missing required", "get_item", object{}},
		{"unknown property", "get_item", object{"uuid": "U", "extra": 1}},
		{"wrong type", "get_item", object{"uuid": 1}},
		{"bad enum", "list_tasks", object{"filter": "nope"}},
		{"bad nested enum", "batch_update", object{"operations": []object{{"op": "delete", "uuid": "U"}}}},
		{"empty batch", "batch_update", object{"operations": []object{}}},
		{"comma in tags", "create_item", object{"title": "X", "tags": []string{"a,b"}}},
		{"comma in checklist", "create_item", object{"title": "X", "checklist": []string{"a,b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tt.tool, Arguments: tt.in})
			if err == nil && !res.IsError {
				t.Error("invalid input was accepted")
			}
		})
	}
}

func TestMCPRunnerSync(t *testing.T) {
	var got []string
	var fail error
	newRunner := func(r *mcpRunner) *mcpRunner {
		r.exec = func(_ context.Context, call cliCall) ([]byte, error) {
			got = call.args
			return nil, fail
		}
		return r
	}
	step := func(t *testing.T, r *mcpRunner, write bool, err error, want ...string) {
		t.Helper()
		fail = err
		if _, gotErr := r.run(context.Background(), cliCall{args: []string{"x"}}, write); !errors.Is(gotErr, err) {
			t.Fatalf("error = %v, want %v", gotErr, err)
		}
		if want = append(want, "x"); !reflect.DeepEqual(got, want) {
			t.Fatalf("args = %q, want %q", got, want)
		}
	}
	boom := errors.New("boom")

	t.Run("syncs after a write until a read succeeds", func(t *testing.T) {
		r := newRunner(&mcpRunner{})
		step(t, r, false, nil, "--json")
		step(t, r, true, nil, "--json")
		step(t, r, true, nil, "--json", "--sync")
		step(t, r, false, boom, "--json", "--sync")
		step(t, r, false, nil, "--json", "--sync")
		step(t, r, false, nil, "--json")
	})
	t.Run("a failed write may still have committed", func(t *testing.T) {
		r := newRunner(&mcpRunner{})
		step(t, r, true, boom, "--json")
		step(t, r, false, nil, "--json", "--sync")
	})
	t.Run("skip-sync never syncs", func(t *testing.T) {
		r := newRunner(&mcpRunner{skipSync: true})
		step(t, r, true, nil, "--json", "--skip-sync")
		step(t, r, false, nil, "--json", "--skip-sync")
	})
	t.Run("sync always syncs", func(t *testing.T) {
		r := newRunner(&mcpRunner{forceSync: true})
		step(t, r, false, nil, "--json", "--sync")
		step(t, r, false, nil, "--json", "--sync")
	})
}

func TestMCPRunnerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runs := 0
	r := &mcpRunner{exec: func(runCtx context.Context, _ cliCall) ([]byte, error) {
		runs++
		cancel()
		return []byte("done"), runCtx.Err()
	}}
	if out, err := r.run(ctx, cliCall{}, true); err != nil || out != "done" {
		t.Errorf("a started command must finish: %q, %v", out, err)
	}
	if _, err := r.run(ctx, cliCall{}, true); !errors.Is(err, context.Canceled) || runs != 1 {
		t.Errorf("a cancelled call must not start: %v, runs = %d", err, runs)
	}
}

func TestMCPRunnerOutputLimit(t *testing.T) {
	r := &mcpRunner{exec: func(context.Context, cliCall) ([]byte, error) { return make([]byte, mcpMaxOutputBytes+1), nil }}
	if _, err := r.run(context.Background(), cliCall{}, false); err == nil || !strings.Contains(err.Error(), "narrow the filters") {
		t.Errorf("read error = %v", err)
	}
	if _, err := r.run(context.Background(), cliCall{}, true); err == nil || !strings.Contains(err.Error(), "was applied") {
		t.Errorf("write error = %v", err)
	}
}

func TestExecCLI(t *testing.T) {
	script := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+`case "$1" in
echo) cat; echo noise >&2 ;;
usage) printf 'Error: bad thing\nUsage:\n  dongxi x\n\nbad thing\n' >&2; exit 1 ;;
quiet) exit 3 ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if out, err := execCLI(ctx, script, cliCall{args: []string{"echo"}, stdin: []byte("hi")}); err != nil || string(out) != "hi" {
		t.Errorf("echo = %q, %v", out, err)
	}
	if _, err := execCLI(ctx, script, cliCall{args: []string{"usage"}}); err == nil || err.Error() != "bad thing" {
		t.Errorf("usage error = %v", err)
	}
	if _, err := execCLI(ctx, script, cliCall{args: []string{"quiet"}}); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("quiet error = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := execCLI(cancelled, script, cliCall{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v", err)
	}
}

func TestMCPVersion(t *testing.T) {
	info := &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}
	if got := mcpVersion(info, true); got != "v1.2.3" {
		t.Errorf("got %q", got)
	}
	if got := mcpVersion(nil, false); got != "dev" {
		t.Errorf("got %q", got)
	}
}

func TestInputSchemaPanicsOnUnsupportedType(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected a panic")
		}
	}()
	inputSchema[struct{ C chan int }](nil)
}

func TestRunMCP(t *testing.T) {
	serverSide, clientSide := mcp.NewInMemoryTransports()
	orig := mcpTransport
	mcpTransport = func() mcp.Transport { return serverSide }
	t.Cleanup(func() { mcpTransport = orig })

	mcpCmd.SetContext(context.Background())
	done := make(chan error, 1)
	go func() { done <- runMCP(mcpCmd, nil) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs.Close()
	if err := <-done; err != nil {
		t.Errorf("runMCP = %v", err)
	}
}
