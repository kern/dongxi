package cmd

import (
	"fmt"
	"strings"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagAreasFilter   string
	flagAreasProjects bool
)

var areasCmd = &cobra.Command{
	Use:   "areas",
	Short: "List areas of responsibility",
	Long: `List areas from Things Cloud.

Examples:
  dongxi areas                           # active areas (default)
  dongxi areas -f trash                  # trashed areas
  dongxi areas -f all                    # all areas
  dongxi areas --projects                # show projects under each area`,
	RunE: runAreas,
}

func init() {
	areasCmd.Flags().StringVarP(&flagAreasFilter, "filter", "f", "active", "Filter: active, trash, all")
	areasCmd.Flags().BoolVar(&flagAreasProjects, "projects", false, "Show active sidebar projects under each area")
}

func runAreas(cmd *cobra.Command, args []string) error {
	want := active()
	if flagAreasProjects {
		want.groups = byParent
	}
	s, _, _, err := loadScope(want)
	if err != nil {
		return err
	}

	showActive := false
	showTrashed := false
	switch strings.ToLower(flagAreasFilter) {
	case "active":
		showActive = true
	case "trash":
		showTrashed = true
	case "all":
		showActive = true
		showTrashed = true
	default:
		return fmt.Errorf("unknown filter %q: must be active, trash, or all", flagAreasFilter)
	}

	var filtered []replayedItem
	for _, item := range s.items {
		if item.entity != string(dongxi.EntityArea) {
			continue
		}
		trashed := toBool(item.fields[dongxi.FieldTrashed])
		if showActive && !showTrashed && trashed {
			continue
		}
		if showTrashed && !showActive && !trashed {
			continue
		}
		filtered = append(filtered, item)
	}

	sortByIndex(filtered)

	// Collect open projects per area if --projects is set.
	var areaProjects map[string][]replayedItem
	if flagAreasProjects {
		areaProjects = make(map[string][]replayedItem)
		for _, item := range s.items {
			if !item.isTaskEntity() {
				continue
			}
			if toInt(item.fields[dongxi.FieldType]) != int(dongxi.TaskTypeProject) {
				continue
			}
			if toInt(item.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen) {
				continue
			}
			if toBool(item.fields[dongxi.FieldTrashed]) ||
				dongxi.TaskDestination(toInt(item.fields[dongxi.FieldDestination])) == dongxi.TaskDestinationSomeday {
				continue
			}
			areaID := firstString(item.fields[dongxi.FieldAreaIDs])
			areaProjects[areaID] = append(areaProjects[areaID], item)
		}
		for k := range areaProjects {
			sortByIndex(areaProjects[k])
		}
	}

	if flagJSON {
		out := []ItemOutput{}
		for _, item := range filtered {
			area := s.itemToOutput(&item)
			if flagAreasProjects {
				projects := []ItemOutput{}
				for _, project := range areaProjects[item.uuid] {
					row := s.itemToOutput(&project)
					total, completed := s.projectProgress(project.uuid)
					row.TasksTotal, row.TasksCompleted = &total, &completed
					projects = append(projects, row)
				}
				area.Projects = &projects
			}
			out = append(out, area)
		}
		return printJSON(out)
	}

	for _, item := range filtered {
		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
		}
		fmt.Printf("  %s  [%s]\n", title, item.uuid)
		if flagAreasProjects {
			for _, proj := range areaProjects[item.uuid] {
				pTitle := toStr(proj.fields[dongxi.FieldTitle])
				if pTitle == "" {
					pTitle = "(untitled)"
				}
				total, completed := s.projectProgress(proj.uuid)
				progress := ""
				if total > 0 {
					progress = fmt.Sprintf("  (%d/%d)", completed, total)
				}
				fmt.Printf("    - %s%s\n", pTitle, progress)
			}
		}
	}

	if len(filtered) == 0 {
		fmt.Println("  (no areas)")
	} else {
		fmt.Printf("\n%d area(s)\n", len(filtered))
	}
	return nil
}
