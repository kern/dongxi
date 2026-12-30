package cmd

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

// setNow fixes the clock at noon UTC on Tuesday, March 10, 2026.
func setNow(t *testing.T) {
	t.Helper()
	orig := nowFunc
	nowFunc = func() time.Time { return time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { nowFunc = orig })
}

// utcDay returns the timestamp Things stores for a date such as "2026-03-10".
func utcDay(date string) float64 {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		panic(err)
	}
	return float64(d.Unix())
}

// localNoon returns noon on a date in the local time zone.
func localNoon(year int, month time.Month, day int) float64 {
	return float64(time.Date(year, month, day, 12, 0, 0, 0, time.Local).Unix())
}

// with sets fields, given as alternating keys and values.
func with(pairs ...any) func(map[string]any) {
	return func(p map[string]any) {
		for i := 0; i < len(pairs); i += 2 {
			p[pairs[i].(string)] = pairs[i+1]
		}
	}
}

var (
	anytime   = with(dongxi.FieldDestination, float64(dongxi.TaskDestinationAnytime))
	someday   = with(dongxi.FieldDestination, float64(dongxi.TaskDestinationSomeday))
	completed = with(dongxi.FieldStatus, float64(dongxi.TaskStatusCompleted))
	cancelled = with(dongxi.FieldStatus, float64(dongxi.TaskStatusCancelled))
	inTrash   = with(dongxi.FieldTrashed, true)
)

func index(ix int) func(map[string]any)          { return with(dongxi.FieldIndex, float64(ix)) }
func inArea(uuid string) func(map[string]any)    { return with(dongxi.FieldAreaIDs, []any{uuid}) }
func inProject(uuid string) func(map[string]any) { return with(dongxi.FieldProjectIDs, []any{uuid}) }
func tagged(uuid string) func(map[string]any)    { return with(dongxi.FieldTagIDs, []any{uuid}) }
func copyOf(uuid string) func(map[string]any) {
	return with(dongxi.FieldRepeatTemplateIDs, []any{uuid})
}

// repeats sets a repeat rule anchored on March 1, 2026.
func repeats(unit, amount int, extra ...any) func(map[string]any) {
	rule := map[string]any{
		dongxi.RepeatFreqUnit:   float64(unit),
		dongxi.RepeatFreqAmount: float64(amount),
		dongxi.RepeatAnchor:     utcDay("2026-03-01"),
	}
	with(extra...)(rule)
	return with(dongxi.FieldRepeatRule, rule)
}

// runText runs a command that must succeed and returns what it prints.
func runText(t *testing.T, cmd *cobra.Command, args []string, flags map[string]string) string {
	t.Helper()
	var err error
	out := captureStdout(t, func() { err = runWithFlags(t, cmd, args, flags) })
	resetFlags(cmd, flags)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func resetFlags(cmd *cobra.Command, flags map[string]string) {
	for name := range flags {
		flag := cmd.Flags().Lookup(name)
		_ = flag.Value.Set(flag.DefValue)
		flag.Changed = false
	}
}

// runRows runs a command with JSON output and decodes the result.
func runRows[T any](t *testing.T, cmd *cobra.Command, args []string, flags map[string]string) T {
	t.Helper()
	orig := flagJSON
	flagJSON = true
	defer func() { flagJSON = orig }()
	out := runText(t, cmd, args, flags)
	var rows T
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return rows
}

func rowUUIDs(rows []ItemOutput) []string {
	uuids := []string{}
	for _, row := range rows {
		uuids = append(uuids, row.UUID)
	}
	return uuids
}

func checkEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// checkOrder sorts the items named by want from several starting orders and
// requires the same result each time.
func checkOrder(t *testing.T, s *thingsState, sortItems func([]replayedItem), want ...string) {
	t.Helper()
	for shift := range want {
		start := append(append([]string{}, want[shift:]...), want[:shift]...)
		for range 2 {
			slices.Reverse(start)
			var items []replayedItem
			for _, uuid := range start {
				items = append(items, *s.byUUID[uuid])
			}
			sortItems(items)
			var got []string
			for _, item := range items {
				got = append(got, item.uuid)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("from %v\ngot  %v\nwant %v", start, got, want)
			}
		}
	}
}

func stateOf(history ...map[string]any) *thingsState {
	return buildState(replayHistory(history))
}
