package cmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

func afterCompletion(unit, amount int, extra ...any) func(map[string]any) {
	return repeats(unit, amount, append([]any{
		dongxi.RepeatType, float64(dongxi.RepeatAfterCompletion),
		dongxi.RepeatEndDate, float64(dongxi.RepeatEndNever),
	}, extra...)...)
}

// The Things apps write exactly these two template fields when a copy that
// repeats after completion is closed or reopened.
func TestClosingACopySchedulesTheNext(t *testing.T) {
	setNow(t)
	for _, tt := range []struct {
		name string
		rule func(map[string]any)
		next string
	}{
		{"days", afterCompletion(dongxi.FreqUnitDaily, 10), "2026-03-20"},
		{"weeks", afterCompletion(dongxi.FreqUnitWeekly, 3), "2026-03-31"},
		{"months", afterCompletion(dongxi.FreqUnitMonthly, 1), "2026-04-10"},
		{"years", afterCompletion(dongxi.FreqUnitYearly, 1), "2027-03-10"},
		{"earlier start", afterCompletion(dongxi.FreqUnitMonthly, 1, dongxi.RepeatTimeShift, -7.0), "2026-04-03"},
	} {
		history := []map[string]any{
			makeTask("template", "Water", someday, tt.rule),
			makeTask("copy", "Water", anytime, copyOf("template")),
		}
		want := map[string]any{"acrd": utcDay("2026-03-10"), "tir": utcDay(tt.next)}
		for name, cmd := range map[string]*cobra.Command{"complete": completeCmd, "cancel": cancelCmd} {
			t.Run(tt.name+" "+name, func(t *testing.T) {
				mock := setupMockState(t, history)
				runText(t, cmd, []string{"copy"}, nil)
				checkEqual(t, asSynced(t, mock.lastCommit["template"].P), want)

				mock = setupMockState(t, history)
				setStdin(t, `[{"op":"`+name+`","uuid":"copy"}]`)
				runText(t, batchCmd, nil, nil)
				checkEqual(t, asSynced(t, mock.lastCommit["template"].P), want)
			})
		}
	}
}

func TestReopeningACopyClearsTheNext(t *testing.T) {
	setNow(t)
	mock := setupMockState(t, []map[string]any{
		makeTask("template", "Water", someday, afterCompletion(dongxi.FreqUnitDaily, 1)),
		makeTask("copy", "Water", anytime, completed, copyOf("template")),
	})
	runText(t, reopenCmd, []string{"copy"}, nil)
	checkEqual(t, asSynced(t, mock.lastCommit["template"].P), map[string]any{"acrd": nil, "tir": nil})

	// The copy is already closed, so the date stays as it is.
	runText(t, cancelCmd, []string{"copy"}, nil)
	checkEqual(t, len(mock.lastCommit), 1)
}

func TestClosingLeavesOtherTemplatesAlone(t *testing.T) {
	setNow(t)
	for name, template := range map[string]map[string]any{
		"fixed schedule": makeTask("template", "Water", someday, repeats(dongxi.FreqUnitDaily, 1)),
		"trashed":        makeTask("template", "Water", someday, inTrash, afterCompletion(dongxi.FreqUnitDaily, 1)),
		"stopped":        makeTask("template", "Water", someday),
		"deleted":        makeTask("other", "Other"),
	} {
		t.Run(name, func(t *testing.T) {
			mock := setupMockState(t, []map[string]any{template, makeTask("copy", "Water", anytime, copyOf("template"))})
			runText(t, completeCmd, []string{"copy"}, nil)
			checkEqual(t, len(mock.lastCommit), 1)
		})
	}
}

func TestClosingACopyWithAnUnclearNextDate(t *testing.T) {
	setNow(t)
	for name, change := range map[string]func(map[string]any){
		"count":        afterCompletion(dongxi.FreqUnitDaily, 1, dongxi.RepeatCount, 3.0),
		"ended":        afterCompletion(dongxi.FreqUnitDaily, 1, dongxi.RepeatEndDate, utcDay("2026-03-10")),
		"unknown unit": afterCompletion(99, 1),
		"no amount":    afterCompletion(dongxi.FreqUnitDaily, 0),
		"paused repeat": func(p map[string]any) {
			afterCompletion(dongxi.FreqUnitDaily, 1)(p)
			p[dongxi.FieldRepeatPaused] = true
		},
	} {
		t.Run(name, func(t *testing.T) {
			setupMockState(t, []map[string]any{
				makeTask("template", "Water", someday, change),
				makeTask("copy", "Water", anytime, copyOf("template")),
			})
			wantError(t, completeCmd, []string{"copy"}, nil, "can't tell when")
		})
	}
}

func TestRepeatingItemsRefuseUnsafeChanges(t *testing.T) {
	setNow(t)
	setupMockState(t, []map[string]any{
		makeTask("template", "Water", someday, afterCompletion(dongxi.FreqUnitDaily, 1)),
		makeTask("copy", "Water", anytime, copyOf("template")),
	})
	for _, cmd := range []*cobra.Command{completeCmd, cancelCmd, reopenCmd} {
		wantError(t, cmd, []string{"template"}, nil, "is the template")
	}
	wantError(t, trashCmd, []string{"copy"}, nil, "would end the repeat")
	wantError(t, editCmd, []string{"template"}, map[string]string{"scheduled": "2026-04-01"}, "change the rule in Things")
	wantError(t, moveCmd, []string{"template"}, map[string]string{"destination": "today"}, "change the rule in Things")
	wantError(t, reorderCmd, []string{"template"}, map[string]string{"today": "true", "top": "true"}, "change the rule in Things")
	for op, want := range map[string]string{
		`{"op":"complete","uuid":"template"}`:                     "operation 0 (complete): ",
		`{"op":"trash","uuid":"copy"}`:                            "would end the repeat",
		`{"op":"move","uuid":"template","destination":"today"}`:   "change the rule in Things",
		`{"op":"edit","uuid":"template","deadline":"2026-04-01"}`: "change the rule in Things",
	} {
		setStdin(t, "["+op+"]")
		wantError(t, batchCmd, nil, nil, want)
	}
}

func projectHistory() []map[string]any {
	return []map[string]any{
		makeProject("project", "Trip"),
		makeHeading("heading", "Packing", "project"),
		makeTask("direct", "Book", anytime, inProject("project")),
		makeTask("nested", "Socks", anytime, with(dongxi.FieldHeadingIDs, []any{"heading"})),
		makeTask("done", "Passport", anytime, completed, inProject("project")),
		makeTask("trashed", "Old", anytime, inTrash, inProject("project")),
		makeTask("other", "Elsewhere", anytime),
	}
}

func TestClosingAProject(t *testing.T) {
	history := projectHistory()
	setupMockState(t, history)
	wantError(t, completeCmd, []string{"project"}, nil, "still has 2 open to-do(s)")
	wantError(t, completeCmd, []string{"project"}, map[string]string{"open-todos": "ignore"}, "must be complete or cancel")

	for choice, want := range map[string]dongxi.TaskStatus{"complete": dongxi.TaskStatusCompleted, "cancel": dongxi.TaskStatusCancelled} {
		check := func(mock *mockClient) {
			t.Helper()
			checkEqual(t, len(mock.lastCommit), 4)
			checkEqual(t, mock.lastCommit["direct"].P[dongxi.FieldStatus], int(want))
			checkEqual(t, mock.lastCommit["nested"].P[dongxi.FieldStatus], int(want))
			checkEqual(t, mock.lastCommit["heading"].P[dongxi.FieldStatus], int(dongxi.TaskStatusCompleted))
			checkEqual(t, mock.lastCommit["project"].P[dongxi.FieldStatus], int(dongxi.TaskStatusCompleted))
		}
		mock := setupMockState(t, history)
		runText(t, completeCmd, []string{"project"}, map[string]string{"open-todos": choice})
		check(mock)

		mock = setupMockState(t, history)
		setStdin(t, fmt.Sprintf(`[{"op":"complete","uuid":"project","open_todos":%q}]`, choice))
		out := runText(t, batchCmd, nil, nil)
		check(mock)
		if !strings.Contains(out, "4 item(s) committed") {
			t.Errorf("batch does not count every change: %s", out)
		}
	}

	// To-dos that the same request closes or moves away are not open anymore.
	mock := setupMockState(t, history)
	setStdin(t, `[{"op":"complete","uuid":"project"},{"op":"complete","uuid":"direct"},{"op":"move","uuid":"nested","project":""},{"op":"trash","uuid":"nested"}]`)
	runText(t, batchCmd, nil, nil)
	checkEqual(t, len(mock.lastCommit), 4)

	// Reopening brings back the headings that were closed with the project.
	mock = setupMockState(t, history)
	runText(t, completeCmd, []string{"project"}, map[string]string{"open-todos": "complete"})
	closed := append(history, asSynced(t, mock.lastCommit))
	mock = setupMockState(t, closed)
	runText(t, reopenCmd, []string{"project"}, nil)
	checkEqual(t, len(mock.lastCommit), 2)
	checkEqual(t, mock.lastCommit["heading"].P[dongxi.FieldStatus], int(dongxi.TaskStatusOpen))
}

func TestClosingAProjectWithRepeats(t *testing.T) {
	setNow(t)
	complete := map[string]string{"open-todos": "complete"}
	setupMockState(t, append(projectHistory(), makeTask("template", "Water", someday, inProject("project"), repeats(dongxi.FreqUnitDaily, 1))))
	wantError(t, completeCmd, []string{"project"}, complete, "contains the repeating to-do")

	// A copy that was moved in keeps its template elsewhere.
	setupMockState(t, append(projectHistory(),
		makeTask("template", "Water", someday, afterCompletion(99, 1)),
		makeTask("copy", "Water", anytime, inProject("project"), copyOf("template"))))
	wantError(t, completeCmd, []string{"project"}, complete, "can't tell when")
}
