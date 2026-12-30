package cmd

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

func login(t *testing.T) {
	t.Helper()
	runText(t, loginCmd, nil, map[string]string{"email": "test@example.com", "password": "secret"})
}

func setFlag(t *testing.T, flag *bool) {
	t.Helper()
	*flag = true
	t.Cleanup(func() { *flag = false })
}

func checkError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want %q", err, want)
	}
}

func configFile(t *testing.T, name string) string {
	t.Helper()
	dir, err := dongxi.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, name)
}

func TestLoadStateSyncsWithCloud(t *testing.T) {
	cloud := startCloud(t, makeTask("t1", "One"))
	load := func() (tasks, calls int) {
		t.Helper()
		before := cloud.calls
		s, _, key, err := loadState()
		if err != nil {
			t.Fatal(err)
		}
		if key != cloud.key {
			t.Errorf("history key = %q, want %q", key, cloud.key)
		}
		return len(s.items), cloud.calls - before
	}

	_, _, _, err := loadState()
	checkError(t, err, "not logged in")
	login(t)

	if tasks, _ := load(); tasks != 1 {
		t.Errorf("first load has %d tasks, want 1", tasks)
	}
	cloud.items = append(cloud.items, makeTask("t2", "Two"))
	if tasks, calls := load(); tasks != 1 || calls != 0 {
		t.Errorf("load within the sync interval: %d tasks, %d requests", tasks, calls)
	}
	setFlag(t, &flagSync)
	if tasks, _ := load(); tasks != 2 {
		t.Errorf("forced sync has %d tasks, want 2", tasks)
	}
	// A new history key means the cached history no longer applies.
	cloud.key, cloud.items = "other", []map[string]any{makeTask("t3", "Three")}
	if tasks, _ := load(); tasks != 1 {
		t.Errorf("after a reset there are %d tasks, want 1", tasks)
	}
}

func TestSyncWithCloud(t *testing.T) {
	cloud := startCloud(t, makeTask("t1", "One"))
	_, err := syncer.Sync()
	checkError(t, err, "not logged in")
	login(t)

	checkSync := func(cached, added, total int) {
		t.Helper()
		got := runRows[SyncOutput](t, syncCmd, nil, nil)
		if got.CachedItems != cached || got.NewItems != added || got.TotalItems != total {
			t.Errorf("sync = %+v, want %d cached, %d new, %d total", got, cached, added, total)
		}
	}
	checkSync(0, 1, 1)
	checkSync(1, 0, 1)
	cloud.items = append(cloud.items, makeTask("t2", "Two"))
	checkSync(1, 1, 2)
	cloud.key = "other"
	checkSync(0, 2, 2)
}

func TestCloudErrors(t *testing.T) {
	cloud := startCloud(t)
	login(t)
	loaders := map[string]func() error{
		"load": func() error { _, _, _, err := loadState(); return err },
		"sync": func() error { _, err := syncer.Sync(); return err },
	}
	for name, load := range loaders {
		t.Run(name, func(t *testing.T) {
			cloud.fail = "/account/"
			checkError(t, load(), "fetch account")
			cloud.fail = "/items"
			checkError(t, load(), "fetch history")
			cloud.fail = ""

			// A directory in place of the cache file cannot be read.
			if err := os.Mkdir(configFile(t, "history.json"), 0o700); err != nil {
				t.Fatal(err)
			}
			checkError(t, load(), "load cache")
			if err := os.Remove(configFile(t, "history.json")); err != nil {
				t.Fatal(err)
			}
		})
	}

	if err := os.WriteFile(configFile(t, "history.json"), []byte("{}"), 0o400); err != nil {
		t.Fatal(err)
	}
	checkError(t, loaders["sync"](), "write cache")

	setFlag(t, &flagSkipSync)
	checkError(t, loaders["load"](), "no cached data")
}

func TestLoadStateSkipSync(t *testing.T) {
	cloud := startCloud(t, makeTask("t1", "One"))
	login(t)
	runText(t, syncCmd, nil, nil)
	setFlag(t, &flagSkipSync)
	before := cloud.calls
	if rows := runRows[[]ItemOutput](t, listCmd, nil, nil); len(rows) != 1 || cloud.calls != before {
		t.Errorf("%d tasks, %d requests", len(rows), cloud.calls-before)
	}
}

func TestResetWithCloud(t *testing.T) {
	startCloud(t, makeTask("t1", "One"))
	login(t)
	runText(t, resetCmd, nil, map[string]string{"yes": "true"})
	if cfg, err := dongxi.LoadConfig(); err != nil || cfg.HistoryKey != "key-reset" {
		t.Errorf("config = %+v, %v", cfg, err)
	}

	if err := os.Chmod(configFile(t, "config.json"), 0o400); err != nil {
		t.Fatal(err)
	}
	checkError(t, runWithFlags(t, resetCmd, nil, map[string]string{"yes": "true"}), "local config was not updated")
}

func TestExecuteExitCode(t *testing.T) {
	setupMockState(t, nil)
	t.Cleanup(func() { rootCmd.SetArgs(nil) })
	rootCmd.SetArgs([]string{"areas"})
	if code := Execute(); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	rootCmd.SetArgs([]string{"no-such-command"})
	if code := Execute(); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}

func TestBatchStdinError(t *testing.T) {
	setStdin(t, "")
	os.Stdin.Close()
	checkError(t, runBatch(batchCmd, nil), "read stdin")
}

func TestExportCSVInvalidRepeatRule(t *testing.T) {
	items := []ItemOutput{{RepeatRule: map[string]any{"fa": math.NaN()}}}
	checkError(t, writeCSV(&strings.Builder{}, items), "unsupported value")
}

func TestRunMCPOverStdin(t *testing.T) {
	setStdin(t, "")
	mcpCmd.SetContext(context.Background())
	if out := captureStdout(t, func() {
		if err := runMCP(mcpCmd, nil); err != nil {
			t.Error(err)
		}
	}); out != "" {
		t.Errorf("output = %q", out)
	}
}

func TestExecSelf(t *testing.T) {
	cs := connectMCP(t, &mcpRunner{exec: execSelf})
	orig := osExecutable
	t.Cleanup(func() { osExecutable = orig })

	osExecutable = func() (string, error) { return "/bin/echo", nil }
	if text, isErr := callMCP(t, cs, "list_areas", nil); isErr || text != "--json areas" {
		t.Errorf("result = %q, error = %v", text, isErr)
	}
	osExecutable = func() (string, error) { return "", errors.New("gone") }
	if text, isErr := callMCP(t, cs, "list_areas", nil); !isErr || text != "find dongxi executable: gone" {
		t.Errorf("result = %q, error = %v", text, isErr)
	}
}

// Things stores 0 for a fixed schedule and 1 for repeating after completion.
func TestRepeatTypeValues(t *testing.T) {
	for name, want := range map[string]int{"fixed": 0, "completion": 1} {
		mock := setupMockState(t, []map[string]any{makeTask("task", "Task")})
		runText(t, repeatCmd, []string{"task"}, map[string]string{"every": "1 weekly", "type": name})
		rule := mock.lastCommit["task"].P[dongxi.FieldRepeatRule].(map[string]any)
		if rule[dongxi.RepeatType] != want {
			t.Errorf("%s is stored as %v, want %d", name, rule[dongxi.RepeatType], want)
		}
	}
}
