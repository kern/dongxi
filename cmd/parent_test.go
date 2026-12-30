package cmd

import (
	"encoding/json"
	"testing"

	"github.com/kern/dongxi/dongxi"
)

var parentFixture = []map[string]any{
	makeArea("area", "Area"),
	makeProject("project", "Project"),
	makeProject("other", "Other"),
	makeTask("heading", "Heading", inProject("project"), with(dongxi.FieldType, int(dongxi.TaskTypeHeading), dongxi.FieldDestination, 1)),
	makeTask("inbox", "Inbox item", with(dongxi.FieldDestination, 0)),
	makeTask("filed", "Under a heading", with(dongxi.FieldHeadingIDs, []any{"heading"}, dongxi.FieldDestination, 1)),
	makeTask("in-area", "In an area", inArea("area"), with(dongxi.FieldDestination, 1)),
	makeTask("lost", "Under a missing heading", with(dongxi.FieldHeadingIDs, []any{"gone"}, dongxi.FieldDestination, 1)),
}

// parentAfter applies a commit to the fixture and describes where the item is.
func parentAfter(t *testing.T, commit map[string]dongxi.CommitItem, uuid string) string {
	t.Helper()
	encoded, err := json.Marshal(commit)
	if err != nil {
		t.Fatal(err)
	}
	var change map[string]any
	if err := json.Unmarshal(encoded, &change); err != nil {
		t.Fatal(err)
	}
	item := stateOf(append(append([]map[string]any{}, parentFixture...), change)...).byUUID[uuid]
	got := map[string]any{"st": toInt(item.fields[dongxi.FieldDestination])}
	for _, f := range []string{"ar", "pr", "agr", "dl"} {
		if ids := toStringSlice(item.fields[f]); len(ids) > 0 {
			got[f] = ids[0]
		}
	}
	out, _ := json.Marshal(got)
	return string(out)
}

func TestMoveParent(t *testing.T) {
	tests := []struct {
		name, uuid string
		to         map[string]string
		want       string
	}{
		{"inbox to project", "inbox", map[string]string{"project": "project"}, `{"pr":"project","st":1}`},
		{"inbox to heading", "inbox", map[string]string{"heading": "heading"}, `{"agr":"heading","st":1}`},
		{"inbox to area", "inbox", map[string]string{"area": "area"}, `{"ar":"area","st":1}`},
		{"inbox to someday in an area", "inbox", map[string]string{"area": "area", "destination": "someday"}, `{"ar":"area","st":2}`},
		{"area to heading", "in-area", map[string]string{"heading": "heading"}, `{"agr":"heading","st":1}`},
		{"heading to another project", "filed", map[string]string{"project": "other"}, `{"pr":"other","st":1}`},
		{"heading to area", "filed", map[string]string{"area": "area"}, `{"ar":"area","st":1}`},
		{"project and heading", "inbox", map[string]string{"project": "project", "heading": "heading"}, `{"agr":"heading","st":1}`},
		{"clear heading keeps the project", "filed", map[string]string{"heading": ""}, `{"pr":"project","st":1}`},
		{"clear heading and project", "filed", map[string]string{"heading": "", "project": ""}, `{"st":1}`},
		{"clear missing heading", "lost", map[string]string{"heading": ""}, `{"st":1}`},
		{"clear area", "in-area", map[string]string{"area": ""}, `{"st":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := setupMockState(t, parentFixture)
			runText(t, moveCmd, []string{tt.uuid}, tt.to)
			checkEqual(t, parentAfter(t, mock.lastCommit, tt.uuid), tt.want)
		})
		t.Run(tt.name+" in a batch", func(t *testing.T) {
			mock := setupMockState(t, parentFixture)
			op := map[string]string{"op": "move", "uuid": tt.uuid}
			for k, v := range tt.to {
				op[k] = v
			}
			input, _ := json.Marshal([]any{op})
			setStdin(t, string(input))
			runText(t, batchCmd, nil, nil)
			checkEqual(t, parentAfter(t, mock.lastCommit, tt.uuid), tt.want)
		})
	}
}

func TestCreateParent(t *testing.T) {
	tests := []struct {
		name  string
		flags map[string]string
		want  string
	}{
		{"inbox", nil, `{"st":0}`},
		{"project", map[string]string{"project": "project"}, `{"pr":"project","st":1}`},
		{"heading", map[string]string{"heading": "heading"}, `{"agr":"heading","st":1}`},
		{"project and heading", map[string]string{"project": "project", "heading": "heading"}, `{"agr":"heading","st":1}`},
		{"someday in an area", map[string]string{"area": "area", "destination": "someday"}, `{"ar":"area","st":2}`},
		{"new project", map[string]string{"type": "project"}, `{"st":1}`},
		{"new heading", map[string]string{"type": "heading", "project": "project"}, `{"pr":"project","st":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := startCloud(t, parentFixture...)
			login(t)
			flags := map[string]string{"title": "New"}
			for k, v := range tt.flags {
				flags[k] = v
			}
			runText(t, createCmd, nil, flags)
			// Creating an item takes two commits.
			items := stateOf(cloud.items...).items
			created := items[len(items)-1].uuid
			fields := stateOf(cloud.items...).byUUID[created].fields
			commit := map[string]dongxi.CommitItem{created: {T: dongxi.ItemTypeCreate, E: dongxi.EntityTask, P: fields}}
			checkEqual(t, parentAfter(t, commit, created), tt.want)
		})
	}
}

// A repeat saved today must next fall on this day of the month.
func TestMonthlyRepeatDay(t *testing.T) {
	setNow(t)
	rule := func(day int) map[string]any {
		fields := map[string]any{}
		repeats(dongxi.FreqUnitMonthly, 1, dongxi.RepeatOffset, []any{map[string]any{"dy": day}})(fields)
		return fields[dongxi.FieldRepeatRule].(map[string]any)
	}
	tomorrow := nowFunc().UTC().Truncate(24*60*60*1e9).AddDate(0, 0, 1)
	for day, want := range map[int]string{0: "2026-04-01", 22: "2026-03-23", 30: "2026-03-31", -1: "2026-03-31"} {
		checkEqual(t, projectedRepeatDate(rule(day), repeatHistory{}, tomorrow).Format("2006-01-02"), want)
	}
}
