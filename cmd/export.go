package cmd

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagExportFormat string
	flagExportType   string
	flagExportFilter string
	flagExportOutput string
)

var exportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export items from Things Cloud to JSON or CSV",
	Long: `Export items from the locally cached Things Cloud state.

Examples:
  dongxi export                          # JSON export of open tasks (default)
  dongxi export --format csv             # CSV export of open tasks
  dongxi export --type projects          # Export only projects
  dongxi export --type areas             # Export only areas
  dongxi export --type tags              # Export only tags
  dongxi export --type checklist         # Export only checklist items
  dongxi export --type all               # Export everything
  dongxi export --filter all             # Include completed/trashed
  dongxi export --filter completed       # Only completed items
  dongxi export --filter trash           # Only trashed items
  dongxi export -o output.json           # Write to file`,
	RunE: runExport,
}

func init() {
	exportCmd.Flags().StringVar(&flagExportFormat, "format", "json", "Output format: json or csv")
	exportCmd.Flags().StringVar(&flagExportType, "type", "tasks", "Item type: tasks, projects, areas, tags, checklist, all")
	exportCmd.Flags().StringVar(&flagExportFilter, "filter", "open", "Filter: open, completed, trash, all")
	exportCmd.Flags().StringVarP(&flagExportOutput, "output", "o", "", "Output file (default: stdout)")
}

// exportScope selects the closed or trashed to-dos and the checklist items that
// the export can include.
func exportScope(exportType, filter string) scope {
	want := scope{partial: true, groups: byParent}
	if exportType == "all" && filter == "all" {
		return scope{}
	}
	for _, kind := range []struct {
		name string
		rows rowFilter
	}{{"tasks", closedTodos}, {"checklist", checklistItems}} {
		if exportType != kind.name && exportType != "all" {
			continue
		}
		switch filter {
		case "open":
			kind.rows = kind.rows.and("trashed = 0 and status = 0")
		case "completed":
			kind.rows = kind.rows.and("trashed = 0 and status = 3")
		case "trash":
			kind.rows = kind.rows.and("trashed = 1")
		}
		want.rows = append(want.rows, kind.rows)
	}
	return want
}

func runExport(cmd *cobra.Command, args []string) error {
	// Validate format.
	format := strings.ToLower(flagExportFormat)
	if format != "json" && format != "csv" {
		return fmt.Errorf("unknown format %q: must be json or csv", flagExportFormat)
	}

	// Validate type.
	exportType := strings.ToLower(flagExportType)
	switch exportType {
	case "tasks", "projects", "areas", "tags", "checklist", "all":
	default:
		return fmt.Errorf("unknown type %q: must be tasks, projects, areas, tags, checklist, or all", flagExportType)
	}

	// Validate filter.
	filter := strings.ToLower(flagExportFilter)
	switch filter {
	case "open", "completed", "trash", "all":
	default:
		return fmt.Errorf("unknown filter %q: must be open, completed, trash, or all", flagExportFilter)
	}

	s, _, _, err := loadScope(exportScope(exportType, filter))
	if err != nil {
		return err
	}

	// Collect matching items.
	var items []replayedItem
	for i := range s.items {
		item := &s.items[i]

		if !matchesExportType(item, exportType) {
			continue
		}

		if !matchesExportFilter(item, filter) {
			continue
		}
		if (filter == "open" || filter == "completed") && item.isTaskEntity() && s.isOrphanedByTrashedParent(item) {
			continue
		}

		items = append(items, *item)
	}

	switch {
	case exportType == "tags":
		items, _ = sortTagHierarchy(items)
	case exportType == "projects" && filter == "open":
		s.sortSidebarList(items)
	case exportType == "areas" && filter == "open":
		sortByIndex(items)
	case filter == "trash":
		sortByNewestField(items, dongxi.FieldModificationDate)
	case filter == "completed":
		sortByNewestField(items, dongxi.FieldStopDate)
	default:
		sort.Slice(items, func(i, j int) bool {
			return items[i].uuid < items[j].uuid
		})
	}

	var outputs []ItemOutput
	for i := range items {
		row := s.itemToOutput(&items[i])
		if row.Type == "project" {
			total, completed := s.projectProgress(row.UUID)
			row.TasksTotal, row.TasksCompleted = &total, &completed
		}
		outputs = append(outputs, row)
	}

	// Determine writer.
	var w io.Writer = os.Stdout
	if flagExportOutput != "" {
		f, err := os.Create(flagExportOutput)
		if err != nil {
			return fmt.Errorf("create output file: %w", err)
		}
		defer f.Close()
		w = f
	}

	if format == "csv" {
		return writeCSV(w, outputs)
	}
	return writeJSON(w, outputs)
}

// matchesExportType returns true if the item matches the requested export type.
func matchesExportType(item *replayedItem, exportType string) bool {
	switch exportType {
	case "tasks":
		return item.isTaskEntity() &&
			toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeTask)
	case "projects":
		return item.isTaskEntity() &&
			toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeProject)
	case "areas":
		return item.entity == string(dongxi.EntityArea)
	case "tags":
		return item.entity == string(dongxi.EntityTag)
	case "checklist":
		return item.entity == string(dongxi.EntityChecklistItem)
	case "all":
		return true
	}
	return false
}

// matchesExportFilter returns true if the item matches the requested filter.
func matchesExportFilter(item *replayedItem, filter string) bool {
	if filter == "all" {
		return true
	}

	// Tags are available as reference records in open and unfiltered exports.
	if item.entity == string(dongxi.EntityTag) {
		return filter == "open"
	}

	trashed := toBool(item.fields[dongxi.FieldTrashed])
	status := toInt(item.fields[dongxi.FieldStatus])

	switch filter {
	case "open":
		return !trashed && status == int(dongxi.TaskStatusOpen)
	case "completed":
		return !trashed && status == int(dongxi.TaskStatusCompleted)
	case "trash":
		return trashed
	}
	return false
}

// writeJSON writes items as a pretty-printed JSON array.
func writeJSON(w io.Writer, items []ItemOutput) error {
	if items == nil {
		items = []ItemOutput{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(items)
}

// writeCSV writes items as CSV with a header row.
func writeCSV(w io.Writer, items []ItemOutput) error {
	header := []string{
		"uuid", "entity", "type", "title", "status", "destination",
		"area", "project", "created", "modified", "scheduled", "deadline",
		"notes", "tags", "evening", "trashed",
		"area_uuid", "project_uuid", "heading_uuid", "heading", "task_uuid", "completed_at", "shortcut", "repeat_rule",
		"closed_at", "cancelled_at", "in_trash", "effectively_trashed",
		"parent_tag_uuid", "parent_tag", "repeat_template_uuid", "repeat_template",
		"tasks_total", "tasks_completed", "reminder_time", "repeat_paused",
	}
	rows := [][]string{header}

	for _, item := range items {
		evening := ""
		if item.Evening != nil {
			if *item.Evening {
				evening = "true"
			} else {
				evening = "false"
			}
		}

		trashed := ""
		if item.Trashed != nil {
			if *item.Trashed {
				trashed = "true"
			} else {
				trashed = "false"
			}
		}
		repeatRule := ""
		if item.RepeatRule != nil {
			encoded, err := json.Marshal(item.RepeatRule)
			if err != nil {
				return err
			}
			repeatRule = string(encoded)
		}
		var inTrash, effectivelyTrashed string
		if item.InTrash != nil {
			inTrash = strconv.FormatBool(*item.InTrash)
		}
		if item.EffectivelyTrashed != nil {
			effectivelyTrashed = strconv.FormatBool(*item.EffectivelyTrashed)
		}

		var tasksTotal, tasksCompleted string
		if item.TasksTotal != nil {
			tasksTotal = strconv.Itoa(*item.TasksTotal)
		}
		if item.TasksCompleted != nil {
			tasksCompleted = strconv.Itoa(*item.TasksCompleted)
		}

		repeatPaused := ""
		if item.RepeatPaused {
			repeatPaused = "true"
		}
		row := []string{
			item.UUID,
			item.Entity,
			item.Type,
			item.Title,
			item.Status,
			item.Destination,
			item.Area,
			item.Project,
			item.Created,
			item.Modified,
			item.Scheduled,
			item.Deadline,
			item.Notes,
			strings.Join(item.Tags, ";"),
			evening,
			trashed,
			item.AreaUUID,
			item.ProjectUUID,
			item.HeadingUUID,
			item.Heading,
			item.TaskUUID,
			item.CompletedAt,
			item.Shortcut,
			repeatRule,
			item.ClosedAt,
			item.CancelledAt,
			inTrash,
			effectivelyTrashed,
			item.ParentTagUUID,
			item.ParentTag,
			item.RepeatTemplateUUID,
			item.RepeatTemplate,
			tasksTotal,
			tasksCompleted,
			item.ReminderTime,
			repeatPaused,
		}
		rows = append(rows, row)
	}
	return csv.NewWriter(w).WriteAll(rows)
}
