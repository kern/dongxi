package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// testCloudEnv makes the test binary act as the dongxi CLI, with Things Cloud
// requests sent to the given URL. The stdio tests start the test binary this
// way, so they cover the real server process and the commands it starts.
const testCloudEnv = "DONGXI_TEST_CLOUD"

func TestMain(m *testing.M) {
	if cloud := os.Getenv(testCloudEnv); cloud != "" {
		target, err := url.Parse(cloud)
		if err != nil {
			panic(err)
		}
		http.DefaultTransport = redirectTransport{target, http.DefaultTransport}
		Execute()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type redirectTransport struct {
	target *url.URL
	next   http.RoundTripper
}

func (r redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.target.Scheme, r.target.Host
	return r.next.RoundTrip(req)
}

// fakeCloud is an in-memory Things Cloud history.
type fakeCloud struct {
	mu    sync.Mutex
	items []map[string]any
}

func (f *fakeCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	switch path := r.URL.Path; {
	case strings.Contains(path, "/account/"):
		reply(dongxi.Account{HistoryKey: "key"})
	case strings.HasSuffix(path, "/items"):
		start, _ := strconv.Atoi(r.URL.Query().Get("start-index"))
		reply(dongxi.HistoryItems{Items: f.items[min(start, len(f.items)):]})
	case strings.HasSuffix(path, "/commit"):
		if r.URL.Query().Get("ancestor-index") != strconv.Itoa(len(f.items)) {
			http.Error(w, "stale ancestor index", http.StatusConflict)
			return
		}
		var item map[string]any
		if err := json.NewDecoder(r.Body).Decode(&item); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.items = append(f.items, item)
		reply(dongxi.CommitResponse{ServerHeadIndex: len(f.items)})
	default:
		reply(dongxi.HistoryInfo{LatestServerIndex: len(f.items)})
	}
}

// mcpCommand returns a command that runs "dongxi mcp" as a real process with
// its own home directory and a fake Things Cloud holding items.
func mcpCommand(t *testing.T, items ...map[string]any) *exec.Cmd {
	t.Helper()
	cloud := httptest.NewServer(&fakeCloud{items: items})
	t.Cleanup(cloud.Close)
	home := t.TempDir()
	configDir := filepath.Join(home, ".config", "dongxi")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"email":"test@example.com","password":"secret"}`)
	if err := os.WriteFile(filepath.Join(configDir, "config.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "mcp")
	cmd.Env = append(os.Environ(), "HOME="+home, testCloudEnv+"="+cloud.URL)
	return cmd
}

func connectStdio(t *testing.T, items ...map[string]any) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(ctx, &mcp.CommandTransport{Command: mcpCommand(t, items...)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// callJSON calls a tool that must succeed and decodes its JSON result.
func callJSON[T any](t *testing.T, cs *mcp.ClientSession, name string, args object) T {
	t.Helper()
	text, isErr := callMCP(t, cs, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, text)
	}
	var v T
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%s returned invalid JSON: %v\n%s", name, err, text)
	}
	return v
}

// TestMCPStdioProtocol checks the raw bytes on stdin and stdout, without
// relying on the SDK's client.
func TestMCPStdioProtocol(t *testing.T) {
	t.Parallel()
	cmd := mcpCommand(t, makeTask("task-1", "Buy milk"))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(time.Minute, func() { cmd.Process.Kill() })
	defer watchdog.Stop()
	lines := bufio.NewReader(stdout)

	request := func(id int, method, params string) object {
		t.Helper()
		fmt.Fprintf(stdin, `{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`+"\n", id, method, params)
		line, err := lines.ReadBytes('\n')
		if err != nil {
			t.Fatalf("%s: %v\nstderr: %s", method, err, stderr.String())
		}
		var msg object
		if err := json.Unmarshal(line, &msg); err != nil {
			t.Fatalf("%s: stdout is not one JSON message per line: %q", method, line)
		}
		if msg["jsonrpc"] != "2.0" || msg["id"] != float64(id) {
			t.Fatalf("%s: bad envelope: %s", method, line)
		}
		return msg
	}

	init := request(1, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}`)["result"].(object)
	if init["protocolVersion"] != "2025-06-18" {
		t.Errorf("protocolVersion = %v", init["protocolVersion"])
	}
	if name := init["serverInfo"].(object)["name"]; name != "dongxi" {
		t.Errorf("server name = %v", name)
	}
	if init["capabilities"].(object)["tools"] == nil {
		t.Error("tools capability is missing")
	}
	fmt.Fprintln(stdin, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	if res := request(2, "ping", `{}`); res["error"] != nil {
		t.Errorf("ping = %v", res)
	}
	tools := request(3, "tools/list", `{}`)["result"].(object)["tools"].([]any)
	if len(tools) == 0 {
		t.Error("no tools listed")
	}
	for _, tool := range tools {
		if schema := tool.(object)["inputSchema"].(object); schema["type"] != "object" {
			t.Errorf("%v: schema type = %v", tool.(object)["name"], schema["type"])
		}
	}
	res := request(4, "tools/call", `{"name":"list_tasks","arguments":{}}`)["result"].(object)
	if text := res["content"].([]any)[0].(object)["text"].(string); !strings.Contains(text, "Buy milk") {
		t.Errorf("list_tasks = %s", text)
	}
	// A failing command prints usage text; none of it may reach stdout.
	res = request(5, "tools/call", `{"name":"get_item","arguments":{"uuid":"missing"}}`)["result"].(object)
	if text := res["content"].([]any)[0].(object)["text"]; res["isError"] != true || text != `no item found matching "missing"` {
		t.Errorf("get_item error = %v", res)
	}
	if e, _ := request(6, "no/such/method", `{}`)["error"].(object); e["code"] != float64(-32601) {
		t.Errorf("unknown method error = %v", e)
	}
	if e, _ := request(7, "tools/call", `{"name":"no_such_tool","arguments":{}}`)["error"].(object); e["code"] != float64(-32602) {
		t.Errorf("unknown tool error = %v", e)
	}

	stdin.Close()
	if extra, _ := lines.ReadString(0); extra != "" {
		t.Errorf("unexpected output: %q", extra)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("server did not exit cleanly when stdin closed: %v\n%s", err, stderr.String())
	}
}

func TestMCPStdioReadsItsOwnWrites(t *testing.T) {
	t.Parallel()
	cs := connectStdio(t, makeTag("tag-1", "One"), makeTag("tag-2", "Two"))

	created := callJSON[CreateOutput](t, cs, "create_item", object{
		"title": "--help me", "notes": "line 1\nline \"2\" 东西", "checklist": []string{"first", "second"}})
	item := callJSON[object](t, cs, "get_item", object{"uuid": created.UUID})
	if item["title"] != "--help me" || item["notes"] != "line 1\nline \"2\" 东西" {
		t.Errorf("created item = %v", item)
	}

	// Each batch rewrites the whole tag list, so stale state would drop tag-1.
	for _, tag := range []string{"tag-1", "tag-2"} {
		callJSON[BatchOutput](t, cs, "batch_update", object{"operations": []object{{"op": "tag", "uuid": created.UUID, "tag": tag}}})
	}
	for _, tag := range []string{"tag-1", "tag-2"} {
		if tasks := callJSON[[]object](t, cs, "list_tasks", object{"tag": tag}); len(tasks) != 1 {
			t.Errorf("tasks tagged %s = %v", tag, tasks)
		}
	}

	callJSON[object](t, cs, "edit_item", object{"uuid": created.UUID, "title": "Renamed", "notes": ""})
	item = callJSON[object](t, cs, "get_item", object{"uuid": created.UUID})
	if notes, _ := item["notes"].(string); item["title"] != "Renamed" || notes != "" {
		t.Errorf("edited item = %v", item)
	}

	callJSON[object](t, cs, "set_status", object{"uuids": []string{created.UUID}, "status": "completed"})
	if tasks := callJSON[[]object](t, cs, "list_tasks", nil); len(tasks) != 0 {
		t.Errorf("inbox after completing = %v", tasks)
	}
}

func TestMCPStdioBatchIsAtomic(t *testing.T) {
	t.Parallel()
	cs := connectStdio(t, makeTask("task-1", "Original"))
	edit := object{"op": "edit", "uuid": "task-1", "title": "Changed"}

	preview := callJSON[BatchOutput](t, cs, "batch_update", object{"dry_run": true, "operations": []object{edit}})
	if !preview.DryRun {
		t.Error("dry_run was ignored")
	}
	if text, isErr := callMCP(t, cs, "batch_update", object{"operations": []object{edit, {"op": "complete", "uuid": "missing"}}}); !isErr {
		t.Errorf("batch with a missing item succeeded: %s", text)
	}
	if item := callJSON[object](t, cs, "get_item", object{"uuid": "task-1"}); item["title"] != "Original" {
		t.Errorf("title = %v, want it unchanged", item["title"])
	}
}

func TestMCPStdioConcurrentWrites(t *testing.T) {
	t.Parallel()
	cs := connectStdio(t, makeTask("task-0", "Seed"))
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "create_item", Arguments: object{"title": fmt.Sprintf("Task %d", i)}})
			if err != nil || res.IsError {
				t.Errorf("create %d: %v, %+v", i, err, res)
			}
		})
	}
	wg.Wait()
	if tasks := callJSON[[]object](t, cs, "list_tasks", nil); len(tasks) != 6 {
		t.Errorf("got %d tasks, want 6", len(tasks))
	}
}
