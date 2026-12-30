package cmd

import (
	"strings"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

func TestListAnytimePreview(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeArea("work", "Work", index(2)),
		makeArea("home", "Home", index(1)),
		makeArea("gone", "Gone", inTrash),
		makeTask("u1", "Unfiled", anytime, index(1)),
		makeTask("u2", "Unfiled", anytime, index(2)),
		makeTask("u3", "Unfiled", anytime, index(3)),
		makeTask("u4", "Unfiled", anytime, index(4)),
		makeTask("h4", "Home", anytime, inArea("home"), index(4)),
		makeTask("h3", "Home", anytime, inArea("home"), index(3)),
		makeTask("h2", "Home", anytime, inArea("home"), index(2)),
		makeTask("h1", "Home", anytime, inArea("home"), index(1)),
		makeProject("p1", "Project", inArea("work")),
		makeTask("t1", "Step", anytime, inProject("p1"), index(1)),
		makeTask("t2", "Step", anytime, inProject("p1"), index(2)),
		makeTask("t3", "Step", anytime, inProject("p1"), index(3)),
		makeTask("t4", "Step", anytime, inProject("p1"), index(4)),
		makeProject("p-empty", "Empty", inArea("work")),
		makeProject("p-later", "Later", someday, inArea("work")),
		makeTask("hidden", "In a someday project", anytime, inProject("p-later")),
		makeTask("future", "Starts tomorrow", anytime, with(dongxi.FieldScheduledDate, utcDay("2026-03-11"))),
		makeTask("template", "Repeats", anytime, repeats(dongxi.FreqUnitDaily, 1)),
	})
	rows := runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"filter": "anytime"})
	checkEqual(t, rowUUIDs(rows), []string{"u1", "u2", "u3", "u4", "h1", "h2", "h3", "p1", "t1", "t2", "t3"})
	rows = runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"filter": "anytime", "expand-previews": "true"})
	checkEqual(t, rowUUIDs(rows), []string{"u1", "u2", "u3", "u4", "h1", "h2", "h3", "h4", "p1", "t1", "t2", "t3", "t4"})

	invalid := map[string]string{"expand-previews": "true"}
	defer resetFlags(listCmd, invalid)
	if err := runWithFlags(t, listCmd, nil, invalid); err == nil {
		t.Fatal("expected --expand-previews to require the Anytime view")
	}

}

func TestListArea(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeArea("home", "Home"),
		makeArea("other", "Other"),
		makeTask("later", "Later", someday, inArea("home")),
		makeTask("task", "Task", anytime, inArea("home")),
		makeProject("project", "Project", inArea("home")),
		makeTask("step", "Step", anytime, inProject("project")),
		makeProject("other-project", "Other project", inArea("other")),
		makeTask("cross-area", "Cross-area task", anytime, inArea("home"), inProject("other-project"), index(5)),
		makeTask("template", "Repeats", someday, inArea("home"), repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldRepeatPaused, true)),
	})
	out := runText(t, listCmd, nil, map[string]string{"area": "Home", "show-later": "true"})
	checkEqual(t, out, "  Project  [project]\n  Task  [task]\n  Cross-area task  [cross-area]\n\n  --- Someday ---\n  Later  [later]\n\n4 task(s)\n")
}

func TestListClosedProjectTasks(t *testing.T) {
	setupMockState(t, []map[string]any{
		makeProject("project", "Project"),
		makeTask("old", "Old", completed, inProject("project"), with(dongxi.FieldStopDate, 100.0)),
		makeTask("new-b", "New", cancelled, inProject("project"), with(dongxi.FieldStopDate, 200.0)),
		makeTask("new-a", "New", completed, inProject("project"), with(dongxi.FieldStopDate, 200.0)),
		makeTask("open", "Open", inProject("project")),
	})
	rows := runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"project": "project", "filter": "any-status"})
	checkEqual(t, rowUUIDs(rows), []string{"open", "new-a", "new-b", "old"})

	rows = runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"filter": "cancelled"})
	checkEqual(t, rowUUIDs(rows), []string{"new-b"})
	if rows[0].CancelledAt == "" || rows[0].CompletedAt != "" {
		t.Errorf("closing dates = %+v", rows[0])
	}
}

func TestResolveListFilter(t *testing.T) {
	s := stateOf(makeArea("a1", "Home"), makeArea("a2", "Twin"), makeArea("a3", "twin"), makeTag("t1", "Home"))
	area, err := s.resolveListFilter("home", "area")
	if err != nil || area.uuid != "a1" {
		t.Errorf("home = %v, %v", area, err)
	}
	if _, err := s.resolveListFilter("Twin", "area"); err == nil || !strings.Contains(err.Error(), "ambiguous area title") {
		t.Errorf("twin error = %v", err)
	}
}

func TestReplayNoteIgnoresInvalidPatches(t *testing.T) {
	previous := dongxi.NewNote("hello")
	for name, patch := range map[string]any{
		"not an object":  "x",
		"no replacement": map[string]any{"p": 0.0, "l": 1.0},
		"past the end":   map[string]any{"p": 4.0, "l": 2.0, "r": "x"},
	} {
		got := replayNote(previous, map[string]any{"ps": []any{patch}})
		if dongxi.NoteText(got) != "hello" {
			t.Errorf("%s: note = %v", name, got)
		}
	}
}

func TestSortByNewestField(t *testing.T) {
	s := stateOf(
		makeTask("new", "", with(dongxi.FieldStopDate, 200.0)),
		makeTask("old-a", "", with(dongxi.FieldStopDate, 100.0)),
		makeTask("old-b", "", with(dongxi.FieldStopDate, 100.0)),
	)
	checkOrder(t, s, func(items []replayedItem) { sortByNewestField(items, dongxi.FieldStopDate) }, "new", "old-a", "old-b")
}

func TestSortToday(t *testing.T) {
	ref := func(day, ti float64) func(map[string]any) {
		return with(dongxi.FieldTodayIndexRef, day, dongxi.FieldTodayIndex, ti)
	}
	s := stateOf(
		makeArea("a1", "First", index(1)),
		makeArea("a2", "Second", index(2)),
		makeProject("p1", "First", inArea("a1"), index(1)),
		makeProject("p2", "Second", inArea("a1"), index(2)),
		makeTask("unfiled", ""),
		makeTask("newer", "", inArea("a1"), ref(200, 9)),
		makeTask("older-1", "", inArea("a1"), ref(100, 1)),
		makeTask("older-2", "", inArea("a1"), ref(100, 2)),
		makeTask("in-p1", "", inProject("p1")),
		makeTask("in-p2", "", inProject("p2")),
		makeTask("in-a2", "", inArea("a2")),
		makeTask("evening", "", with(dongxi.FieldStartBucket, 1.0)),
	)
	checkOrder(t, s, s.sortToday, "unfiled", "newer", "older-1", "older-2", "in-p1", "in-p2", "in-a2", "evening")
}

func TestSortSidebarList(t *testing.T) {
	s := stateOf(
		makeArea("a1", "Last", index(2)),
		makeArea("a2", "First", index(1)),
		makeArea("a3", "Tied with first", index(1)),
		makeTask("unfiled", ""),
		makeProject("project", "", inArea("a2"), index(9)),
		makeTask("one", "", inArea("a2"), index(1)),
		makeTask("two-a", "", inArea("a2"), index(2)),
		makeTask("two-b", "", inArea("a2"), index(2)),
		makeTask("in-a3", "", inArea("a3")),
		makeTask("in-a1", "", inArea("a1")),
	)
	checkOrder(t, s, s.sortSidebarList, "unfiled", "project", "one", "two-a", "two-b", "in-a3", "in-a1")
}

func TestTaskDestinationUnknown(t *testing.T) {
	setNow(t)
	if got := taskDestination(map[string]any{dongxi.FieldDestination: 9.0}, nowFunc()); got != "" {
		t.Errorf("destination = %q", got)
	}
}
