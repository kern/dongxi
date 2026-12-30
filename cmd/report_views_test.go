package cmd

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

func TestAreasWithProjectsJSON(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeArea("home", "Home", index(1)),
		makeArea("empty", "Empty", index(2)),
		makeProject("project", "Project", inArea("home")),
		makeTask("done", "Done", completed, inProject("project")),
		makeTask("open", "Open", inProject("project")),
	})
	rows := runRows[[]ItemOutput](t, areasCmd, nil, map[string]string{"projects": "true"})
	checkEqual(t, rowUUIDs(rows), []string{"home", "empty"})
	projects := *rows[0].Projects
	if len(projects) != 1 || *projects[0].TasksTotal != 2 || *projects[0].TasksCompleted != 1 {
		t.Errorf("projects = %+v", projects)
	}
	if rows[1].Projects == nil || len(*rows[1].Projects) != 0 {
		t.Errorf("an area without projects must have an empty list: %v", rows[1].Projects)
	}
}

func TestProjectFilters(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeArea("home", "Home"),
		makeProject("later", "Later", someday, inArea("home"), index(1)),
		makeProject("active", "Active", inArea("home"), index(2)),
		makeProject("elsewhere", "Elsewhere", index(3)),
		makeProject("done", "Done", completed, with(dongxi.FieldStopDate, 100.0)),
		makeProject("dropped", "Dropped", cancelled, with(dongxi.FieldStopDate, 200.0)),
	})
	for _, tt := range []struct {
		flags map[string]string
		want  []string
	}{
		{nil, []string{"elsewhere", "active"}},
		{map[string]string{"filter": "someday"}, []string{"later"}},
		{map[string]string{"filter": "logged"}, []string{"dropped", "done"}},
		{map[string]string{"filter": "cancelled"}, []string{"dropped"}},
		{map[string]string{"area": "Home"}, []string{"active", "later"}},
	} {
		checkEqual(t, rowUUIDs(runRows[[]ItemOutput](t, projectsCmd, nil, tt.flags)), tt.want)
	}
}

func TestTagUsage(t *testing.T) {
	child := makeTag("child", "Child")
	child["child"].(map[string]any)[dongxi.CommitKeyPayload].(map[string]any)[dongxi.FieldParentTagIDs] = []any{"parent"}
	setupMockState(t, []map[string]any{
		child,
		makeTag("parent", "Parent"),
		makeTask("open", "Open", tagged("child")),
		makeTask("done", "Done", completed, tagged("child")),
		makeTask("dropped", "Dropped", cancelled, tagged("child")),
		makeTask("trashed", "Trashed", inTrash, tagged("child")),
	})

	checkEqual(t, runText(t, tagsCmd, nil, map[string]string{"items": "true"}),
		`  Parent  [parent]  0 open, 0 completed, 0 cancelled, 0 trashed
    Child  [child]  1 open, 1 completed, 1 cancelled, 1 trashed
    Open  (open)  [open]
    Done  (completed)  [done]
    Dropped  (cancelled)  [dropped]
    Trashed  (trashed)  [trashed]

2 tag(s)
`)

	rows := runRows[[]tagListItem](t, tagsCmd, nil, nil)
	if row := rows[1]; row.ParentTag != "Parent" || row.TaskCount != 1 || row.Items != nil {
		t.Errorf("child = %+v", row)
	}
}

func TestLogbookGroupsAndDates(t *testing.T) {
	closed := func(at float64) func(map[string]any) { return with(dongxi.FieldStopDate, at) }
	heading := makeHeading("heading", "Heading", "project")
	completed(heading["heading"].(map[string]any)[dongxi.CommitKeyPayload].(map[string]any))
	setupMockState(t, []map[string]any{
		makeArea("a2", "Home"),
		makeArea("a1", "Home"),
		makeProject("project", "Project", completed, closed(localNoon(2026, time.March, 1))),
		heading,
		makeTask("t1", "One", completed, inArea("a1"), closed(localNoon(2025, time.June, 1))),
		makeTask("t2", "Two", cancelled, inArea("a2"), closed(localNoon(2026, time.January, 1))),
		makeTask("t3", "Three", completed, closed(localNoon(2026, time.February, 1))),
		makeTask("t4", "Undated", completed),
	})

	checkEqual(t, runText(t, logbookCmd, nil, map[string]string{"group-by": "year"}),
		"  Unknown  1 completed, 0 cancelled\n  2026  1 completed, 1 cancelled\n  2025  1 completed, 0 cancelled\n")
	checkEqual(t, runRows[[]closureCount](t, logbookCmd, nil, map[string]string{"group-by": "area"}),
		[]closureCount{{"Home", 1, 0}, {"Home", 0, 1}, {"Unassigned", 2, 0}})

	// The first date is included and the last is not.
	rows := runRows[[]ItemOutput](t, logbookCmd, nil, map[string]string{"closed-after": "2026-01-01", "closed-before": "2026-03-01"})
	checkEqual(t, rowUUIDs(rows), []string{"t3", "t2"})
}

func TestSearchRanking(t *testing.T) {
	modified := func(at float64) func(map[string]any) { return with(dongxi.FieldModificationDate, at) }
	step := func(uuid, title, task string, ix float64) map[string]any {
		item := makeChecklistItem(uuid, title, task)
		item[uuid].(map[string]any)[dongxi.CommitKeyPayload].(map[string]any)[dongxi.FieldIndex] = ix
		return item
	}
	setting := makeTask("setting", "Milk setting")
	setting["setting"].(map[string]any)[dongxi.CommitKeyEntity] = "Settings5"
	setupMockState(t, []map[string]any{
		setting,
		makeTask("done-old", "Old milk", completed, with(dongxi.FieldStopDate, 100.0)),
		makeTask("done-new", "New milk", completed, with(dongxi.FieldStopDate, 200.0)),
		makeTask("list", "Groceries", modified(900)),
		step("step-2", "Soy milk", "list", 2),
		step("step-1", "Oat milk", "list", 1),
		step("orphan", "Lost milk", "missing", 1),
		makeTask("contains-b", "Buy milk", modified(100)),
		makeTask("contains-a", "Get milk", modified(100)),
		makeTask("recent", "Find milk", modified(200)),
		makeTag("tag", "Milky"),
		makeTask("prefix", "Milk run", modified(50)),
		makeTask("exact", "Milk"),
	})

	rows := runRows[[]ItemOutput](t, searchCmd, []string{"milk"}, map[string]string{"all": "true"})
	checkEqual(t, rowUUIDs(rows), []string{"exact", "prefix", "tag", "recent", "contains-a", "contains-b", "list", "done-new", "done-old"})
	checkEqual(t, rowUUIDs(rows[6].Checklist), []string{"step-1", "step-2"})

	rows = runRows[[]ItemOutput](t, searchCmd, []string{"milk"}, nil)
	checkEqual(t, rowUUIDs(rows), []string{"exact", "prefix", "tag", "recent", "contains-a", "contains-b"})
	if out := runText(t, searchCmd, []string{"milky"}, nil); !strings.Contains(out, "(tag) Milky  [tag]") {
		t.Errorf("output = %s", out)
	}
}

func TestQueryDeadlineViews(t *testing.T) {
	setNow(t)
	deadline := func(date string) func(map[string]any) { return with(dongxi.FieldDeadline, utcDay(date)) }
	setupMockState(t, append(repeatFixture(),
		makeTask("april", "April", deadline("2026-04-30")),
		makeTask("due-b", "Due", deadline("2026-03-12")),
		makeTask("due-a", "Due", deadline("2026-03-12")),
		makeTask("late", "Late", deadline("2026-03-05")),
	))

	checkEqual(t, runText(t, queryCmd, nil, map[string]string{"overdue": "true"}), "  2026-03-05  Late  [late]\n\n1 result(s)\n")
	rows := runRows[[]ItemOutput](t, queryCmd, nil, map[string]string{"due-soon": "true"})
	checkEqual(t, rowUUIDs(rows), []string{"due-a", "due-b", "rent"})
	if rent := rows[2]; !rent.Projected || rent.Destination != "upcoming" || rent.Deadline != "2026-03-12" {
		t.Errorf("projected row = %+v", rent)
	}
	rows = runRows[[]ItemOutput](t, queryCmd, nil, map[string]string{"deadline-view": "true"})
	checkEqual(t, rowUUIDs(rows), []string{"late", "due-a", "due-b", "rent", "april"})
}

func TestQueryFilters(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeArea("home", "Home"),
		makeTag("tag", "Tag"),
		makeProject("project", "Project", inArea("home")),
		makeTask("filed", "Filed", inProject("project")),
		makeTask("loose", "Loose", tagged("tag")),
		makeTask("repeats", "Repeats", inArea("home"), repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("paused", "Paused", inArea("home"), repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldRepeatPaused, true)),
		makeChecklistItem("step-filed", "Step", "filed"),
		makeChecklistItem("step-loose", "Step", "loose"),
		makeChecklistItem("step-orphan", "Step", "missing"),
	})
	for _, tt := range []struct {
		flags map[string]string
		want  []string
	}{
		{map[string]string{"repeating": "true"}, []string{"repeats"}},
		{map[string]string{"no-area": "true"}, []string{"loose"}},
		{map[string]string{"no-project": "true"}, []string{"loose", "repeats", "paused"}},
		{map[string]string{"no-tags": "true"}, []string{"filed", "repeats", "paused"}},
		{map[string]string{"type": "checklist", "project": "Project"}, []string{"step-filed"}},
		{map[string]string{"type": "checklist", "area": "Home"}, []string{"step-filed"}},
	} {
		checkEqual(t, rowUUIDs(runRows[[]ItemOutput](t, queryCmd, nil, tt.flags)), tt.want)
	}
}

func TestViewsRejectInvalidFlags(t *testing.T) {
	setupMockState(t, []map[string]any{makeProject("project", "Project")})
	for _, tt := range []struct {
		cmd   *cobra.Command
		flags map[string]string
		want  string
	}{
		{logbookCmd, map[string]string{"group-by": "month"}, "expected year or area"},
		{logbookCmd, map[string]string{"closed-after": "yesterday"}, "expected YYYY-MM-DD"},
		{queryCmd, map[string]string{"status": "canceled"}, "expected one of open"},
		{queryCmd, map[string]string{"project": "missing"}, "no project found"},
		{queryCmd, map[string]string{"type": "tag", "project": "project"}, "tags do not support"},
	} {
		err := runWithFlags(t, tt.cmd, nil, tt.flags)
		resetFlags(tt.cmd, tt.flags)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s %v: error = %v, want %q", tt.cmd.Name(), tt.flags, err, tt.want)
		}
	}
}

func TestSummaryIgnoresUnknownProjectStatus(t *testing.T) {
	setupMockState(t, []map[string]any{makeProject("project", "Project", with(dongxi.FieldStatus, 9.0))})
	overview := runRows[summaryOutput](t, summaryCmd, nil, nil).Overview
	if overview.TotalProjects != 1 || overview.OpenProjects != 0 {
		t.Errorf("overview = %+v", overview)
	}
}

func TestCachedInfoAndSync(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	setupMockStateErr(t, os.ErrPermission)
	setupMockSyncerErr(t, os.ErrPermission)
	orig := flagSkipSync
	flagSkipSync = true
	t.Cleanup(func() { flagSkipSync = orig })

	if err := runInfo(infoCmd, nil); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("info without a config: %v", err)
	}
	if err := dongxi.SaveConfig(&dongxi.Config{Email: "me@example.com"}); err != nil {
		t.Fatal(err)
	}

	emptyInfo := runRows[map[string]any](t, infoCmd, nil, nil)
	checkEqual(t, emptyInfo, map[string]any{"email": "me@example.com", "history_key": "", "cached_items": 0.0, "cached_only": true})

	// A directory in place of the history file cannot be read.
	path := filepath.Join(home, ".config", "dongxi", historyFile)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []*cobra.Command{infoCmd, syncCmd} {
		if err := cmd.RunE(cmd, nil); err == nil || !strings.Contains(err.Error(), "read history") {
			t.Errorf("%s with an unreadable history: %v", cmd.Name(), err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	st := testStore(t)
	if _, err := st.save(fetched{key: "key", commits: rawCommits(t, makeTask("a", ""), makeTask("b", ""), makeTask("c", ""))}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.index.db.Exec("update meta set last_sync = ?", int64(utcDay("2026-03-10"))); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"me@example.com", "key", "2026-03-10T00:00:00Z", "Using cached data."} {
		if out := runText(t, infoCmd, nil, nil); !strings.Contains(out, want) {
			t.Errorf("info is missing %q:\n%s", want, out)
		}
	}
	info := runRows[map[string]any](t, infoCmd, nil, nil)
	checkEqual(t, info, map[string]any{"email": "me@example.com", "history_key": "key", "cached_items": 3.0,
		"last_sync": "2026-03-10T00:00:00Z", "cached_only": true})

	if out := runText(t, syncCmd, nil, nil); !strings.Contains(out, "Using cached data.") {
		t.Errorf("sync = %s", out)
	}
	if got := runRows[SyncOutput](t, syncCmd, nil, nil); !got.CachedOnly || got.TotalItems != 3 || got.NewItems != 0 {
		t.Errorf("sync = %+v", got)
	}
}

func TestExportOpenCSV(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeProject("project", "Project"),
		makeProject("trashed", "Trashed", inTrash),
		makeTask("chore", "Chore", inProject("project"), repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("hidden", "In a trashed project", inProject("trashed")),
	})
	out := runText(t, exportCmd, nil, map[string]string{"type": "all", "format": "csv"})
	records, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	column := func(row int, name string) string { return records[row][slices.Index(records[0], name)] }
	if len(records) != 3 || column(1, "uuid") != "chore" || column(2, "uuid") != "project" {
		t.Fatalf("records = %v", records)
	}
	if rule := column(1, "repeat_rule"); !strings.Contains(rule, `"fu":16`) {
		t.Errorf("repeat rule = %s", rule)
	}
	if total, done := column(2, "tasks_total"), column(2, "tasks_completed"); total != "1" || done != "0" {
		t.Errorf("progress = %s/%s", done, total)
	}
}

func TestAreaShowLater(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeArea("work", "Work"),
		makeArea("home", "Home"),
		makeTask("regular", "Regular", inArea("work"), anytime),
		makeTask("future", "Future", inArea("work"), anytime, with(dongxi.FieldScheduledDate, utcDay("2026-03-12"))),
		makeTask("repeat", "Repeat", inArea("work"), someday, repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("other", "Other", inArea("home"), anytime, with(dongxi.FieldScheduledDate, utcDay("2026-03-11"))),
		makeTask("someday", "Someday", inArea("work"), someday),
		makeTask("waiting", "Waiting template", inArea("work"), someday, repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("copy", "Waiting copy", inArea("work"), anytime, copyOf("waiting"), with(dongxi.FieldScheduledDate, utcDay("2026-03-10"))),
	})
	collapsed := runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"area": "work"})
	if len(collapsed) != 2 || collapsed[0].UUID != "copy" || collapsed[1].UUID != "regular" {
		t.Fatalf("unexpected collapsed area: %+v", collapsed)
	}
	flags := map[string]string{"area": "work", "show-later": "true"}
	rows := runRows[[]ItemOutput](t, listCmd, nil, flags)
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.UUID)
	}
	checkEqual(t, ids, []string{"copy", "regular", "repeat", "future", "waiting", "someday"})
	if !rows[2].Projected || rows[2].Scheduled != "2026-03-11" || !rows[4].WaitingForCompletion {
		t.Fatalf("unexpected repeat metadata: %+v", rows)
	}
	out := runText(t, listCmd, nil, flags)
	if !strings.Contains(out, "--- Upcoming ---\n  Repeat  (2026-03-11)") ||
		!strings.Contains(out, "Future  (2026-03-12)") {
		t.Fatalf("missing Upcoming section in %s", out)
	}
	empty := runText(t, listCmd, nil, map[string]string{"area": "home", "show-later": "true"})
	if !strings.Contains(empty, "Other  (2026-03-11)") {
		t.Fatalf("missing scheduled to-do in %s", empty)
	}
	invalid := map[string]string{"show-later": "true"}
	defer resetFlags(listCmd, invalid)
	if err := runWithFlags(t, listCmd, nil, invalid); err == nil {
		t.Fatal("expected --show-later to require an area")
	}
}

func TestReminderMetadata(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeTask("alarm", "Task", with(dongxi.FieldReminderTime, 72000.0)),
		makeTask("midnight", "Midnight", with(dongxi.FieldReminderTime, 0.0)),
		makeTask("invalid", "Invalid", with(dongxi.FieldReminderTime, 86400.0)),
	})
	row := runRows[ItemOutput](t, showCmd, []string{"alarm"}, nil)
	if row.ReminderTime != "20:00" {
		t.Fatalf("show reminder = %q", row.ReminderTime)
	}
	out := runText(t, showCmd, []string{"alarm"}, nil)
	if !strings.Contains(out, "Reminder:") || !strings.Contains(out, "20:00") {
		t.Fatalf("missing reminder in %s", out)
	}
	rows := runRows[[]ItemOutput](t, exportCmd, nil, nil)
	got := make(map[string]string)
	for _, row := range rows {
		got[row.UUID] = row.ReminderTime
	}
	checkEqual(t, got, map[string]string{"alarm": "20:00", "midnight": "00:00", "invalid": ""})
}

func TestShowPausedRepeat(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeTask("paused", "Paused template", repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldRepeatPaused, true)),
		makeTask("checklist", "Completed checklist", with(dongxi.FieldRepeatPaused, true)),
	})
	paused := runRows[ItemOutput](t, showCmd, []string{"paused"}, nil)
	if !paused.RepeatPaused || paused.RepeatRule == nil {
		t.Fatalf("show paused template = %+v", paused)
	}
	if out := runText(t, showCmd, []string{"paused"}, nil); !strings.Contains(out, "Paused") {
		t.Fatalf("missing paused state in %q", out)
	}
	out := runText(t, exportCmd, nil, map[string]string{"format": "csv"})
	if !strings.Contains(out, "reminder_time,repeat_paused") || !strings.Contains(out, ",true\n") {
		t.Fatalf("missing paused state in CSV: %s", out)
	}

	row := runRows[ItemOutput](t, showCmd, []string{"checklist"}, nil)
	if row.RepeatPaused {
		t.Fatal("checklist completion is not a repeat pause")
	}
}

func TestSummaryCountsUnscheduledAnytimeMetadata(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeTag("tag", "Tag"),
		makeTask("anytime", "Unscheduled", anytime, tagged("tag"), with(dongxi.FieldDeadline, utcDay("2026-03-09"))),
	})
	summary := runRows[summaryOutput](t, summaryCmd, nil, nil)
	if summary.Overview.TodayCount != 0 || summary.Overview.OverdueCount != 1 || summary.Tags[0].TaskCount != 1 {
		t.Fatalf("unexpected counts: overview=%+v tags=%+v", summary.Overview, summary.Tags)
	}
}

func TestQueryTagMatchesNestedAndInheritedAssignments(t *testing.T) {
	child := makeTag("child", "Child")
	child["child"].(map[string]any)[dongxi.CommitKeyPayload].(map[string]any)[dongxi.FieldParentTagIDs] = []any{"parent"}
	setupMockState(t, []map[string]any{
		makeTag("parent", "Parent"),
		child,
		makeProject("project", "Project", tagged("child")),
		makeTask("second", "Second", tagged("child"), index(2)),
		makeTask("first", "First", inProject("project"), index(1)),
		makeTask("unrelated", "Unrelated"),
	})
	taggedTasks := runRows[[]ItemOutput](t, queryCmd, nil, map[string]string{"tag": "Parent", "type": "task"})
	if len(taggedTasks) != 2 || taggedTasks[0].UUID != "first" || taggedTasks[1].UUID != "second" {
		t.Fatalf("unexpected tag view: %+v", taggedTasks)
	}
}

func TestSummaryResolvesAreaThroughHeading(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeArea("area", "Area"),
		makeProject("project", "Project", inArea("area")),
		makeHeading("heading", "Heading", "project"),
		makeTask("task", "Task", anytime, with(
			dongxi.FieldHeadingIDs, []any{"heading"},
			dongxi.FieldScheduledDate, utcDay("2026-03-10"),
		)),
	})
	got := runRows[summaryOutput](t, summaryCmd, nil, nil)
	if len(got.Today) != 1 || got.Today[0].Area != "Area" || got.Today[0].Project != "Project" {
		t.Fatalf("unexpected Today rows: %+v", got.Today)
	}
	if len(got.Areas) != 1 || got.Areas[0].OpenTaskCount != 1 {
		t.Fatalf("unexpected area totals: %+v", got.Areas)
	}
}

func TestSummaryProjectOpenCountExcludesCancelled(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeProject("project", "Project"),
		makeTask("open", "Open", inProject("project")),
		makeTask("cancelled", "Cancelled", inProject("project"), cancelled),
		makeTask("complete", "Complete", inProject("project"), completed),
	})
	summary := runRows[summaryOutput](t, summaryCmd, nil, nil)
	project := summary.UnassignedProjects[0]
	if project.TasksTotal != 3 || project.TasksCompleted != 1 || project.TasksOpen != 1 {
		t.Fatalf("unexpected project counts: %+v", project)
	}
}

func TestProjectViewIncludesVisibleHeadings(t *testing.T) {
	head := func(id, title string, fields ...func(map[string]any)) map[string]any {
		record := makeHeading(id, title, "project")
		payload := record[id].(map[string]any)[dongxi.CommitKeyPayload].(map[string]any)
		for _, set := range fields {
			set(payload)
		}
		return record
	}
	under := func(id string) func(map[string]any) { return with(dongxi.FieldHeadingIDs, []any{id}) }

	setupMockState(t, []map[string]any{
		makeArea("area", "Area"),
		makeProject("project", "Project", inArea("area")),
		head("active", "Active", index(1)),
		head("empty", "Empty", index(2)),
		head("logged", "Logged", completed),
		head("hidden", "Hidden", inTrash),
		makeTask("active-task", "Active task", under("active")),
		makeTask("logged-in-active", "Logged in active", under("active"), cancelled, with(dongxi.FieldStopDate, 100.0)),
		makeTask("logged-in-logged", "Logged in logged", under("logged"), completed),
		makeTask("logged-tie", "Logged tie", inProject("project"), completed),
		makeTask("unheaded", "Unheaded", inProject("project")),
	})

	check := func(flags map[string]string, expected []string) {
		t.Helper()
		rows := runRows[[]ItemOutput](t, listCmd, nil, flags)
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.UUID)
		}
		checkEqual(t, ids, expected)
	}
	check(map[string]string{"project": "project"}, []string{"unheaded", "active", "active-task", "empty"})
	flags := map[string]string{"project": "project", "filter": "any-status"}
	check(flags, []string{"unheaded", "active", "active-task", "empty", "logged-in-active", "logged-tie", "logged", "logged-in-logged"})
	check(map[string]string{"project": "project", "area": "area", "filter": "any-status"},
		[]string{"unheaded", "active-task", "logged-in-active", "logged-in-logged", "logged-tie"})

	out := runText(t, listCmd, nil, flags)
	if !strings.Contains(out, "--- Empty ---") || !strings.Contains(out, "--- Logged ---\n  Logged in logged") ||
		!strings.Contains(out, "5 task(s)") {
		t.Fatalf("unexpected project text: %s", out)
	}
}

func TestTrashUsesThingsUntitledLabels(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeTask("empty-task", "", inTrash),
		makeProject("empty-project", "", inTrash),
	})
	flags := map[string]string{"filter": "trash"}
	rows := runRows[[]ItemOutput](t, listCmd, nil, flags)
	if len(rows) != 2 || rows[0].Title != "New Project" || rows[1].Title != "New To-Do" {
		t.Fatalf("unexpected Trash titles: %+v", rows)
	}
	out := runText(t, listCmd, nil, flags)
	if !strings.Contains(out, "New Project") || !strings.Contains(out, "New To-Do") {
		t.Fatalf("unexpected Trash text: %s", out)
	}
}

func TestLogbookHidesTasksInLoggedProjects(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeProject("closed", "Logged project", completed),
		makeProject("active", "Active project"),
		makeHeading("heading", "Heading", "closed"),
		makeTask("direct", "Direct child", inProject("closed"), completed),
		makeTask("nested", "Heading child", with(dongxi.FieldHeadingIDs, []any{"heading"}), completed),
		makeTask("visible", "Visible child", inProject("active"), completed),
	})
	rows := runRows[[]ItemOutput](t, logbookCmd, nil, nil)
	if len(rows) != 2 || rows[0].UUID != "closed" || rows[1].UUID != "visible" {
		t.Fatalf("unexpected visible logbook: %+v", rows)
	}
	rows = runRows[[]ItemOutput](t, logbookCmd, nil, map[string]string{"include-project-tasks": "true"})
	if len(rows) != 4 {
		t.Fatalf("unexpected expanded logbook: %+v", rows)
	}
}
