package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

func testStore(t *testing.T) *store {
	t.Helper()
	st, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.close)
	return st
}

func rawCommits(t *testing.T, commits ...map[string]any) []json.RawMessage {
	t.Helper()
	var raw []json.RawMessage
	for _, commit := range commits {
		data, err := json.Marshal(commit)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, data)
	}
	return raw
}

func modify(uuid string, fields map[string]any) map[string]any {
	return map[string]any{uuid: map[string]any{"t": 1.0, "e": "Task6", "p": fields}}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// checkStore verifies that the history file has exactly these commits, and that
// the index matches a replay of them.
func checkStore(t *testing.T, st *store, commits []map[string]any) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(string(readFile(t, st.path(historyFile)))), "\n")[1:]
	if len(lines) != len(commits) {
		t.Fatalf("history has %d commits, want %d", len(lines), len(commits))
	}
	for i, line := range lines {
		var got map[string]any
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatal(err)
		}
		if want := asCommit(t, commits[i]); !reflect.DeepEqual(got, want) {
			t.Errorf("commit %d = %v, want %v", i, got, want)
		}
	}
	s, meta, err := st.index.load(scope{})
	if err != nil {
		t.Fatal(err)
	}
	var synced []map[string]any
	for _, commit := range commits {
		synced = append(synced, asCommit(t, commit))
	}
	want := replayHistory(synced)
	if meta.commits != len(commits) || len(s.items) != len(want) {
		t.Fatalf("index has %d commits and %d items, want %d and %d", meta.commits, len(s.items), len(commits), len(want))
	}
	for i := range want {
		got, _ := json.Marshal(s.items[i].fields)
		fields, _ := json.Marshal(want[i].fields)
		if s.items[i].uuid != want[i].uuid || !bytes.Equal(got, fields) {
			t.Errorf("item %d = %s %s, want %s %s", i, s.items[i].uuid, got, want[i].uuid, fields)
		}
	}
}

func asCommit(t *testing.T, commit map[string]any) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rawCommits(t, commit)[0], &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestConcurrentProcesses runs many real processes against one account and one
// home directory, while another device changes the same account.
func TestConcurrentProcesses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cloud := &fakeCloud{key: "key", items: []map[string]any{makeProject("p", "Project"), makeTask("t", "Task", inProject("p"))}}
	server := httptest.NewServer(cloud)
	defer server.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		cmd := exec.Command(exe, args...)
		cmd.Env = append(os.Environ(), testCloudEnv+"="+server.URL)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %w\n%s", args, err, out)
		}
		return nil
	}
	if err := run("login", "--email", "test@example.com", "--password", "secret"); err != nil {
		t.Fatal(err)
	}

	const writers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	launch := func(args ...string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := run(args...); err != nil {
				t.Error(err)
			}
		}()
	}
	for i := range writers {
		launch("create", "--title", fmt.Sprintf("New %d", i))
		launch("--sync", "list", "--filter", "all")
		launch("projects")
	}
	close(start)
	wg.Wait()

	if err := run("sync"); err != nil {
		t.Fatal(err)
	}
	if want := 2 + 2*writers; len(cloud.items) != want {
		t.Errorf("cloud has %d commits, want %d", len(cloud.items), want)
	}
	checkStore(t, testStore(t), cloud.items)
}

func TestHistoryOnlyGrows(t *testing.T) {
	cloud := startCloud(t, makeTask("a", "A"), makeTask("b", "B"))
	login(t)
	sync := func() []byte {
		t.Helper()
		if _, err := syncer.Sync(); err != nil {
			t.Fatal(err)
		}
		return readFile(t, configFile(t, historyFile))
	}
	first := sync()
	before, err := os.Stat(configFile(t, historyFile))
	if err != nil {
		t.Fatal(err)
	}

	sync()
	after, err := os.Stat(configFile(t, historyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Error("a sync without changes wrote to the history file")
	}

	cloud.items = append(cloud.items,
		modify("a", map[string]any{"tt": "A2", "ss": 3.0}),
		map[string]any{"b": map[string]any{"t": 2.0, "e": "Task6", "p": map[string]any{}}},
		modify("unknown", map[string]any{"tt": "ignored"}),
		makeTask("c", "C"))
	second := sync()
	after, err = os.Stat(configFile(t, historyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !bytes.HasPrefix(second, first) {
		t.Error("a sync with changes rewrote the history file")
	}
	checkStore(t, testStore(t), cloud.items)
}

func TestStoreRepairs(t *testing.T) {
	cloud := startCloud(t, makeTask("a", "A"), makeTask("b", "B"), modify("a", map[string]any{"tt": "A2"}))
	login(t)
	runText(t, syncCmd, nil, nil)
	history, index := configFile(t, historyFile), configFile(t, indexFile)
	appendTo := func(text string) {
		t.Helper()
		file, err := os.OpenFile(history, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	whole := readFile(t, history)

	for name, damage := range map[string]func(){
		"history written but not indexed": func() {
			// The next step of the interrupted sync never ran.
			added := makeTask("c", "C")
			cloud.items = append(cloud.items, added)
			appendTo(string(rawCommits(t, added)[0]) + "\n")
			whole = readFile(t, history)
		},
		"interrupted write": func() { appendTo(`{"d":{"t":0,"e":"Ta`) },
		"missing index":     func() { os.Remove(index) },
		"damaged index":     func() { os.WriteFile(index, bytes.Repeat([]byte("damage "), 4096), 0o600) },
		"index without items": func() {
			if _, err := testStore(t).index.db.Exec("drop table items"); err != nil {
				t.Fatal(err)
			}
			setFlag(t, &flagSkipSync)
			_, _, _, err := loadState()
			checkError(t, err, "no such table")
			flagSkipSync = false
			added := makeTask("d", "D")
			cloud.items = append(cloud.items, added)
			appendTo(string(rawCommits(t, added)[0]) + "\n")
			whole = readFile(t, history)
		},
		"empty index": func() { os.WriteFile(index, nil, 0o600) },
		"shorter history": func() {
			cloud.items = cloud.items[:2]
			whole = bytes.Join(append(bytes.SplitAfterN(whole, []byte("\n"), 4)[:3], nil), nil)
			os.WriteFile(history, whole, 0o600)
		},
	} {
		damage()
		st := testStore(t)
		checkStore(t, st, cloud.items)
		st.close()
		if !bytes.Equal(readFile(t, history), whole) {
			t.Errorf("%s: the history file changed", name)
		}
	}

	// Damage that cannot be repaired says what to do.
	appendTo("not json\n")
	_, err := openStore()
	checkError(t, err, "delete it to download the history again")
	os.WriteFile(history, []byte("not json\n"), 0o600)
	_, err = openStore()
	checkError(t, err, "delete it to download the history again")
	os.Remove(history)
	runText(t, syncCmd, nil, nil)
	checkStore(t, testStore(t), cloud.items)
}

func TestImportOldHistory(t *testing.T) {
	commits := []map[string]any{makeTask("a", "A"), makeTask("b", "B")}
	cloud := startCloud(t, append(commits, makeTask("c", "C"))...)
	login(t)
	old := configFile(t, legacyFile)
	data, err := json.Marshal(map[string]any{"history_key": "key", "item_count": 2, "items": commits})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, data, 0o600); err != nil {
		t.Fatal(err)
	}
	checkStore(t, testStore(t), commits)
	if got := runRows[SyncOutput](t, syncCmd, nil, nil); got.CachedItems != 2 || got.NewItems != 1 {
		t.Errorf("sync after the import = %+v", got)
	}
	checkStore(t, testStore(t), cloud.items)
	if !bytes.Equal(readFile(t, old), data) {
		t.Error("the import changed the old file")
	}
}

func TestResetKeepsOldHistory(t *testing.T) {
	cloud := startCloud(t, makeTask("a", "A"))
	login(t)
	runText(t, syncCmd, nil, nil)
	before := readFile(t, configFile(t, historyFile))
	cloud.key, cloud.items = "new", []map[string]any{makeTask("b", "B")}
	runText(t, syncCmd, nil, nil)
	checkStore(t, testStore(t), cloud.items)
	kept, err := filepath.Glob(configFile(t, "history-until-*.jsonl"))
	if err != nil || len(kept) != 1 || !bytes.Equal(readFile(t, kept[0]), before) {
		t.Errorf("kept = %v, %v", kept, err)
	}
}

func TestSyncSkipsAccountRequest(t *testing.T) {
	cloud := startCloud(t, makeTask("a", "A"))
	login(t)
	runText(t, syncCmd, nil, nil)
	var accounts int
	cloud.before = func(path string) {
		if strings.Contains(path, "/account/") {
			accounts++
		}
	}
	client := dongxi.NewClient("test@example.com", "secret")
	check := func(name string, verify bool, want int) {
		t.Helper()
		accounts = 0
		st := testStore(t)
		defer st.close()
		if _, err := st.sync(client, verify); err != nil {
			t.Fatal(err)
		}
		if accounts != want {
			t.Errorf("%s: %d account requests, want %d", name, accounts, want)
		}
	}
	check("recently checked", false, 0)
	check("verify", true, 1)
	if _, err := testStore(t).index.db.Exec("update meta set key_checked = ?", time.Now().Add(-keyCheckInterval).Unix()); err != nil {
		t.Fatal(err)
	}
	check("checked long ago", false, 1)
	check("checked again", false, 0)

	// The server refuses a key that no longer exists.
	refuse := true
	cloud.before = func(path string) {
		accounts += strings.Count(path, "/account/")
		cloud.fail = ""
		if refuse && strings.HasSuffix(path, "/items") {
			refuse, cloud.fail = false, "/items"
		}
	}
	check("refused key", false, 1)
}

// TestChangeDuringSync covers a sync that fetched before a change was sent and
// finishes after it. The next command must still sync.
func TestChangeDuringSync(t *testing.T) {
	startCloud(t, makeTask("a", "A"))
	login(t)
	runText(t, syncCmd, nil, nil)
	st := testStore(t)
	before, err := st.index.meta()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.expire(false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.save(fetched{key: "key", start: 1}, before.writes); err != nil {
		t.Fatal(err)
	}
	if meta, err := st.index.meta(); err != nil || meta.lastSync != 0 {
		t.Errorf("meta = %+v, %v, want no last sync", meta, err)
	}
	if _, err := st.save(fetched{key: "key", start: 1}, before.writes+1); err != nil {
		t.Fatal(err)
	}
	if meta, err := st.index.meta(); err != nil || meta.lastSync == 0 {
		t.Errorf("meta = %+v, %v, want a last sync", meta, err)
	}
}

func TestSaveOverlappingFetches(t *testing.T) {
	startCloud(t)
	st := testStore(t)
	commits := []map[string]any{makeTask("a", "A"), makeTask("b", "B"), makeTask("c", "C")}
	raw := rawCommits(t, commits...)
	for _, got := range []fetched{
		{key: "key", commits: raw[:2]},
		{key: "key", commits: raw},               // Another process also started from nothing.
		{key: "key", start: 1, commits: raw[1:]}, // Everything is saved already.
		{key: "key", commits: raw[:1]},
	} {
		if _, err := st.save(got, 0); err != nil {
			t.Fatal(err)
		}
	}
	checkStore(t, st, commits)

	for _, got := range []fetched{{key: "other", start: 3}, {key: "key", start: 4}} {
		if _, err := st.save(got, 0); !errors.Is(err, errHistoryReplaced) {
			t.Errorf("save %+v: %v", got, err)
		}
	}
	_, err := st.save(fetched{key: "key", start: 3, commits: []json.RawMessage{[]byte("[]")}}, 0)
	checkError(t, err, "read new commit")
}

func TestConflictingChange(t *testing.T) {
	cloud := startCloud(t, makeTask("a", "A"))
	login(t)
	otherDevice := func(nth int) {
		cloud.before = func(path string) {
			if strings.HasSuffix(path, "/commit") {
				if nth--; nth == 0 {
					cloud.items = append(cloud.items, modify("a", map[string]any{"tt": "Changed elsewhere"}))
				}
			}
		}
	}

	otherDevice(1)
	if err := runComplete(completeCmd, []string{"a"}); !errors.Is(err, dongxi.ErrConflict) {
		t.Errorf("error = %v, want a conflict", err)
	}
	if len(cloud.items) != 2 {
		t.Errorf("cloud has %d commits, want 2", len(cloud.items))
	}
	// Running it again works, because the failed change made the next command sync.
	runText(t, completeCmd, []string{"a"}, nil)

	// The second step of create only touches the new item, so it is sent again.
	otherDevice(2)
	runText(t, createCmd, nil, map[string]string{"title": "New"})
	cloud.before = nil
	if rows := runRows[[]ItemOutput](t, searchCmd, []string{"New"}, nil); len(rows) != 1 {
		t.Errorf("found %d new to-dos, want 1", len(rows))
	}

	// With --skip-sync, a change is based on the newest commit instead.
	cloud.items = append(cloud.items, makeTask("b", "B"))
	setFlag(t, &flagSkipSync)
	runText(t, reopenCmd, []string{"a"}, nil)
}

func TestLocks(t *testing.T) {
	startCloud(t, makeTask("a", "A"))
	login(t)
	runText(t, syncCmd, nil, nil)
	orig := lockTimeout
	lockTimeout = 30 * time.Millisecond
	t.Cleanup(func() { lockTimeout = orig })
	hold := func(name string) func() {
		t.Helper()
		lock := flock.New(configFile(t, name))
		if err := lock.Lock(); err != nil {
			t.Fatal(err)
		}
		return func() { lock.Unlock() }
	}
	const waiting = "wait for another dongxi command"

	release := hold("write.lock")
	checkError(t, runComplete(completeCmd, []string{"a"}), waiting)
	runText(t, listCmd, nil, nil) // Reads do not wait for a change.
	release()

	release = hold("history.lock")
	runText(t, listCmd, nil, nil) // Reads do not wait for a sync.
	_, err := syncer.Sync()
	checkError(t, err, waiting)
	if err := os.Remove(configFile(t, indexFile)); err != nil {
		t.Fatal(err)
	}
	_, err = openStore()
	checkError(t, err, waiting)
	(&storeClient{}).expire(false) // Only warns.
	release()
}

func TestScopedLoads(t *testing.T) {
	list := func(p map[string]any) { p[dongxi.FieldDestination] = 1.0 }
	done := func(p map[string]any) { p[dongxi.FieldStatus] = 3.0 }
	checklist := func(uuid, task string, status float64) map[string]any {
		return map[string]any{uuid: map[string]any{"t": 0.0, "e": string(dongxi.EntityChecklistItem),
			"p": map[string]any{"tt": uuid, "ss": status, "ts": []any{task}}}}
	}
	cloud := startCloud(t,
		makeProject("p", "Project"),
		map[string]any{"h": map[string]any{"t": 0.0, "e": "Task6", "p": map[string]any{"tt": "Heading", "tp": 2.0, "ss": 0.0, "pr": []any{"p"}}}},
		makeTask("open", "Open", list, inProject("p")),
		makeTask("done", "Done", list, done, func(p map[string]any) { p[dongxi.FieldHeadingIDs] = []any{"h"} }),
		makeTask("trashed", "Trashed", inProject("p"), func(p map[string]any) { p[dongxi.FieldTrashed] = true }),
		makeTask("copy", "Copy", done, func(p map[string]any) { p[dongxi.FieldRepeatTemplateIDs] = []any{"tpl"} }),
		checklist("c1", "open", 0), checklist("c2", "open", 3), checklist("c3", "done", 0))
	login(t)
	runText(t, syncCmd, nil, nil)
	cloud.fail = "/" // Everything below reads the index.

	projects := runRows[[]ItemOutput](t, projectsCmd, nil, nil)
	if len(projects) != 1 || *projects[0].TasksTotal != 2 || *projects[0].TasksCompleted != 1 {
		t.Errorf("projects = %+v", projects)
	}
	for _, test := range []struct {
		flags map[string]string
		want  string
	}{
		{map[string]string{"type": "task"}, "open"},
		{map[string]string{"type": "task", "has-checklist": "true"}, "open"},
		{map[string]string{"type": "task", "has-checklist": "true", "status": "any"}, "open done"},
		{map[string]string{"type": "checklist"}, "c1 c3"},
		{map[string]string{"type": "checklist", "project": "p"}, "c1 c3"},
		{map[string]string{"type": "task", "include-trashed": "true"}, "open trashed"},
	} {
		var got []string
		for _, row := range runRows[[]ItemOutput](t, queryCmd, nil, test.flags) {
			got = append(got, row.UUID)
		}
		if strings.Join(got, " ") != test.want {
			t.Errorf("query %v = %v, want %s", test.flags, got, test.want)
		}
	}
}

func TestStoreFileErrors(t *testing.T) {
	commits := rawCommits(t, makeTask("a", "A"), makeTask("b", "B"))
	setup := func(t *testing.T) *store {
		t.Setenv("HOME", t.TempDir())
		st := testStore(t)
		if _, err := st.save(fetched{key: "key", commits: commits[:1]}, 0); err != nil {
			t.Fatal(err)
		}
		return st
	}
	check := func(name, want string, run func(t *testing.T, st *store) error) {
		t.Run(name, func(t *testing.T) { checkError(t, run(t, setup(t)), want) })
	}
	reopen := func() error {
		_, err := openStore()
		return err
	}

	check("no home directory", "home directory", func(t *testing.T, st *store) error {
		t.Setenv("HOME", "")
		checkError(t, lockWrites(), "home directory")
		return reopen()
	})
	check("no config directory", "create config directory", func(t *testing.T, st *store) error {
		t.Setenv("HOME", st.path(historyFile))
		return reopen()
	})
	check("unreadable old history", "read old history", func(t *testing.T, st *store) error {
		os.Remove(st.path(historyFile))
		os.Mkdir(st.path(legacyFile), 0o700)
		return reopen()
	})
	check("read-only history", "write history", func(t *testing.T, st *store) error {
		os.Chmod(st.path(historyFile), 0o400)
		_, err := st.save(fetched{key: "key", start: 1, commits: commits[1:]}, 0)
		return err
	})
	check("read-only history with part of a line", "repair history", func(t *testing.T, st *store) error {
		os.WriteFile(st.path(historyFile), append(readFile(t, st.path(historyFile)), '{'), 0o600)
		os.Chmod(st.path(historyFile), 0o400)
		return reopen()
	})
	check("no room for a new history", "write history", func(t *testing.T, st *store) error {
		os.MkdirAll(filepath.Join(st.path(historyFile+".new"), "keep"), 0o700)
		_, err := st.save(fetched{key: "other", commits: commits}, 0)
		return err
	})
	check("commit that is not an object", "read commit", func(t *testing.T, st *store) error {
		return st.locked(func() error {
			if err := appendLines(st.path(historyFile), []json.RawMessage{[]byte("[]")}); err != nil {
				return err
			}
			return st.catchUp()
		})
	})
	check("closed index", "update index", func(t *testing.T, st *store) error {
		st.close()
		_, _, err := st.index.load(scope{})
		checkError(t, err, "read index")
		return st.index.markWritten(false)
	})
	check("invalid pattern", "missing closing", func(t *testing.T, st *store) error {
		_, _, err := st.index.load(active(rowFilter{"'a' regexp '('", nil}))
		return err
	})
	check("index without items", "update index", func(t *testing.T, st *store) error {
		if _, err := st.index.db.Exec("drop table items"); err != nil {
			t.Fatal(err)
		}
		_, _, err := st.index.load(scope{groups: byParent, checklists: true})
		checkError(t, err, "no such table")
		return st.index.apply([]map[string]any{modify("a", nil)}, st.meta, false)
	})
}

func TestReplayCreatesItemAgain(t *testing.T) {
	items := replayHistory([]map[string]any{makeTask("a", "A"), makeTask("b", "B"), makeTask("a", "A2")})
	if len(items) != 2 || items[0].uuid != "a" || toStr(items[0].fields[dongxi.FieldTitle]) != "A2" {
		t.Errorf("items = %+v", items)
	}
}

// TestScopesMatchFullLoad compares commands that load part of the index with the
// same commands on a full load.
func TestScopesMatchFullLoad(t *testing.T) {
	orig := nowFunc
	nowFunc = func() time.Time { return time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local) }
	t.Cleanup(func() { nowFunc = orig })
	status := func(n int) func(map[string]any) { return with(dongxi.FieldStatus, float64(n)) }
	at := func(field, date string) func(map[string]any) { return with(field, utcDay(date)+3600) }
	under := func(uuid string) func(map[string]any) { return with(dongxi.FieldHeadingIDs, []any{uuid}) }
	note := func(text string) func(map[string]any) {
		return with(dongxi.FieldNote, map[string]any{"_t": "tx", "t": 1.0, "v": text})
	}
	history := []map[string]any{
		makeArea("area1", "Home"), makeArea("area2", "Work"),
		makeTag("tag1", "Errand"), makeTag("tag2", "Shop"), makeTag("tag3", "Unused"),
		{"tag2": map[string]any{"t": 1.0, "e": "Tag4", "p": map[string]any{"pn": []any{"tag1"}}}},
		{"area2": map[string]any{"t": 1.0, "e": "Area3", "p": map[string]any{"tg": []any{"tag2"}}}},
		makeProject("proj1", "Paint", inArea("area1"), tagged("tag1")),
		makeProject("proj2", "Hire", inArea("area2"), status(3), at(dongxi.FieldStopDate, "2026-02-01")),
		makeProject("proj3", "Trashed", inTrash),
		makeTask("head1", "Walls", inProject("proj1"), with(dongxi.FieldType, 2.0)),
		makeTask("head3", "Gone", inProject("proj3"), with(dongxi.FieldType, 2.0)),
		makeTask("tpl", "Water", someday, repeats(dongxi.FreqUnitDaily, 3)),
		makeTask("due", "Rent", someday, repeats(dongxi.FreqUnitDaily, 2), at(dongxi.FieldDeadline, "2026-03-01")),
	}
	n := 0
	for _, state := range []int{0, 2, 3} {
		for _, parent := range []func(map[string]any){inProject("proj1"), under("head1"), inProject("proj2"), under("head3"),
			inProject("proj3"), inArea("area1"), inArea("area2"), tagged("tag2"), copyOf("tpl"), copyOf("due"), anytime, someday} {
			for _, extra := range []func(map[string]any){note("Buy MILK"), inTrash, tagged("tag1"), at(dongxi.FieldDeadline, "2026-03-05"),
				with(dongxi.FieldStartBucket, 1.0), at(dongxi.FieldScheduledDate, "2026-02-03")} {
				n++
				id := fmt.Sprintf("todo%03d", n)
				history = append(history, makeTask(id, fmt.Sprintf("Task %d", n), status(state), parent, extra,
					with(dongxi.FieldStopDate, utcDay("2025-06-01")+float64(n)*86400*3), at(dongxi.FieldCreationDate, "2026-01-01")))
				if n%5 == 0 {
					step := makeChecklistItem(id+"step", "Buy milk", id)
					history = append(history, step)
				}
			}
		}
	}
	cloud := startCloud(t, history...)
	login(t)
	runText(t, syncCmd, nil, nil)
	cloud.fail = "/"
	scoped := stateLoader

	type run struct {
		cmd   *cobra.Command
		args  []string
		flags map[string]string
	}
	var runs []run
	add := func(cmd *cobra.Command, args []string, flags ...string) {
		values := map[string]string{}
		for _, flag := range flags {
			name, value, _ := strings.Cut(flag, "=")
			values[name] = value
		}
		runs = append(runs, run{cmd, args, values})
	}
	for _, filter := range []string{"today", "anytime", "someday", "repeating", "completed", "cancelled", "any-status", "trash", "all"} {
		add(listCmd, nil, "filter="+filter)
		for _, parent := range []string{"project=Paint", "project=proj2", "area=Work", "area=area1", "tag=errand", "tag=tag3"} {
			add(listCmd, nil, "filter="+filter, parent)
		}
	}
	add(listCmd, nil, "area=Home", "show-later=true")
	for _, state := range []string{"open", "any", "completed", "cancelled"} {
		for _, extra := range []string{"field=all", "include-trashed=true", "type=task", "type=checklist", "type=project", "project=Paint", "area=Work", "tag=Errand",
			"has-checklist=true", "has-notes=true", "has-tags=true", "has-deadline=true", "evening=true", "no-area=true", "no-project=true", "no-tags=true",
			"destination=inbox", "destination=today", "destination=evening", "destination=someday", "repeating=true", "overdue=true", "due-soon=true", "deadline-view=true",
			"closed-after=2026-01-01", "closed-before=2026-01-01", "created-after=2026-01-01", "scheduled-before=2026-02-04", "deadline-after=2026-03-01"} {
			add(queryCmd, nil, "status="+state, extra)
			add(queryCmd, nil, "status="+state, extra, "include-trashed=true", "has-checklist=true")
		}
		for _, field := range []string{"title", "notes", "all"} {
			add(queryCmd, []string{"(?i)milk|1$"}, "status="+state, "field="+field)
		}
	}
	for _, flags := range [][]string{{"limit=0"}, {"limit=7"}, {"group-by=year"}, {"group-by=area"}, {"group-by=area", "closed-after=2026-01-01"},
		{"limit=0", "closed-after=2025-08-01", "closed-before=2026-02-01"}} {
		add(logbookCmd, nil, flags...)
	}
	for _, kind := range []string{"tasks", "projects", "areas", "tags", "checklist", "all"} {
		for _, filter := range []string{"open", "completed", "trash", "all"} {
			add(exportCmd, nil, "type="+kind, "filter="+filter)
		}
	}
	for _, text := range []string{"MILK", "task 1", "none"} {
		add(searchCmd, []string{text}, "all=true")
	}
	for _, id := range []string{"proj1", "todo005", "todo105", "todo1", "area1", "tag2", "missing"} {
		add(showCmd, []string{id})
	}
	for _, cmd := range []*cobra.Command{summaryCmd, tagsCmd, upcomingCmd, projectsCmd, areasCmd} {
		add(cmd, nil)
	}
	add(projectsCmd, nil, "filter=all")
	add(tagsCmd, nil, "items=true")
	add(areasCmd, nil, "projects=true")

	setFlag(t, &flagJSON)
	output := func(loader StateLoader, r run) string {
		stateLoader = loader
		defer func() { stateLoader = scoped }()
		for name, value := range r.flags {
			flag := r.cmd.Flags().Lookup(name)
			orig, changed := flag.Value.String(), flag.Changed
			if err := r.cmd.Flags().Set(name, value); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = flag.Value.Set(orig); flag.Changed = changed }()
		}
		var err error
		out := captureStdout(t, func() { err = r.cmd.RunE(r.cmd, r.args) })
		return fmt.Sprintf("%s%v", out, err)
	}
	for _, r := range runs {
		got, want := output(scoped, r), output(fullLoader{}, r)
		if got != want {
			t.Errorf("%s %v %v differs from a full load:\n%.600s\nwant:\n%.600s", r.cmd.Name(), r.args, r.flags, got, want)
		}
	}
}

type fullLoader struct{}

func (fullLoader) LoadState(scope) (*thingsState, CloudClient, string, error) {
	return realStateLoader{}.LoadState(scope{})
}
