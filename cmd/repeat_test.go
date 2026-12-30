package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

// asSynced returns a value as another device would read it.
func asSynced(t *testing.T, v any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// created returns the items that a commit creates, by title and type.
func created(commit map[string]dongxi.CommitItem) map[string]string {
	out := map[string]string{}
	for uuid, item := range commit {
		if item.T == dongxi.ItemTypeCreate {
			key := toStr(item.P[dongxi.FieldTitle])
			if item.E == dongxi.EntityChecklistItem {
				key = "- " + key
			}
			out[key] = uuid
		}
	}
	return out
}

func wantError(t *testing.T, cmd *cobra.Command, args []string, flags map[string]string, want string) {
	t.Helper()
	err := runWithFlags(t, cmd, args, flags)
	resetFlags(cmd, flags)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got error %v, want %q", err, want)
	}
}

// The expected fields match what the Things apps wrote for the same two rules.
func TestRepeatWritesWhatThingsWrites(t *testing.T) {
	setNow(t)
	day := utcDay
	for _, tt := range []struct {
		name                  string
		flags                 map[string]string
		rule                  map[string]any
		nextDate, createdFrom any
	}{
		{"weekly", map[string]string{"every": "1 weekly"}, map[string]any{
			"rrv": 4.0, "tp": 0.0, "fu": 256.0, "fa": 1.0, "of": []any{map[string]any{"wd": 2.0}},
			"ia": day("2026-03-10"), "sr": day("2026-03-10"), "ed": 64092211200.0, "rc": 0.0, "ts": 0.0,
		}, day("2026-03-17"), day("2026-03-17")},
		{"after completion", map[string]string{"every": "1 monthly", "type": "completion"}, map[string]any{
			"rrv": 4.0, "tp": 1.0, "fu": 8.0, "fa": 1.0, "of": []any{},
			"ia": 0.0, "sr": day("2026-03-10"), "ed": 64092211200.0, "rc": 0.0, "ts": 0.0,
		}, nil, day("2026-03-11")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			history := []map[string]any{
				makeArea("area", "Home"),
				makeTask("t", "Water plants", anytime, inArea("area"), index(-867), with(dongxi.FieldReminderTime, 43200.0)),
				makeChecklistItem("ci", "Balcony", "t"),
			}
			mock := setupMockState(t, history)
			out := runText(t, repeatCmd, []string{"t"}, tt.flags)
			if !strings.Contains(out, "starting 2026-03-10") {
				t.Errorf("output does not give the first date: %s", out)
			}

			checkEqual(t, len(mock.lastCommit), 3)
			templateUUID := created(mock.lastCommit)["Water plants"]
			template := asSynced(t, mock.lastCommit[templateUUID].P)
			want := map[string]any{
				"tt": "Water plants", "tp": 0.0, "ss": 0.0, "st": 2.0, "sr": nil, "tir": tt.nextDate,
				"icsd": tt.createdFrom, "icc": 1.0, "icp": false, "acrd": nil, "rr": tt.rule, "rt": []any{},
				"ar": []any{"area"}, "pr": []any{}, "agr": []any{}, "ix": -867.0, "ato": 43200.0,
				"dd": nil, "sp": nil, "tr": false, "lt": false, "sb": 0.0,
			}
			for field, v := range want {
				if got, ok := template[field]; !ok {
					t.Errorf("template has no %s", field)
				} else {
					checkEqual(t, got, v)
				}
			}

			copied := asSynced(t, mock.lastCommit["t"].P)
			delete(copied, dongxi.FieldModificationDate)
			checkEqual(t, copied, map[string]any{
				"rt": []any{templateUUID}, "sr": day("2026-03-10"), "tir": day("2026-03-10"), "st": 1.0,
			})
			checkEqual(t, mock.lastCommit[created(mock.lastCommit)["- Balcony"]].P[dongxi.FieldTaskIDs], []string{templateUUID})

			// dongxi's own views show the copy in Today and the template under Repeating.
			after := afterCommit(t, history, mock.lastCommit)
			checkEqual(t, taskDestination(after.byUUID["t"].fields, nowFunc()), "today")
			checkEqual(t, after.repeatTemplate(after.byUUID["t"]).uuid, templateUUID)
			rows := after.upcomingTasks(nowFunc())
			checkEqual(t, len(rows), 1)
			checkEqual(t, rows[0].uuid, templateUUID)
			checkEqual(t, rows[0].repeating, true)
		})
	}
}

func TestRepeatDates(t *testing.T) {
	setNow(t) // Tuesday, March 10, 2026.
	date := func(s string) time.Time { return time.Unix(int64(utcDay(s)), 0).UTC() }
	for _, tt := range []struct {
		every, start           string
		flags                  map[string]string
		first, next, last, off string
	}{
		{every: "1 day", start: "2026-03-10", first: "2026-03-10", next: "2026-03-11", off: `[{"dy":0}]`},
		{every: "3 days", start: "2026-03-10", first: "2026-03-10", next: "2026-03-13", off: `[{"dy":0}]`},
		{every: "1 week", start: "2026-03-10", flags: map[string]string{"days": "mon, Wed,friday"}, first: "2026-03-11", next: "2026-03-13", off: `[{"wd":1},{"wd":3},{"wd":5}]`},
		{every: "2 weeks", start: "2026-03-10", flags: map[string]string{"days": "mon"}, first: "2026-03-16", next: "2026-03-30", off: `[{"wd":1}]`},
		{every: "1 month", start: "2026-03-10", first: "2026-03-10", next: "2026-04-10", off: `[{"dy":9}]`},
		{every: "3 months", start: "2026-12-31", first: "2026-12-31", next: "2027-03-31", off: `[{"dy":30}]`},
		{every: "1 month", start: "2026-01-31", first: "2026-01-31", next: "2026-02-28", off: `[{"dy":30}]`},
		{every: "1 year", start: "2026-03-10", first: "2026-03-10", next: "2027-03-10", off: `[{"dy":9,"mo":2}]`},
		{every: "2 years", start: "2028-02-29", first: "2028-02-29", next: "2030-02-28", off: `[{"dy":28,"mo":1}]`},
		{every: "1 daily", start: "2026-03-10", flags: map[string]string{"end-date": "2026-03-20"}, first: "2026-03-10", next: "2026-03-11", last: "2026-03-20", off: `[{"dy":0}]`},
		{every: "1 weekly", start: "2026-03-10", flags: map[string]string{"end-count": "3"}, first: "2026-03-10", next: "2026-03-17", last: "2026-03-24", off: `[{"wd":2}]`},
		{every: "1 yearly", start: "2026-03-10", flags: map[string]string{"end-count": "2"}, first: "2026-03-10", next: "2027-03-10", last: "2027-03-10", off: `[{"dy":9,"mo":2}]`},
	} {
		t.Run(tt.every+" from "+tt.start, func(t *testing.T) {
			for name, value := range tt.flags {
				if err := repeatCmd.Flags().Set(name, value); err != nil {
					t.Fatal(err)
				}
			}
			defer resetFlags(repeatCmd, tt.flags)
			got, err := newRepeatSchedule(tt.every, date(tt.start))
			if err != nil {
				t.Fatal(err)
			}
			checkEqual(t, got.first, date(tt.first))
			checkEqual(t, got.next, date(tt.next))
			last := float64(dongxi.RepeatEndNever)
			if tt.last != "" {
				last = utcDay(tt.last)
			}
			checkEqual(t, toFloat(got.rule[dongxi.RepeatEndDate]), last)
			checkEqual(t, toFloat(got.rule[dongxi.RepeatAnchor]), utcDay(tt.first))
			checkEqual(t, toFloat(got.rule[dongxi.RepeatScheduledRef]), utcDay(tt.start))
			offsets, _ := json.Marshal(got.rule[dongxi.RepeatOffset])
			checkEqual(t, string(offsets), tt.off)
		})
	}
}

func TestRepeatStartsOnALaterStartDate(t *testing.T) {
	setNow(t)
	mock := setupMockState(t, []map[string]any{
		makeTask("t", "Later", someday, with(dongxi.FieldScheduledDate, utcDay("2026-04-15"))),
	})
	row := runRows[RepeatOutput](t, repeatCmd, []string{"t"}, map[string]string{"every": "1 monthly"})
	checkEqual(t, row.Action, "set repeat: 1 monthly")
	copied := asSynced(t, mock.lastCommit["t"].P)
	checkEqual(t, copied["sr"], utcDay("2026-04-15"))
	checkEqual(t, copied["st"], 2.0)
}

func TestRepeatRefusals(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeArea("area", "Area"),
		makeTask("t", "Plain"),
		makeProject("project", "Project"),
		makeHeading("heading", "Heading", "project"),
		makeTask("template", "Template", someday, repeats(dongxi.FreqUnitDaily, 1)),
		makeTask("copy", "Copy", anytime, copyOf("template")),
		makeTask("done", "Done", completed),
		makeTask("trashed", "Trashed", inTrash),
		makeTask("due", "Due", with(dongxi.FieldDeadline, utcDay("2026-04-01"))),
		makeProject("repeating", "Repeating project", copyOf("template")),
		makeTask("inside", "Inside", inProject("repeating")),
	})
	daily := map[string]string{"every": "1 daily"}
	for uuid, want := range map[string]string{
		"missing": "no item found", "area": "not a to-do", "heading": "not a to-do", "project": "can't make projects repeat",
		"template": "already repeats", "copy": "already repeats", "done": "already closed", "trashed": "in the Trash",
		"due": "clear the deadline", "inside": "in a repeating project",
	} {
		wantError(t, repeatCmd, []string{uuid}, daily, want)
	}
	for _, tt := range []struct {
		flags map[string]string
		want  string
	}{
		{nil, "specify --every"},
		{map[string]string{"clear": "true"}, "Repeat > Stop"},
		{map[string]string{"every": "daily"}, "frequency must be"},
		{map[string]string{"every": "0 daily"}, "1 to 1000"},
		{map[string]string{"every": "x daily"}, "1 to 1000"},
		{map[string]string{"every": "1 fortnight"}, "unknown unit"},
		{map[string]string{"every": "1 daily", "type": "sometimes"}, "unknown repeat type"},
		{map[string]string{"every": "1 daily", "days": "mon"}, "needs a weekly"},
		{map[string]string{"every": "1 weekly", "days": "mon,xyz"}, "unknown weekday"},
		{map[string]string{"every": "1 weekly", "type": "completion", "days": "mon"}, "need a fixed schedule"},
		{map[string]string{"every": "1 weekly", "end-date": "soon"}, "parse --end-date"},
		{map[string]string{"every": "1 weekly", "end-date": "2026-03-16"}, "ends before its second date, 2026-03-17"},
		{map[string]string{"every": "1 weekly", "end-count": "1"}, "from 2 to 1000"},
		{map[string]string{"every": "1 weekly", "end-count": "3", "end-date": "2026-04-16"}, "either --end-date or --end-count"},
	} {
		wantError(t, repeatCmd, []string{"t"}, tt.flags, tt.want)
	}
}

func TestRepeatServiceErrors(t *testing.T) {
	daily := map[string]string{"every": "1 daily"}
	setupMockStateErr(t, errors.New("load failed"))
	wantError(t, repeatCmd, []string{"t"}, daily, "load failed")
	mock := setupMockState(t, []map[string]any{makeTask("t", "T")})
	mock.commitErr = errors.New("commit failed")
	wantError(t, repeatCmd, []string{"t"}, daily, "commit failed")
	mock.getHistoryErr = errors.New("history failed")
	wantError(t, repeatCmd, []string{"t"}, daily, "history failed")
}
