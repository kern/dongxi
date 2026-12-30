package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
)

func repeatFixture() []map[string]any {
	never := float64(dongxi.RepeatEndNever)
	due := with(dongxi.FieldScheduledDate, utcDay("2026-03-05"))
	return []map[string]any{
		makeTask("s2", "Second", anytime, with(dongxi.FieldScheduledDate, utcDay("2026-03-12"))),
		makeTask("s1", "First", anytime, with(dongxi.FieldScheduledDate, utcDay("2026-03-12"))),
		// Starts one day before each deadline.
		makeTask("rent", "Pay rent", someday, with(dongxi.FieldDeadline, never),
			repeats(dongxi.FreqUnitDaily, 1, dongxi.RepeatTimeShift, -1.0)),
		// Due three days after the last completion on March 9. A trashed copy does not count.
		makeTask("filter", "Change filter", someday, repeats(dongxi.FreqUnitDaily, 3, dongxi.RepeatType, 1.0)),
		makeTask("filter-done", "Change filter", completed, copyOf("filter"), with(dongxi.FieldStopDate, utcDay("2026-03-09"))),
		makeTask("filter-trash", "Change filter", completed, inTrash, copyOf("filter"), with(dongxi.FieldStopDate, utcDay("2026-03-10"))),
		// Waiting for the open copy to be completed.
		makeTask("w1", "Waiting 1", someday, repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldTodayIndex, 2.0)),
		makeTask("w2", "Waiting 2", someday, repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldTodayIndex, 2.0)),
		makeTask("w3", "Waiting 3", someday, repeats(dongxi.FreqUnitDaily, 1), with(dongxi.FieldTodayIndex, 1.0)),
		makeTask("w1-copy", "Waiting 1", anytime, copyOf("w1"), due),
		makeTask("w2-copy", "Waiting 2", anytime, copyOf("w2"), due),
		makeTask("w3-copy", "Waiting 3", anytime, copyOf("w3"), due),
	}
}

func TestUpcomingRepeats(t *testing.T) {
	setNow(t)
	setupMockState(t, repeatFixture())

	checkEqual(t, runText(t, upcomingCmd, nil, nil), `2026-03-11 (Wed)
  Pay rent (deadline: 2026-03-12)  [rent]

2026-03-12 (Thu)
  Change filter  [filter]
  First  [s1]
  Second  [s2]

Repeating To-Dos
  Waiting 3  [w3]
  Waiting 1  [w1]
  Waiting 2  [w2]

7 task(s)
`)

	rows := runRows[[]ItemOutput](t, upcomingCmd, nil, nil)
	checkEqual(t, rowUUIDs(rows), []string{"rent", "filter", "s1", "s2", "w3", "w1", "w2"})
	rent := rows[0]
	if !rent.Projected || rent.Destination != "upcoming" || rent.Scheduled != "2026-03-11" || rent.Deadline != "2026-03-12" {
		t.Errorf("projected row = %+v", rent)
	}
	if rows[2].Projected || !rows[4].WaitingForCompletion {
		t.Errorf("s1 projected = %v, w3 waiting = %v", rows[2].Projected, rows[4].WaitingForCompletion)
	}
}

func TestListRepeating(t *testing.T) {
	setNow(t)
	setupMockState(t, repeatFixture())

	out := runText(t, listCmd, nil, map[string]string{"filter": "repeating"})
	checkEqual(t, out, `  Waiting 1  [w1-copy]
  Waiting 2  [w2-copy]
  Waiting 3  [w3-copy]
  Pay rent  (2026-03-11)  [rent]
  Change filter  (2026-03-12)  [filter]
  Waiting 3  (waiting)  [w3]
  Waiting 1  (waiting)  [w1]
  Waiting 2  (waiting)  [w2]

8 task(s)
`)

	rows := runRows[[]ItemOutput](t, listCmd, nil, map[string]string{"filter": "repeating"})
	if rows[0].RepeatTemplateUUID != "w1" || rows[0].RepeatTemplate != "Waiting 1" {
		t.Errorf("copy = %+v", rows[0])
	}
	if !rows[3].Projected || !rows[5].WaitingForCompletion {
		t.Errorf("rent = %+v\nw3 = %+v", rows[3], rows[5])
	}
}

func TestSortRepeating(t *testing.T) {
	setNow(t)
	daily := repeats(dongxi.FreqUnitDaily, 1)
	invalid := repeats(0, 1)
	s := stateOf(
		makeArea("a1", "First", index(1)),
		makeArea("a2", "Second", index(2)),
		makeProject("p1", "Project", inArea("a1"), index(5)),
		makeTask("copy-1", "", inArea("a1"), index(1)),
		makeTask("copy-2a", "", inArea("a1"), index(2)),
		makeTask("copy-2b", "", inArea("a1"), index(2)),
		makeTask("soon", "", inArea("a1"), daily),
		makeTask("later", "", inArea("a1"), repeats(dongxi.FreqUnitDaily, 12)),
		makeTask("undated-1", "", inArea("a1"), invalid, with(dongxi.FieldTodayIndex, 1.0)),
		makeTask("undated-2", "", inArea("a1"), invalid, with(dongxi.FieldTodayIndex, 2.0)),
		makeTask("in-project", "", inProject("p1"), daily),
		makeTask("in-a2", "", inArea("a2"), daily),
	)
	checkOrder(t, s, func(items []replayedItem) { s.sortRepeating(items, nowFunc()) },
		"copy-1", "copy-2a", "copy-2b", "soon", "later", "undated-1", "undated-2", "in-project", "in-a2")
}

func TestProjectedRepeatDateRules(t *testing.T) {
	setNow(t)
	tomorrow := time.Date(2026, time.March, 11, 0, 0, 0, 0, time.UTC)
	const none = "0001-01-01"
	offsets := func(values ...any) []any { return values }
	day := func(n int) map[string]any { return map[string]any{dongxi.OffsetDay: n} }
	stopped := repeatHistory{lastStop: utcDay("2026-03-09"), count: 1}

	tests := []struct {
		name         string
		unit, amount int
		extra        []any
		history      repeatHistory
		want         string
	}{
		{"every four days", dongxi.FreqUnitDaily, 4, nil, repeatHistory{}, "2026-03-13"},
		{"starts in the future", dongxi.FreqUnitDaily, 1, []any{dongxi.RepeatAnchor, utcDay("2026-04-01")}, repeatHistory{}, "2026-04-01"},
		{"zero amount", dongxi.FreqUnitDaily, 0, nil, repeatHistory{}, none},
		{"no anchor", dongxi.FreqUnitDaily, 1, []any{dongxi.RepeatAnchor, 0}, repeatHistory{}, none},
		{"count reached", dongxi.FreqUnitDaily, 1, []any{dongxi.RepeatCount, 1}, stopped, none},
		{"past the end date", dongxi.FreqUnitDaily, 1, []any{dongxi.RepeatEndDate, utcDay("2026-03-10")}, repeatHistory{}, none},
		{"unknown unit", 1, 1, []any{dongxi.RepeatOffset, offsets(day(1))}, repeatHistory{}, none},
		{"days after completion", dongxi.FreqUnitDaily, 3, []any{dongxi.RepeatType, 1}, stopped, "2026-03-12"},
		{"weeks after completion", dongxi.FreqUnitWeekly, 2, []any{dongxi.RepeatType, 1}, stopped, "2026-03-23"},
		{"unknown unit after completion", 1, 1, []any{dongxi.RepeatType, 1}, stopped, none},
		{"skips an invalid offset", dongxi.FreqUnitMonthly, 1, []any{dongxi.RepeatOffset, offsets("bad", day(19))}, repeatHistory{}, "2026-03-20"},
		{"day already passed this month", dongxi.FreqUnitMonthly, 1, []any{dongxi.RepeatOffset, offsets(day(4))}, repeatHistory{}, "2026-04-05"},
		{"day past the end of the month", dongxi.FreqUnitMonthly, 1,
			[]any{dongxi.RepeatAnchor, utcDay("2027-02-01"), dongxi.RepeatOffset, offsets(day(30))}, repeatHistory{}, "2027-02-28"},
		{"day before the start of the month", dongxi.FreqUnitMonthly, 1,
			[]any{dongxi.RepeatAnchor, utcDay("2027-02-01"), dongxi.RepeatOffset, offsets(day(-40))}, repeatHistory{}, "2027-02-01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields := map[string]any{}
			repeats(tt.unit, tt.amount, tt.extra...)(fields)
			rule := fields[dongxi.FieldRepeatRule].(map[string]any)
			checkEqual(t, projectedRepeatDate(rule, tt.history, tomorrow).Format("2006-01-02"), tt.want)
		})
	}
}

func TestShowRepeat(t *testing.T) {
	setupMockState(t, repeatFixture())
	if out := runText(t, showCmd, []string{"w1"}, nil); !strings.Contains(out, "Repeat rule:") || !strings.Contains(out, `"fu":16`) {
		t.Errorf("template = %s", out)
	}
	if out := runText(t, showCmd, []string{"w1-copy"}, nil); !strings.Contains(out, "Waiting 1  [w1]") {
		t.Errorf("copy = %s", out)
	}
}
