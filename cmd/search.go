package cmd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var flagSearchAll bool

var searchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Find items by title, or search notes and checklists with --all",
	Args:  cobra.MinimumNArgs(1),
	RunE:  runSearch,
}

func init() {
	searchCmd.Flags().BoolVar(&flagSearchAll, "all", false, "Also search notes, checklists, completed, cancelled, and trashed items")
}

func runSearch(cmd *cobra.Command, args []string) error {
	want := active()
	if flagSearchAll {
		want = active(containing(strings.Join(args, " ")))
	}
	s, _, _, err := loadScope(want)
	if err != nil {
		return err
	}

	query := strings.ToLower(strings.Join(args, " "))

	var filtered []replayedItem
	seen := make(map[string]bool)
	checklistMatches := make(map[string][]replayedItem)
	for _, item := range s.items {
		checklist := item.entity == string(dongxi.EntityChecklistItem)
		namedList := item.entity == string(dongxi.EntityArea) || item.entity == string(dongxi.EntityTag)
		if !item.isTaskEntity() && !namedList && !(flagSearchAll && checklist) {
			continue
		}

		if !flagSearchAll {
			if toInt(item.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen) {
				continue
			}
			if toBool(item.fields[dongxi.FieldTrashed]) {
				continue
			}
			// Also hide items whose parent project is trashed.
			if item.isTaskEntity() && s.isOrphanedByTrashedParent(&item) {
				continue
			}
		}

		title := toStr(item.fields[dongxi.FieldTitle])
		note := ""
		if flagSearchAll {
			note = dongxi.NoteText(item.fields[dongxi.FieldNote])
		}

		if !strings.Contains(strings.ToLower(title), query) &&
			!strings.Contains(strings.ToLower(note), query) {
			continue
		}

		if checklist {
			parent := s.byUUID[firstString(item.fields[dongxi.FieldTaskIDs])]
			if parent == nil || !parent.isTaskEntity() {
				continue
			}
			checklistMatches[parent.uuid] = append(checklistMatches[parent.uuid], item)
			item = *parent
		}
		if !seen[item.uuid] {
			seen[item.uuid] = true
			filtered = append(filtered, item)
		}
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		openA := dongxi.TaskStatus(toInt(a.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen
		openB := dongxi.TaskStatus(toInt(b.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen
		if openA != openB {
			return openA
		}
		field := dongxi.FieldStopDate
		if openA {
			titleA, titleB := strings.ToLower(toStr(a.fields[dongxi.FieldTitle])), strings.ToLower(toStr(b.fields[dongxi.FieldTitle]))
			for _, match := range []func(string, string) bool{strings.EqualFold, strings.HasPrefix, strings.Contains} {
				if match(titleA, query) != match(titleB, query) {
					return match(titleA, query)
				}
			}
			field = dongxi.FieldModificationDate
		}
		dateA, dateB := toFloat(a.fields[field]), toFloat(b.fields[field])
		if dateA != dateB {
			return dateA > dateB
		}
		return a.uuid < b.uuid
	})

	if flagJSON {
		out := []ItemOutput{}
		for _, item := range filtered {
			row := s.itemToOutput(&item)
			matches := checklistMatches[item.uuid]
			sortByIndex(matches)
			for _, match := range matches {
				row.Checklist = append(row.Checklist, s.itemToOutput(&match))
			}
			out = append(out, row)
		}
		return printJSON(out)
	}

	for _, item := range filtered {
		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
		}
		status := ""
		if flagSearchAll {
			switch toInt(item.fields[dongxi.FieldStatus]) {
			case int(dongxi.TaskStatusCompleted):
				status = " [completed]"
			case int(dongxi.TaskStatusCancelled):
				status = " [cancelled]"
			}
			if toBool(item.fields[dongxi.FieldTrashed]) {
				status = " [trashed]"
			}
		}
		typePrefix := ""
		switch {
		case item.entity == string(dongxi.EntityArea):
			typePrefix = "(area) "
		case item.entity == string(dongxi.EntityTag):
			typePrefix = "(tag) "
		case toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeProject):
			typePrefix = "(project) "
		}
		fmt.Printf("  %s%s%s  [%s]\n", typePrefix, title, status, item.uuid)
		matches := checklistMatches[item.uuid]
		sortByIndex(matches)
		for _, match := range matches {
			fmt.Printf("    (checklist) %s\n", toStr(match.fields[dongxi.FieldTitle]))
		}
	}

	if len(filtered) == 0 {
		fmt.Println("  (no results)")
	} else {
		fmt.Printf("\n%d result(s)\n", len(filtered))
	}
	return nil
}
