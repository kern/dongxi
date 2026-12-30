package cmd

import (
	"fmt"
	"sort"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var flagLogbookLimit int
var flagLogbookGroup string
var flagLogbookAfter string
var flagLogbookBefore string
var flagLogbookProjectTasks bool

type closureCount struct {
	Group     string `json:"group"`
	Completed int    `json:"completed"`
	Cancelled int    `json:"cancelled"`
}

var logbookCmd = &cobra.Command{
	Use:   "logbook",
	Short: "Show completed and cancelled tasks and projects",
	RunE:  runLogbook,
}

func init() {
	logbookCmd.Flags().IntVarP(&flagLogbookLimit, "limit", "n", 20, "Number of rows to show (0 for all); grouping uses all matching to-dos")
	logbookCmd.Flags().StringVar(&flagLogbookGroup, "group-by", "", "Count to-dos by closure year or area: year, area")
	logbookCmd.Flags().StringVar(&flagLogbookAfter, "closed-after", "", "Closed on or after local date, inclusive (YYYY-MM-DD)")
	logbookCmd.Flags().StringVar(&flagLogbookBefore, "closed-before", "", "Closed before local date, exclusive (YYYY-MM-DD)")
	logbookCmd.Flags().BoolVar(&flagLogbookProjectTasks, "include-project-tasks", false, "Include individual to-dos from logged projects")
}

// logbookScope counts to-dos in the index if only totals are shown. Otherwise it
// loads no more to-dos than the logbook can show.
func logbookScope(after, before time.Time) scope {
	if flagLogbookGroup != "" {
		return scope{partial: true, groups: byParentAndDate}
	}
	closed := closedTodos.and("trashed = 0 and status in (2, 3)").and(notOrphaned)
	if !flagLogbookProjectTasks {
		closed = closed.and(notInLoggedProject)
	}
	if !after.IsZero() {
		closed = closed.and("stopped >= ?", after.Unix())
	}
	if !before.IsZero() {
		closed = closed.and("stopped < ?", before.Unix())
	}
	if flagLogbookLimit > 0 {
		closed.where = "uuid in (select uuid from items indexed by items_by_stop where " + closed.where + " order by stopped desc, uuid limit ?)"
		closed.args = append(closed.args, flagLogbookLimit)
	}
	return active(closed)
}

func runLogbook(cmd *cobra.Command, args []string) error {
	if flagLogbookGroup != "" && flagLogbookGroup != "year" && flagLogbookGroup != "area" {
		return fmt.Errorf("invalid --group-by %q: expected year or area", flagLogbookGroup)
	}
	var after, before time.Time
	for _, bound := range []struct {
		name, value string
		date        *time.Time
	}{
		{"closed-after", flagLogbookAfter, &after},
		{"closed-before", flagLogbookBefore, &before},
	} {
		if bound.value == "" {
			continue
		}
		date, err := time.ParseInLocation("2006-01-02", bound.value, time.Local)
		if err != nil {
			return fmt.Errorf("invalid --%s %q: expected YYYY-MM-DD", bound.name, bound.value)
		}
		*bound.date = date
	}

	s, _, _, err := loadScope(logbookScope(after, before))
	if err != nil {
		return err
	}

	type completedTask struct {
		title       string
		uuid        string
		completedAt float64
	}

	var tasks []completedTask
	counts := make(map[string]closureCount)
	s.eachItem(func(item *replayedItem, n int) {
		if !item.isTaskEntity() {
			return
		}
		if toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeHeading) {
			return
		}
		status := dongxi.TaskStatus(toInt(item.fields[dongxi.FieldStatus]))
		if status != dongxi.TaskStatusCompleted && status != dongxi.TaskStatusCancelled {
			return
		}
		if toBool(item.fields[dongxi.FieldTrashed]) || s.isOrphanedByTrashedParent(item) {
			return
		}

		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = untitledItemTitle(*item)
		}
		sp := toFloat(item.fields[dongxi.FieldStopDate])
		date := time.Unix(int64(sp), 0).Local()
		if !after.IsZero() && (sp <= 0 || date.Before(after)) ||
			!before.IsZero() && (sp <= 0 || !date.Before(before)) {
			return
		}
		if flagLogbookGroup != "" {
			if dongxi.TaskType(toInt(item.fields[dongxi.FieldType])) != dongxi.TaskTypeTask {
				return
			}
			group := s.itemAreaID(item)
			label := s.areaTitle(group)
			if flagLogbookGroup == "year" {
				group, label = "", "Unknown"
				if sp > 0 {
					group = date.Format("2006")
					label = group
				}
			} else if label == "" {
				label = "Unassigned"
			}
			count := counts[group]
			count.Group = label
			if status == dongxi.TaskStatusCompleted {
				count.Completed += n
			} else {
				count.Cancelled += n
			}
			counts[group] = count
			return
		}
		if !flagLogbookProjectTasks {
			if project := s.projects[s.parentProjectID(item)]; project != nil &&
				toInt(project.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen) {
				return
			}
		}
		tasks = append(tasks, completedTask{title: title, uuid: item.uuid, completedAt: sp})
	})

	if flagLogbookGroup != "" {
		keys := make([]string, 0, len(counts))
		for key := range counts {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := counts[keys[i]].Group, counts[keys[j]].Group
			if a == b {
				return keys[i] < keys[j]
			}
			if flagLogbookGroup == "year" {
				return a > b
			}
			return a < b
		})
		out := make([]closureCount, 0, len(keys))
		for _, key := range keys {
			out = append(out, counts[key])
		}
		if flagJSON {
			return printJSON(out)
		}
		for _, count := range out {
			fmt.Printf("  %s  %d completed, %d cancelled\n", count.Group, count.Completed, count.Cancelled)
		}
		return nil
	}

	// Sort by completion date, most recent first.
	sort.SliceStable(tasks, func(i, j int) bool {
		a, b := tasks[i], tasks[j]
		if a.completedAt != b.completedAt {
			return a.completedAt > b.completedAt
		}
		return a.uuid < b.uuid
	})

	if flagLogbookLimit > 0 && len(tasks) > flagLogbookLimit {
		tasks = tasks[:flagLogbookLimit]
	}

	if flagJSON {
		out := []ItemOutput{}
		for _, t := range tasks {
			item := s.byUUID[t.uuid]
			if item != nil {
				row := s.itemToOutput(item)
				row.Title = t.title
				out = append(out, row)
			}
		}
		return printJSON(out)
	}

	for _, t := range tasks {
		date := ""
		if t.completedAt > 0 {
			date = time.Unix(int64(t.completedAt), 0).Local().Format("2006-01-02")
		}
		fmt.Printf("  %s  %s  [%s]\n", date, t.title, t.uuid)
	}

	if len(tasks) == 0 {
		fmt.Println("  (no completed tasks)")
	} else {
		fmt.Printf("\n%d task(s)\n", len(tasks))
	}
	return nil
}
