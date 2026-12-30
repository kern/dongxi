package cmd

import (
	"strings"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

func TestDuplicateProject(t *testing.T) {
	history := append(projectHistory(), makeChecklistItem("ci", "Wool", "nested"))
	mock := setupMockState(t, history)
	runText(t, duplicateCmd, []string{"project"}, nil)
	made := created(mock.lastCommit)
	checkEqual(t, len(mock.lastCommit), 5)
	checkEqual(t, mock.lastCommit[made["Book"]].P[dongxi.FieldProjectIDs], []string{made["Trip"]})
	checkEqual(t, mock.lastCommit[made["Packing"]].P[dongxi.FieldProjectIDs], []string{made["Trip"]})
	checkEqual(t, mock.lastCommit[made["Socks"]].P[dongxi.FieldHeadingIDs], []string{made["Packing"]})
	checkEqual(t, mock.lastCommit[made["Socks"]].P[dongxi.FieldProjectIDs], []string{})
	checkEqual(t, mock.lastCommit[made["- Wool"]].P[dongxi.FieldTaskIDs], []string{made["Socks"]})

	// A closed project is copied whole, and everything in the copy is open.
	mock = setupMockState(t, append(projectHistory(), makeProject("logged", "Logged", completed),
		makeTask("logged-task", "Logged task", completed, inProject("logged"))))
	row := runRows[CreateOutput](t, duplicateCmd, []string{"logged"}, nil)
	checkEqual(t, row.Type, "project")
	made = created(mock.lastCommit)
	checkEqual(t, mock.lastCommit[made["Logged task"]].P[dongxi.FieldStatus], int(dongxi.TaskStatusOpen))

	// A duplicated heading stays in the same project.
	mock = setupMockState(t, history)
	runText(t, duplicateCmd, []string{"heading"}, nil)
	made = created(mock.lastCommit)
	checkEqual(t, len(mock.lastCommit), 3)
	checkEqual(t, mock.lastCommit[made["Packing"]].P[dongxi.FieldProjectIDs], []any{"project"})
	checkEqual(t, mock.lastCommit[made["Socks"]].P[dongxi.FieldHeadingIDs], []string{made["Packing"]})

	setupMockState(t, append(history, makeTask("template", "Water", someday, inProject("project"), repeats(dongxi.FreqUnitDaily, 1))))
	wantError(t, duplicateCmd, []string{"template"}, nil, "can't be duplicated")
	wantError(t, duplicateCmd, []string{"project"}, nil, "can't be duplicated")
}

func TestConvertReplacesTheItem(t *testing.T) {
	history := []map[string]any{
		makeArea("area", "Home"),
		makeTag("tag", "Fun"),
		makeProject("parent", "Parent", inArea("area")),
		makeTask("t", "Party", tagged("tag"), inProject("parent")),
		makeChecklistItem("ci", "Cake", "t"),
	}
	check := func(mock *mockClient) {
		t.Helper()
		made := created(mock.lastCommit)
		checkEqual(t, len(mock.lastCommit), 4)
		checkEqual(t, mock.lastCommit["t"].T, dongxi.ItemTypeDelete)
		checkEqual(t, mock.lastCommit["ci"].T, dongxi.ItemTypeDelete)
		project := mock.lastCommit[made["Party"]].P
		checkEqual(t, project[dongxi.FieldType], int(dongxi.TaskTypeProject))
		checkEqual(t, project[dongxi.FieldDestination], int(dongxi.TaskDestinationAnytime))
		checkEqual(t, project[dongxi.FieldAreaIDs], []string{"area"})
		checkEqual(t, project[dongxi.FieldProjectIDs], []string{})
		checkEqual(t, project[dongxi.FieldTagIDs], []any{"tag"})
		checkEqual(t, mock.lastCommit[made["Cake"]].P[dongxi.FieldProjectIDs], []string{made["Party"]})
	}
	mock := setupMockState(t, history)
	row := runRows[EditOutput](t, convertCmd, []string{"t"}, map[string]string{"to": "project"})
	check(mock)
	checkEqual(t, row.UUID, created(mock.lastCommit)["Party"])

	mock = setupMockState(t, history)
	setStdin(t, `[{"op":"convert","uuid":"t","to":"project"}]`)
	runText(t, batchCmd, nil, nil)
	check(mock)

	setupMockState(t, append(projectHistory(),
		makeTask("template", "Water", someday, repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("copy", "Water", anytime, copyOf("template")),
		makeProject("empty", "Empty")))
	wantError(t, convertCmd, []string{"heading"}, map[string]string{"to": "project"}, "is a heading")
	wantError(t, convertCmd, []string{"template"}, map[string]string{"to": "project"}, "repeats")
	wantError(t, convertCmd, []string{"copy"}, map[string]string{"to": "project"}, "repeats")
	wantError(t, convertCmd, []string{"project"}, map[string]string{"to": "task"}, "is not empty")
	setStdin(t, `[{"op":"convert","uuid":"empty","to":"task"},{"op":"edit","uuid":"empty","title":"X"}]`)
	wantError(t, batchCmd, nil, nil, "separate batch")
	setStdin(t, `[{"op":"move","uuid":"other","project":"empty"},{"op":"convert","uuid":"empty","to":"task"}]`)
	wantError(t, batchCmd, nil, nil, "is not empty")
}

func TestDeleteTagTakesItOffItems(t *testing.T) {
	nested := makeTag("child", "Child")
	nested["child"].(map[string]any)["p"].(map[string]any)[dongxi.FieldParentTagIDs] = []any{"parent"}
	mock := setupMockState(t, []map[string]any{
		makeTag("parent", "Parent"), nested, makeTag("other", "Other"),
		makeTask("both", "Both", with(dongxi.FieldTagIDs, []any{"child", "other"})),
		makeArea("area", "Area", tagged("parent")),
		makeTask("unrelated", "Unrelated", tagged("other")),
	})
	wantError(t, deleteTagCmd, []string{"parent"}, nil,
		`deleting tag "Parent" also deletes 1 nested tag(s) ("Child") and removes tags from 2 item(s); use --yes`)
	checkEqual(t, len(mock.lastCommit), 0)

	runText(t, deleteTagCmd, []string{"parent"}, map[string]string{"yes": "true"})
	checkEqual(t, len(mock.lastCommit), 4)
	checkEqual(t, mock.lastCommit["parent"].T, dongxi.ItemTypeDelete)
	checkEqual(t, mock.lastCommit["child"].T, dongxi.ItemTypeDelete)
	checkEqual(t, mock.lastCommit["both"].P[dongxi.FieldTagIDs], []string{"other"})
	checkEqual(t, asSynced(t, mock.lastCommit["area"].P), map[string]any{"tg": []any{}})
}

func TestEmptyListMessage(t *testing.T) {
	setupMockState(t, nil)
	if out := runText(t, listCmd, nil, nil); !strings.Contains(out, "Inbox is empty") {
		t.Errorf("the default list does not say that it is the Inbox: %s", out)
	}
	if out := runText(t, listCmd, nil, map[string]string{"filter": "today"}); !strings.Contains(out, "(no tasks)") {
		t.Errorf("got %s", out)
	}
}

func TestYearlyRepeatProjection(t *testing.T) {
	setNow(t)
	yearly := func(month, day float64) func(map[string]any) {
		return repeats(dongxi.FreqUnitYearly, 1, dongxi.RepeatOffset, []any{map[string]any{dongxi.OffsetMonth: month, dongxi.OffsetDay: day}})
	}
	s := stateOf(
		makeTask("later", "Later", someday, yearly(11, 24)),
		makeTask("passed", "Passed", someday, yearly(0, 0)),
		makeTask("waiting", "No copy yet", someday, afterCompletion(dongxi.FreqUnitDaily, 1, dongxi.RepeatAnchor, 0.0)),
	)
	got := map[string]float64{}
	for _, row := range s.upcomingTasks(nowFunc()) {
		got[row.uuid] = row.sortDate
	}
	checkEqual(t, got, map[string]float64{"later": utcDay("2026-12-25"), "passed": utcDay("2027-01-01")})
}
