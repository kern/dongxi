package cmd

import (
	"fmt"
	"strings"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagProjectsFilter string
	flagProjectsArea   string
)

var projectsCmd = &cobra.Command{
	Use:   "projects",
	Short: "List projects",
	Long: `List projects from Things Cloud.

Examples:
  dongxi projects                        # active projects (default)
  dongxi projects -f all                 # all non-trashed projects
  dongxi projects -f open                # active and Someday projects
  dongxi projects -f logged              # completed and cancelled projects
  dongxi projects -f completed           # completed projects
  dongxi projects -f trash               # trashed projects
  dongxi projects --area <uuid>          # projects in an area`,
	RunE: runProjects,
}

func init() {
	projectsCmd.Flags().StringVarP(&flagProjectsFilter, "filter", "f", "active", "Filter: active, open, someday, logged, completed, cancelled, trash, all (non-trashed)")
	projectsCmd.Flags().StringVar(&flagProjectsArea, "area", "", "Filter by area UUID or exact title")
}

func runProjects(cmd *cobra.Command, args []string) error {
	s, _, _, err := loadScope(scope{kinds: []itemKind{kindActive}, progress: true})
	if err != nil {
		return err
	}

	filter := strings.ToLower(flagProjectsFilter)
	if cmd != nil && flagProjectsArea != "" && !cmd.Flags().Changed("filter") {
		filter = "open"
	}
	switch filter {
	case "active", "open", "someday", "logged", "completed", "cancelled", "trash", "all":
	default:
		return fmt.Errorf("unknown filter %q: must be active, open, someday, logged, completed, cancelled, trash, or all", flagProjectsFilter)
	}

	var areaUUID string
	if flagProjectsArea != "" {
		area, err := s.resolveListFilter(flagProjectsArea, "area")
		if err != nil {
			return fmt.Errorf("resolve area: %w", err)
		}
		areaUUID = area.uuid
	}

	var filtered []replayedItem
	for _, item := range s.items {
		if !item.isTaskEntity() {
			continue
		}
		if toInt(item.fields[dongxi.FieldType]) != int(dongxi.TaskTypeProject) {
			continue
		}

		if toBool(item.fields[dongxi.FieldTrashed]) != (filter == "trash") {
			continue
		}
		status := dongxi.TaskStatus(toInt(item.fields[dongxi.FieldStatus]))
		someday := dongxi.TaskDestination(toInt(item.fields[dongxi.FieldDestination])) == dongxi.TaskDestinationSomeday
		switch filter {
		case "active":
			if status != dongxi.TaskStatusOpen || someday {
				continue
			}
		case "open":
			if status != dongxi.TaskStatusOpen {
				continue
			}
		case "someday":
			if status != dongxi.TaskStatusOpen || !someday {
				continue
			}
		case "logged":
			if status != dongxi.TaskStatusCompleted && status != dongxi.TaskStatusCancelled {
				continue
			}
		case "completed":
			if status != dongxi.TaskStatusCompleted {
				continue
			}
		case "cancelled":
			if status != dongxi.TaskStatusCancelled {
				continue
			}
		}

		if areaUUID != "" {
			if firstString(item.fields[dongxi.FieldAreaIDs]) != areaUUID {
				continue
			}
		}

		filtered = append(filtered, item)
	}

	switch filter {
	case "trash":
		sortByNewestField(filtered, dongxi.FieldModificationDate)
	case "logged", "completed", "cancelled":
		sortByNewestField(filtered, dongxi.FieldStopDate)
	default:
		s.sortSidebarList(filtered)
		if areaUUID != "" {
			sortSomedayLast(filtered)
		}
	}

	if flagJSON {
		out := []ItemOutput{}
		for _, item := range filtered {
			row := s.itemToOutput(&item)
			total, completed := s.projectProgress(item.uuid)
			row.TasksTotal, row.TasksCompleted = &total, &completed
			out = append(out, row)
		}
		return printJSON(out)
	}

	for _, item := range filtered {
		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
		}
		area := ""
		if areaUUID := firstString(item.fields[dongxi.FieldAreaIDs]); areaUUID != "" {
			if a := s.areaTitle(areaUUID); a != "" {
				area = fmt.Sprintf("  [%s]", a)
			}
		}
		progress := ""
		total, completed := s.projectProgress(item.uuid)
		if total > 0 {
			progress = fmt.Sprintf("  (%d/%d)", completed, total)
		}
		fmt.Printf("  %s%s%s\n", title, progress, area)
	}

	if len(filtered) == 0 {
		fmt.Println("  (no projects)")
	} else {
		fmt.Printf("\n%d project(s)\n", len(filtered))
	}
	return nil
}
