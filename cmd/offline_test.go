package cmd

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

func TestOfflineDiagnostics(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setupMockStateErr(t, os.ErrPermission)
	setupMockSyncerErr(t, os.ErrPermission)
	savedSkip, savedJSON := flagSkipSync, flagJSON
	t.Cleanup(func() { flagSkipSync, flagJSON = savedSkip, savedJSON })
	flagSkipSync = true

	if err := runInfo(nil, nil); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("missing config: got %v", err)
	}
	if err := dongxi.SaveConfig(&dongxi.Config{Email: "test@example.com"}); err != nil {
		t.Fatal(err)
	}

	check := func(run func(*cobra.Command, []string) error, fragments ...string) {
		t.Helper()
		output, err := captureOfflineOutput(run)
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range fragments {
			if !strings.Contains(output, fragment) {
				t.Errorf("expected %q in %q", fragment, output)
			}
		}
	}
	flagJSON = false
	check(runInfo, "test@example.com", "Using cached data.")
	if err := dongxi.SaveCache(&dongxi.Cache{HistoryKey: "local", ItemCount: 2, LastSyncUnix: 1}); err != nil {
		t.Fatal(err)
	}
	check(runInfo, "Last sync:", "1970-01-01T00:00:01Z")
	check(runSync, "Total records:", "Using cached data.")
	flagJSON = true
	check(runInfo, `"cached_only": true`, `"history_key": "local"`)
	check(runSync, `"cached_only": true`, `"total_items": 2`)

	path, err := dongxi.CachePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(*cobra.Command, []string) error{"info": runInfo, "sync": runSync} {
		if err := run(nil, nil); err == nil || !strings.Contains(err.Error(), "read cache") {
			t.Errorf("%s: expected cache read error, got %v", name, err)
		}
	}
}

func captureOfflineOutput(run func(*cobra.Command, []string) error) (string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()

	stdout := os.Stdout
	os.Stdout = w
	err = run(nil, nil)
	os.Stdout = stdout
	w.Close()
	if err != nil {
		return "", err
	}
	var output strings.Builder
	_, err = io.Copy(&output, r)
	return output.String(), err
}
