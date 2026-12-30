package cmd

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var upcomingCmd = &cobra.Command{
	Use:   "upcoming",
	Short: "Show tasks with a scheduled date, grouped by date",
	RunE:  runUpcoming,
}

func runUpcoming(cmd *cobra.Command, args []string) error {
	s, _, _, err := loadScope(scope{kinds: []itemKind{kindActive, kindClosedCopy}})
	if err != nil {
		return err
	}

	tasks := s.upcomingTasks(nowFunc())

	if flagJSON {
		out := []ItemOutput{}
		for _, t := range tasks {
			item := s.itemToOutput(t.item)
			if t.projected {
				item = projectedUpcomingItem(item, t)
			}
			item.WaitingForCompletion = t.repeating
			out = append(out, item)
		}
		return printJSON(out)
	}

	// Group by date for human-readable output.
	lastDate := ""
	printedRepeating := false
	for _, t := range tasks {
		dateStr := time.Unix(int64(t.sortDate), 0).UTC().Format("2006-01-02")
		if t.repeating {
			if !printedRepeating {
				if lastDate != "" {
					fmt.Println()
				}
				fmt.Println("Repeating To-Dos")
				printedRepeating = true
			}
		} else if dateStr != lastDate {
			if lastDate != "" {
				fmt.Println()
			}
			// Format with weekday for readability.
			dt := time.Unix(int64(t.sortDate), 0).UTC()
			fmt.Printf("%s (%s)\n", dateStr, dt.Weekday().String()[:3])
			lastDate = dateStr
		}
		dl := ""
		if t.deadline > 0 {
			dl = fmt.Sprintf(" (deadline: %s)", time.Unix(int64(t.deadline), 0).UTC().Format("2006-01-02"))
		}
		fmt.Printf("  %s%s  [%s]\n", t.title, dl, t.uuid)
	}

	if len(tasks) == 0 {
		fmt.Println("  (no upcoming tasks)")
	} else {
		fmt.Printf("\n%d task(s)\n", len(tasks))
	}
	return nil
}

type scheduledTask struct {
	item      *replayedItem
	title     string
	uuid      string
	deadline  float64
	sortDate  float64
	repeating bool
	projected bool
}

func projectedUpcomingItem(item ItemOutput, date scheduledTask) ItemOutput {
	item.Projected = true
	item.Destination = "upcoming"
	item.Scheduled = time.Unix(int64(date.sortDate), 0).UTC().Format("2006-01-02")
	if date.deadline > 0 {
		item.Deadline = time.Unix(int64(date.deadline), 0).UTC().Format("2006-01-02")
	}
	return item
}

func (s *thingsState) upcomingTasks(now time.Time) []scheduledTask {
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	var tasks []scheduledTask
	// Generated occurrences link back to the template by UUID.
	repeats := make(map[string]repeatHistory)
	for i := range s.items {
		item := &s.items[i]
		f := item.fields
		template := firstString(f[dongxi.FieldRepeatTemplateIDs])
		if template == "" || !item.isTaskEntity() {
			continue
		}
		history := repeats[template]
		history.count++
		if !toBool(f[dongxi.FieldTrashed]) && !s.isOrphanedByTrashedParent(item) {
			if dongxi.TaskStatus(toInt(f[dongxi.FieldStatus])) == dongxi.TaskStatusOpen {
				history.openDate = math.Max(history.openDate, toFloat(f[dongxi.FieldScheduledDate]))
			} else {
				history.lastStop = math.Max(history.lastStop, toFloat(f[dongxi.FieldStopDate]))
			}
		}
		repeats[template] = history
	}
	for i := range s.items {
		item := &s.items[i]
		if !item.isTaskEntity() {
			continue
		}
		if toInt(item.fields[dongxi.FieldType]) != int(dongxi.TaskTypeTask) {
			continue
		}
		if toInt(item.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen) {
			continue
		}
		if toBool(item.fields[dongxi.FieldTrashed]) || s.isOrphanedByTrashedParent(item) {
			continue
		}

		sr := toFloat(item.fields[dongxi.FieldScheduledDate])
		dd := taskDeadline(item.fields)

		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
		}
		sortDate := sr
		if sortDate == 0 {
			sortDate = dd
		}
		var repeating, projected bool
		if rule, ok := item.fields[dongxi.FieldRepeatRule].(map[string]any); ok && sr == 0 {
			if toBool(item.fields[dongxi.FieldRepeatPaused]) {
				continue
			}
			history := repeats[item.uuid]
			hasDeadline := toFloat(item.fields[dongxi.FieldDeadline]) > 0
			if history.openDate > 0 && !hasDeadline {
				repeating = true
				sortDate = history.openDate
			} else if occurrence := projectedRepeatDate(rule, history, tomorrow); !occurrence.IsZero() {
				start := occurrence.AddDate(0, 0, toInt(rule[dongxi.RepeatTimeShift]))
				sortDate = float64(start.Unix())
				projected = true
				if hasDeadline {
					dd = float64(occurrence.Unix())
				}
			}
		}
		if !repeating && sortDate < float64(tomorrow.Unix()) {
			continue
		}
		tasks = append(tasks, scheduledTask{item: item, title: title, uuid: item.uuid, deadline: dd, sortDate: sortDate, repeating: repeating, projected: projected})
	}

	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].repeating != tasks[j].repeating {
			return !tasks[i].repeating
		}
		a, b := tasks[i], tasks[j]
		if a.repeating {
			indexA := toInt(a.item.fields[dongxi.FieldTodayIndex])
			indexB := toInt(b.item.fields[dongxi.FieldTodayIndex])
			if indexA != indexB {
				return indexA < indexB
			}
		} else if a.sortDate != b.sortDate {
			return a.sortDate < b.sortDate
		}
		return a.uuid < b.uuid
	})

	return tasks
}
