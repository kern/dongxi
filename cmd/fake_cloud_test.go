package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

// testCloudEnv makes the test binary act as the dongxi CLI, with Things Cloud
// requests sent to the given URL. The stdio tests start the test binary this
// way, so they cover the real server process and the commands it starts.
const testCloudEnv = "DONGXI_TEST_CLOUD"

func TestMain(m *testing.M) {
	if cloud := os.Getenv(testCloudEnv); cloud != "" {
		redirectRequests(cloud)
		os.Exit(Execute())
	}
	os.Exit(runTests(m))
}

// runTests gives the tests their own home directory, so none of them can read
// or change the real config and cache.
func runTests(m *testing.M) int {
	home, err := os.MkdirTemp("", "dongxi-test")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	os.Setenv("HOME", home)
	return m.Run()
}

// redirectRequests sends all HTTP requests to the server at cloud and returns
// a function that undoes this.
func redirectRequests(cloud string) func() {
	target, err := url.Parse(cloud)
	if err != nil {
		panic(err)
	}
	orig := http.DefaultTransport
	http.DefaultTransport = redirectTransport{target, orig}
	return func() { http.DefaultTransport = orig }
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

// fakeCloud is an in-memory Things Cloud account.
type fakeCloud struct {
	mu     sync.Mutex
	key    string
	items  []map[string]any
	fail   string // Requests whose path contains this get a server error.
	calls  int
	before func(path string) // Runs before each request is handled.
}

func (f *fakeCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	path := r.URL.Path
	if f.before != nil {
		f.before(path)
	}
	switch {
	case f.fail != "" && strings.Contains(path, f.fail):
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	case strings.HasSuffix(path, "/own-history-key/reset"):
		f.key, f.items = f.key+"-reset", nil
		reply(dongxi.ResetResponse{NewHistoryKey: f.key})
	case strings.Contains(path, "/account/"):
		reply(dongxi.Account{HistoryKey: f.key, Email: "test@example.com"})
	case strings.HasSuffix(path, "/items"):
		start, _ := strconv.Atoi(r.URL.Query().Get("start-index"))
		reply(map[string]any{"items": f.items[min(start, len(f.items)):]})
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

// startCloud points this process at a fake Things Cloud and gives the test an
// empty home directory.
func startCloud(t *testing.T, items ...map[string]any) *fakeCloud {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	cloud := &fakeCloud{key: "key", items: items}
	server := httptest.NewServer(cloud)
	t.Cleanup(server.Close)
	t.Cleanup(redirectRequests(server.URL))
	return cloud
}
