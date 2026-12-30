package cmd

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

// afterCommit applies a commit to history as another device would.
func afterCommit(t *testing.T, history []map[string]any, commit map[string]dongxi.CommitItem) *thingsState {
	t.Helper()
	encoded, err := json.Marshal(commit)
	if err != nil {
		t.Fatal(err)
	}
	var change map[string]any
	if err := json.Unmarshal(encoded, &change); err != nil {
		t.Fatal(err)
	}
	return stateOf(append(slices.Clone(history), change)...)
}

func TestScheduleChoosesList(t *testing.T) {
	setNow(t)
	dated := func(st int, date string) func(map[string]any) {
		return with(dongxi.FieldDestination, st, dongxi.FieldScheduledDate, utcDay(date), dongxi.FieldTodayIndexRef, utcDay(date))
	}
	history := []map[string]any{
		makeTask("inbox", "Inbox"),
		makeTask("someday", "Someday", someday),
		makeTask("today", "Today", dated(1, "2026-03-10")),
		makeTask("upcoming", "Upcoming", dated(2, "2026-04-01")),
	}
	for _, tt := range []struct{ uuid, date, want string }{
		{"inbox", "2026-03-11", "upcoming"},
		{"inbox", "2026-03-10", "today"},
		{"someday", "2026-03-01", "today"},
		{"today", "2026-03-20", "upcoming"},
		{"today", "", "anytime"},
		{"upcoming", "", "anytime"},
		{"someday", "", "someday"},
	} {
		t.Run(tt.uuid+" to "+tt.date, func(t *testing.T) {
			mock := setupMockState(t, history)
			runText(t, editCmd, []string{tt.uuid}, map[string]string{"scheduled": tt.date})
			checkEqual(t, taskDestination(afterCommit(t, history, mock.lastCommit).byUUID[tt.uuid].fields, nowFunc()), tt.want)

			mock = setupMockState(t, history)
			setStdin(t, `[{"op":"edit","uuid":"`+tt.uuid+`","scheduled":"`+tt.date+`"}]`)
			runText(t, batchCmd, nil, nil)
			checkEqual(t, taskDestination(afterCommit(t, history, mock.lastCommit).byUUID[tt.uuid].fields, nowFunc()), tt.want)
		})
	}

	cloud := startCloud(t)
	login(t)
	runText(t, createCmd, nil, map[string]string{"title": "Later", "scheduled": "2026-05-01"})
	items := stateOf(cloud.items...).items
	checkEqual(t, taskDestination(items[0].fields, nowFunc()), "upcoming")
}

func TestWritesUseFreshData(t *testing.T) {
	cloud := startCloud(t, makeTag("a", "A"), makeTag("b", "B"), makeTask("t", "Task"))
	login(t)
	runText(t, syncCmd, nil, nil)

	// Another device adds a tag within the sync interval.
	cloud.items = append(cloud.items, map[string]any{"t": map[string]any{
		"t": 1, "e": "Task6", "p": map[string]any{dongxi.FieldTagIDs: []any{"a"}},
	}})
	runText(t, tagCmd, []string{"t", "b"}, nil)
	if flagSync {
		t.Error("a write left --sync on")
	}
	// The next read, also within the interval, shows both changes.
	row := runRows[ItemOutput](t, showCmd, []string{"t"}, nil)
	checkEqual(t, len(row.Tags), 2)

	runText(t, resetCmd, nil, map[string]string{"yes": "true"})
	checkEqual(t, len(runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"filter": "any-status"})), 0)
}

func TestEmptyTrashTakesProjectContents(t *testing.T) {
	mock := setupMockState(t, []map[string]any{
		makeProject("p", "Trashed", inTrash),
		makeTask("h", "Heading", inProject("p"), with(dongxi.FieldType, 2)),
		makeTask("in-heading", "", with(dongxi.FieldHeadingIDs, []any{"h"})),
		makeTask("in-project", "", inProject("p")),
		makeChecklistItem("step", "Step", "in-project"),
		makeTask("keep", "Keep"),
		makeChecklistItem("keep-step", "Step", "keep"),
	})
	runText(t, emptyTrashCmd, nil, map[string]string{"yes": "true"})
	var deleted []string
	for uuid, item := range mock.lastCommit {
		deleted = append(deleted, uuid)
		if encoded, _ := json.Marshal(item.P); string(encoded) != "{}" {
			t.Errorf("payload = %s, want {}", encoded)
		}
	}
	slices.Sort(deleted)
	if want := []string{"h", "in-heading", "in-project", "p", "step"}; !slices.Equal(deleted, want) {
		t.Errorf("deleted %v, want %v", deleted, want)
	}
}

func TestAreasAndTagsUseOnlyTheirFields(t *testing.T) {
	allowed := []string{"tt", "tg", "ix", "xx", "sh", "pn"}
	history := []map[string]any{makeArea("area", "Area"), makeTag("tag", "Tag")}
	for name, run := range map[string]func(){
		"create area": func() { runText(t, createAreaCmd, nil, map[string]string{"title": "New"}) },
		"edit area":   func() { runText(t, editAreaCmd, []string{"area"}, map[string]string{"title": "New"}) },
		"create tag":  func() { runText(t, createTagCmd, nil, map[string]string{"title": "New"}) },
		"edit tag":    func() { runText(t, editTagCmd, []string{"tag"}, map[string]string{"title": "New"}) },
	} {
		mock := setupMockState(t, history)
		run()
		for _, item := range mock.lastCommit {
			for field := range item.P {
				if !slices.Contains(allowed, field) {
					t.Errorf("%s sent %q", name, field)
				}
			}
		}
	}
	setupMockState(t, history)
	checkError(t, runTrash(trashCmd, []string{"area"}), "not a task")
	checkError(t, runUntrash(untrashCmd, []string{"area"}), "not a task")
}

func TestChecklistKeepsRepeatCounter(t *testing.T) {
	history := []map[string]any{
		makeTask("t", "Task", with(dongxi.FieldInstanceCount, 42, dongxi.FieldHeadingIDs, []any{"h"})),
		makeChecklistItem("step", "Step", "t"),
	}
	mock := setupMockState(t, history)
	runText(t, checklistAddCmd, []string{"t", "Another"}, nil)
	checkEqual(t, toInt(afterCommit(t, history, mock.lastCommit).byUUID["t"].fields[dongxi.FieldInstanceCount]), 42)

	mock = setupMockState(t, history)
	runText(t, checklistToTasksCmd, []string{"t"}, nil)
	s := afterCommit(t, history, mock.lastCommit)
	checkEqual(t, toInt(s.byUUID["t"].fields[dongxi.FieldInstanceCount]), 42)
	for _, item := range s.items {
		if toStr(item.fields[dongxi.FieldTitle]) == "Step" {
			checkEqual(t, firstString(item.fields[dongxi.FieldHeadingIDs]), "h")
		}
	}
}

func TestDuplicateLeavesTheTemplate(t *testing.T) {
	mock := setupMockState(t, []map[string]any{makeTask("t", "Task", copyOf("template"), with(dongxi.FieldInstanceCount, 3))})
	runText(t, duplicateCmd, []string{"t"}, nil)
	for _, item := range mock.lastCommit {
		checkEqual(t, len(item.P[dongxi.FieldRepeatTemplateIDs].([]string)), 0)
		checkEqual(t, toInt(item.P[dongxi.FieldInstanceCount]), 0)
	}
}

func TestReplayTombstone(t *testing.T) {
	s := stateOf(makeTask("gone", "Gone"), makeTask("kept", "Kept"), map[string]any{"tomb": map[string]any{
		"t": 0, "e": "Tombstone2", "p": map[string]any{"dloid": "gone", "dld": 1.0},
	}})
	if s.byUUID["gone"] != nil || s.byUUID["kept"] == nil {
		t.Errorf("items = %v", s.items)
	}
}

func TestPausedRepeatIsNotUpcoming(t *testing.T) {
	setNow(t)
	s := stateOf(
		makeTask("active", "Active", someday, repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("paused", "Paused", someday, repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldRepeatPaused, true)),
	)
	tasks := s.upcomingTasks(nowFunc())
	if len(tasks) != 1 || tasks[0].uuid != "active" {
		t.Errorf("upcoming = %v", tasks)
	}
}

func TestReorderPlacesExactly(t *testing.T) {
	list := []map[string]any{
		makeTask("a", "", index(0)), makeTask("b", "", index(0)), makeTask("c", "", index(1)),
		makeTask("d", "", index(50)), makeTask("x", "", index(90)),
		makeTask("filed", "", index(0), inProject("p")),
	}
	today := []map[string]any{}
	for i, uuid := range []string{"a", "b", "c", "x"} {
		day := utcDay("2026-03-10")
		if uuid == "c" || uuid == "x" {
			day = utcDay("2026-03-08")
		}
		today = append(today, makeTask(uuid, "", with(dongxi.FieldDestination, 1, dongxi.FieldScheduledDate, day,
			dongxi.FieldTodayIndexRef, day, dongxi.FieldTodayIndex, i/2)))
	}
	for _, tt := range []struct {
		history    []map[string]any
		uuid, flag string
		to, want   string
	}{
		{list, "x", "after", "a", "a x b c d"},
		{list, "x", "before", "a", "x a b c d"},
		{list, "x", "before", "c", "a b x c d"},
		{list, "x", "after", "c", "a b c x d"},
		{list, "a", "after", "d", "b c d a x"},
		{list, "x", "top", "true", "x a b c d"},
		{list, "a", "bottom", "true", "b c d x a"},
		{today, "x", "after", "a", "a x b c"},
		{today, "x", "before", "a", "x a b c"},
		{today, "x", "top", "true", "x a b c"},
		{today, "a", "bottom", "true", "b c x a"},
		{today, "a", "after", "c", "b c a x"},
	} {
		isToday := len(tt.history) == len(today)
		flags := map[string]string{tt.flag: tt.to}
		if isToday {
			flags["today"] = "true"
		}
		mock := setupMockState(t, tt.history)
		runText(t, reorderCmd, []string{tt.uuid}, flags)
		s := afterCommit(t, tt.history, mock.lastCommit)
		sortItems := sortByIndex
		if isToday {
			sortItems = s.sortToday
		}
		sortItems(s.items)
		got := ""
		for _, item := range s.items {
			if item.uuid != "filed" {
				got += " " + item.uuid
			}
		}
		if got[1:] != tt.want {
			t.Errorf("%s --%s %s: got%s, want %s", tt.uuid, tt.flag, tt.to, got, tt.want)
		}
		if mock.lastCommit["filed"].P != nil {
			t.Error("moved an item in another list")
		}
	}
	setupMockState(t, list)
	checkError(t, runWithFlags(t, reorderCmd, []string{"a"}, map[string]string{"after": "a"}), "next to itself")
}

func TestOutputOrderIsStable(t *testing.T) {
	commit := map[string]any{}
	var ops []map[string]string
	for _, uuid := range []string{"t5", "t1", "t4", "t2", "t3"} {
		commit[uuid] = makeTask(uuid, uuid)[uuid]
		ops = append(ops, map[string]string{"op": "complete", "uuid": uuid})
	}
	history := []map[string]any{commit, makeTag("a", "A"), makeTag("b", "B"), makeTag("c", "C"),
		makeTask("tagged", "Tagged", with(dongxi.FieldTagIDs, []any{"b", "a"}))}
	var got []string
	for _, item := range stateOf(history...).items[:5] {
		got = append(got, item.uuid)
	}
	if want := []string{"t1", "t2", "t3", "t4", "t5"}; !slices.Equal(got, want) {
		t.Errorf("replayed %v, want %v", got, want)
	}

	setupMockState(t, history)
	input, _ := json.Marshal(ops)
	setStdin(t, string(input))
	out := runRows[BatchOutput](t, batchCmd, nil, map[string]string{"dry-run": "true"})
	for i, op := range out.Operations {
		checkEqual(t, op.UUID, ops[i]["uuid"])
	}

	mock := setupMockState(t, history)
	setStdin(t, `[{"op":"tag","uuid":"tagged","tag":"c"},{"op":"untag","uuid":"tagged","tag":"a"}]`)
	runText(t, batchCmd, nil, nil)
	if tags := mock.lastCommit["tagged"].P[dongxi.FieldTagIDs].([]string); !slices.Equal(tags, []string{"b", "c"}) {
		t.Errorf("tags = %v", tags)
	}
}
