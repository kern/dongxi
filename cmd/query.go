package cmd

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagQueryField           string
	flagQueryType            string
	flagQueryStatus          string
	flagQueryDestination     string
	flagQueryArea            string
	flagQueryProject         string
	flagQueryTag             string
	flagQueryScheduledBefore string
	flagQueryScheduledAfter  string
	flagQueryDeadlineBefore  string
	flagQueryDeadlineAfter   string
	flagQueryCreatedBefore   string
	flagQueryCreatedAfter    string
	flagQueryEvening         bool
	flagQueryHasNotes        bool
	flagQueryHasChecklist    bool
	flagQueryHasTags         bool
	flagQueryHasDeadline     bool
	flagQueryRepeating       bool
	flagQueryNoArea          bool
	flagQueryNoProject       bool
	flagQueryNoTags          bool
	flagQueryClosedBefore    string
	flagQueryClosedAfter     string
	flagQueryOverdue         bool
	flagQueryDueSoon         bool
	flagQueryDeadlineView    bool
	flagQueryCount           bool
	flagQueryIncludeTrashed  bool
)

var queryCmd = &cobra.Command{
	Use:   "query [pattern]",
	Short: "Query items with regexp matching and powerful filters",
	Long: `Query items from the local cache using regexp patterns and filters.

Examples:
  dongxi query "buy.*milk"                    # Regexp search across title+notes
  dongxi query --field title "^Weekly"        # Search specific field
  dongxi query --field notes "important"      # Search notes only
  dongxi query --type task --status open      # Filter by type and status
  dongxi query --type project --area <uuid>   # Filter by type and area
  dongxi query --destination today            # Filter by destination
  dongxi query --tag <uuid>                   # Filter by tag
  dongxi query --scheduled-before 2025-04-01  # Date range filters
  dongxi query --evening                      # Only evening tasks
  dongxi query --has-notes                    # Only items with notes
  dongxi query --count                        # Just print count`,
	Args: cobra.MaximumNArgs(1),
	RunE: runQuery,
}

func init() {
	queryCmd.Flags().StringVar(&flagQueryField, "field", "all", "Field to search: title, notes, all")
	queryCmd.Flags().StringVar(&flagQueryType, "type", "all", "Item type: task, project, heading, area, tag, checklist, all")
	queryCmd.Flags().StringVar(&flagQueryStatus, "status", "open", "Status filter: open, completed, cancelled, any")
	queryCmd.Flags().StringVar(&flagQueryDestination, "destination", "any", "Destination: inbox, today, evening, someday, any")
	queryCmd.Flags().StringVar(&flagQueryArea, "area", "", "Filter by area UUID or exact title")
	queryCmd.Flags().StringVar(&flagQueryProject, "project", "", "Filter by project UUID or exact title")
	queryCmd.Flags().StringVar(&flagQueryTag, "tag", "", "Filter by tag UUID or exact title, including nested and inherited tags")
	queryCmd.Flags().StringVar(&flagQueryScheduledBefore, "scheduled-before", "", "Scheduled before date, exclusive (YYYY-MM-DD)")
	queryCmd.Flags().StringVar(&flagQueryScheduledAfter, "scheduled-after", "", "Scheduled on or after date, inclusive (YYYY-MM-DD)")
	queryCmd.Flags().StringVar(&flagQueryDeadlineBefore, "deadline-before", "", "Deadline before date, exclusive (YYYY-MM-DD)")
	queryCmd.Flags().StringVar(&flagQueryDeadlineAfter, "deadline-after", "", "Deadline on or after date, inclusive (YYYY-MM-DD)")
	queryCmd.Flags().StringVar(&flagQueryCreatedBefore, "created-before", "", "Created before date, exclusive (YYYY-MM-DD)")
	queryCmd.Flags().StringVar(&flagQueryCreatedAfter, "created-after", "", "Created on or after date, inclusive (YYYY-MM-DD)")
	queryCmd.Flags().BoolVar(&flagQueryEvening, "evening", false, "Only evening tasks")
	queryCmd.Flags().BoolVar(&flagQueryHasNotes, "has-notes", false, "Only items with notes")
	queryCmd.Flags().BoolVar(&flagQueryHasChecklist, "has-checklist", false, "Only items with checklist items")
	queryCmd.Flags().BoolVar(&flagQueryHasTags, "has-tags", false, "Only items with tags")
	queryCmd.Flags().BoolVar(&flagQueryHasDeadline, "has-deadline", false, "Only items with a deadline")
	queryCmd.Flags().BoolVar(&flagQueryRepeating, "repeating", false, "Only open, untrashed repeating to-do templates")
	queryCmd.Flags().BoolVar(&flagQueryNoArea, "no-area", false, "Only to-dos without a direct or project-inherited area")
	queryCmd.Flags().BoolVar(&flagQueryNoProject, "no-project", false, "Only to-dos without a project")
	queryCmd.Flags().BoolVar(&flagQueryNoTags, "no-tags", false, "Only to-dos without directly assigned tags")
	queryCmd.Flags().StringVar(&flagQueryClosedBefore, "closed-before", "", "Closed before local date, exclusive (YYYY-MM-DD)")
	queryCmd.Flags().StringVar(&flagQueryClosedAfter, "closed-after", "", "Closed on or after local date, inclusive (YYYY-MM-DD)")
	queryCmd.Flags().BoolVar(&flagQueryOverdue, "overdue", false, "Only open to-dos with a deadline before today")
	queryCmd.Flags().BoolVar(&flagQueryDueSoon, "due-soon", false, "Open to-dos due today or in the next seven days, including projected repeats")
	queryCmd.Flags().BoolVar(&flagQueryDeadlineView, "deadline-view", false, "Open to-dos with deadlines, including projected repeats")
	queryCmd.Flags().BoolVar(&flagQueryCount, "count", false, "Just print the count")
	queryCmd.Flags().BoolVar(&flagQueryIncludeTrashed, "include-trashed", false, "Include trashed items")
}

func runQuery(cmd *cobra.Command, args []string) error {
	for _, option := range []struct {
		name, value string
		allowed     []string
	}{
		{"field", flagQueryField, []string{"title", "notes", "all"}},
		{"type", flagQueryType, []string{"task", "project", "heading", "area", "tag", "checklist", "all"}},
		{"status", flagQueryStatus, []string{"open", "completed", "cancelled", "any"}},
		{"destination", flagQueryDestination, []string{"inbox", "today", "evening", "someday", "any"}},
	} {
		valid := false
		for _, allowed := range option.allowed {
			if option.value == allowed {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("invalid --%s %q: expected one of %s", option.name, option.value, strings.Join(option.allowed, ", "))
		}
	}

	// Compile regexp if provided.
	var re *regexp.Regexp
	if len(args) > 0 {
		var err error
		re, err = regexp.Compile(args[0])
		if err != nil {
			return fmt.Errorf("invalid regexp %q: %w", args[0], err)
		}
	}

	now := nowFunc()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dateFilters := []dateFilter{
		{dongxi.FieldScheduledDate, "scheduled", flagQueryScheduledBefore, flagQueryScheduledAfter, time.UTC, nil, nil},
		{dongxi.FieldDeadline, "deadline", flagQueryDeadlineBefore, flagQueryDeadlineAfter, time.UTC, nil, nil},
		{dongxi.FieldCreationDate, "created", flagQueryCreatedBefore, flagQueryCreatedAfter, time.UTC, nil, nil},
		{dongxi.FieldStopDate, "closed", flagQueryClosedBefore, flagQueryClosedAfter, now.Location(), nil, nil},
	}
	for i := range dateFilters {
		filter := &dateFilters[i]
		for _, bound := range []struct {
			suffix, value string
			result        **float64
		}{
			{"before", filter.before, &filter.upper},
			{"after", filter.after, &filter.lower},
		} {
			if bound.value == "" {
				continue
			}
			date, err := time.ParseInLocation("2006-01-02", bound.value, filter.location)
			if err != nil {
				return fmt.Errorf("invalid date for --%s-%s: %q (expected YYYY-MM-DD)", filter.name, bound.suffix, bound.value)
			}
			unix := float64(date.Unix())
			*bound.result = &unix
		}
	}

	s, _, _, err := loadScope(queryScope(args, dateFilters))
	if err != nil {
		return err
	}

	var projectID, areaID, tagID string
	for _, filter := range []struct {
		value, kind string
		id          *string
	}{
		{flagQueryProject, "project", &projectID},
		{flagQueryArea, "area", &areaID},
		{flagQueryTag, "tag", &tagID},
	} {
		if filter.value == "" {
			continue
		}
		item, err := s.resolveListFilter(filter.value, filter.kind)
		if err != nil {
			return err
		}
		*filter.id = item.uuid
	}
	if flagQueryType == "tag" && (projectID != "" || areaID != "" || flagQueryStatus == "completed" || flagQueryStatus == "cancelled") {
		return fmt.Errorf("tags do not support project, area, completed, or cancelled filters")
	}

	var tagScope map[string]bool
	if tagID != "" {
		tagScope = s.tagScope(tagID)
	}

	deadlineView := flagQueryDeadlineView || flagQueryDueSoon || flagQueryOverdue
	projected := make(map[string]scheduledTask)
	if flagQueryDeadlineView || flagQueryDueSoon {
		for _, occurrence := range s.upcomingTasks(now) {
			if occurrence.projected && occurrence.deadline > 0 {
				projected[occurrence.uuid] = occurrence
			}
		}
	}

	var filtered []replayedItem
items:
	for _, item := range s.items {
		if occurrence, ok := projected[item.uuid]; ok {
			item.fields = copyMap(item.fields)
			item.fields[dongxi.FieldScheduledDate] = occurrence.sortDate
			item.fields[dongxi.FieldDeadline] = occurrence.deadline
		}
		// Type filter.
		if !queryMatchesType(item, flagQueryType) {
			continue
		}

		// Trashed filter.
		trashed := toBool(item.fields[dongxi.FieldTrashed])
		if item.isTaskEntity() {
			trashed = trashed || s.isOrphanedByTrashedParent(&item)
		}
		if trashed && !flagQueryIncludeTrashed {
			continue
		}

		// Status filter (applies to tasks and checklist items).
		if flagQueryStatus != "any" && (item.isTaskEntity() || item.entity == string(dongxi.EntityChecklistItem)) {
			status := toInt(item.fields[dongxi.FieldStatus])
			switch flagQueryStatus {
			case "open":
				if status != int(dongxi.TaskStatusOpen) {
					continue
				}
			case "completed":
				if status != int(dongxi.TaskStatusCompleted) {
					continue
				}
			case "cancelled":
				if status != int(dongxi.TaskStatusCancelled) {
					continue
				}
			}
		}

		// Destination filter (tasks/projects only).
		if flagQueryDestination != "any" && item.isTaskEntity() {
			dest := toInt(item.fields[dongxi.FieldDestination])
			switch flagQueryDestination {
			case "inbox":
				if dest != int(dongxi.TaskDestinationInbox) {
					continue
				}
			case "today":
				if dest != int(dongxi.TaskDestinationAnytime) || !isToday(item.fields, nowFunc()) {
					continue
				}
			case "evening":
				if dest != int(dongxi.TaskDestinationAnytime) || toInt(item.fields[dongxi.FieldStartBucket]) != 1 || !isToday(item.fields, nowFunc()) {
					continue
				}
			case "someday":
				if dest != int(dongxi.TaskDestinationSomeday) {
					continue
				}
			}
		}

		// Checklist rows inherit project and area membership from their task.
		if areaID != "" || projectID != "" {
			owner := &item
			if item.entity == string(dongxi.EntityChecklistItem) {
				owner = s.byUUID[firstString(item.fields[dongxi.FieldTaskIDs])]
			}
			if owner == nil || !owner.isTaskEntity() {
				continue
			}
			parentProject := s.parentProjectID(owner)
			if projectID != "" && parentProject != projectID {
				continue
			}
			if areaID != "" {
				if s.itemAreaID(owner) != areaID {
					continue
				}
			}
		}

		// Tag filter.
		if tagScope != nil {
			if !s.matchesTagView(&item, tagScope) {
				continue
			}
		}

		for _, filter := range dateFilters {
			if filter.lower == nil && filter.upper == nil {
				continue
			}
			value := toFloat(item.fields[filter.field])
			if filter.field == dongxi.FieldDeadline {
				value = taskDeadline(item.fields)
			}
			if value <= 0 || filter.lower != nil && value < *filter.lower || filter.upper != nil && value >= *filter.upper {
				continue items
			}
		}

		todo := item.isTaskEntity() && dongxi.TaskType(toInt(item.fields[dongxi.FieldType])) == dongxi.TaskTypeTask
		open := dongxi.TaskStatus(toInt(item.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen
		if flagQueryRepeating {
			rule, _ := item.fields[dongxi.FieldRepeatRule].(map[string]any)
			if !todo || !open || trashed || len(rule) == 0 || toBool(item.fields[dongxi.FieldRepeatPaused]) {
				continue
			}
		}
		if flagQueryNoArea && (!todo || s.itemAreaID(&item) != "") ||
			flagQueryNoProject && (!todo || s.parentProjectID(&item) != "") ||
			flagQueryNoTags && (!todo || len(toStringSlice(item.fields[dongxi.FieldTagIDs])) != 0) {
			continue
		}
		deadline := taskDeadline(item.fields)
		if deadlineView && (!todo || !open || trashed || deadline <= 0) ||
			flagQueryOverdue && deadline >= float64(today.Unix()) ||
			flagQueryDueSoon && (deadline < float64(today.Unix()) || deadline >= float64(today.AddDate(0, 0, 8).Unix())) {
			continue
		}

		// Evening filter.
		if flagQueryEvening {
			if toInt(item.fields[dongxi.FieldStartBucket]) != 1 {
				continue
			}
		}

		// Presence filters.
		if flagQueryHasNotes {
			if dongxi.NoteText(item.fields[dongxi.FieldNote]) == "" {
				continue
			}
		}
		if flagQueryHasChecklist {
			if !queryItemHasChecklist(s, item.uuid) {
				continue
			}
		}
		if flagQueryHasTags {
			tags := toStringSlice(item.fields[dongxi.FieldTagIDs])
			if len(tags) == 0 {
				continue
			}
		}
		if flagQueryHasDeadline {
			if taskDeadline(item.fields) <= 0 {
				continue
			}
		}

		// Regexp filter.
		if re != nil {
			title := toStr(item.fields[dongxi.FieldTitle])
			notes := dongxi.NoteText(item.fields[dongxi.FieldNote])
			matched := false
			switch flagQueryField {
			case "title":
				matched = re.MatchString(title)
			case "notes":
				matched = re.MatchString(notes)
			default: // "all"
				matched = re.MatchString(title) || re.MatchString(notes)
			}
			if !matched {
				continue
			}
		}

		filtered = append(filtered, item)
	}

	// Count mode.
	if flagQueryCount {
		fmt.Println(len(filtered))
		return nil
	}

	if deadlineView {
		sort.SliceStable(filtered, func(i, j int) bool {
			a, b := filtered[i], filtered[j]
			deadlineA, deadlineB := taskDeadline(a.fields), taskDeadline(b.fields)
			if deadlineA != deadlineB {
				return deadlineA < deadlineB
			}
			return a.uuid < b.uuid
		})
	} else if flagQueryDestination == "today" || flagQueryDestination == "evening" {
		s.sortToday(filtered)
	} else if tagScope != nil && flagQueryStatus == "open" {
		sortByIndex(filtered)
	}

	// JSON output.
	if flagJSON {
		out := []ItemOutput{}
		for _, item := range filtered {
			row := s.itemToOutput(&item)
			if _, ok := projected[item.uuid]; ok {
				row.Projected = true
				row.Destination = "upcoming"
			}
			out = append(out, row)
		}
		return printJSON(out)
	}

	// Human output.
	for _, item := range filtered {
		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
		}
		typePrefix := ""
		switch {
		case item.entity == string(dongxi.EntityChecklistItem):
			typePrefix = "(checklist) "
		case item.entity == string(dongxi.EntityArea):
			typePrefix = "(area) "
		case item.entity == string(dongxi.EntityTag):
			typePrefix = "(tag) "
		case item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeProject):
			typePrefix = "(project) "
		case item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeHeading):
			typePrefix = "(heading) "
		}
		if deadlineView {
			date := time.Unix(int64(taskDeadline(item.fields)), 0).UTC().Format("2006-01-02")
			fmt.Printf("  %s  %s  [%s]\n", date, title, item.uuid)
		} else {
			fmt.Printf("  %s%s  [%s]\n", typePrefix, title, item.uuid)
		}
	}

	if len(filtered) == 0 {
		fmt.Println("  (no results)")
	} else {
		fmt.Printf("\n%d result(s)\n", len(filtered))
	}
	return nil
}

// queryMatchesType checks if an item matches the --type filter.
func queryMatchesType(item replayedItem, typeFilter string) bool {
	switch typeFilter {
	case "all":
		return true
	case "task":
		return item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeTask)
	case "project":
		return item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeProject)
	case "heading":
		return item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeHeading)
	case "area":
		return item.entity == string(dongxi.EntityArea)
	case "tag":
		return item.entity == string(dongxi.EntityTag)
	case "checklist":
		return item.entity == string(dongxi.EntityChecklistItem)
	}
	return false
}

// queryItemHasChecklist checks if a task has any checklist items.
func queryItemHasChecklist(s *thingsState, taskUUID string) bool {
	if s.hasChecklist == nil {
		s.hasChecklist = make(map[string]bool)
		for i := range s.items {
			if s.items[i].entity == string(dongxi.EntityChecklistItem) {
				s.hasChecklist[firstString(s.items[i].fields[dongxi.FieldTaskIDs])] = true
			}
		}
	}
	return s.hasChecklist[taskUUID]
}

// dateFilter limits a date field. The lower bound is inclusive.
type dateFilter struct {
	field, name, before, after string
	location                   *time.Location
	lower, upper               *float64
}

// queryScope selects the closed or trashed to-dos and the checklist items that
// the query can match.
func queryScope(args []string, dates []dateFilter) scope {
	want := active()
	want.checklists = flagQueryHasChecklist
	if flagQueryDeadlineView || flagQueryDueSoon {
		want.groups = byParent // For the dates of repeats.
	}
	todos := flagQueryType == "all" || flagQueryType == "task"
	// A checklist item has no checklist of its own.
	checklists := (flagQueryType == "all" || flagQueryType == "checklist") && !flagQueryHasChecklist
	narrow := func(rows rowFilter) rowFilter {
		if !flagQueryIncludeTrashed {
			rows = rows.and("trashed = 0")
		}
		switch flagQueryStatus {
		case "open":
			rows = rows.and("status = 0")
		case "completed":
			rows = rows.and("status = 3")
		case "cancelled":
			rows = rows.and("status = 2")
		}
		if flagQueryOverdue || flagQueryDueSoon || flagQueryDeadlineView || flagQueryRepeating {
			rows = rows.and("status = 0") // These only apply to open to-dos.
		}
		for _, date := range dates {
			value := "fields ->> '$." + date.field + "'"
			if date.field == dongxi.FieldStopDate {
				value = "stopped" // This one has an index.
			}
			if date.lower != nil {
				rows = rows.and(value+" >= ?", *date.lower)
			}
			if date.upper != nil {
				rows = rows.and(value+" < ?", *date.upper)
			}
		}
		if flagQueryHasNotes {
			rows = rows.and("uuid in (select uuid from texts where notes <> '')")
		}
		if flagQueryEvening {
			rows = rows.and("fields ->> ? = 1", "$."+dongxi.FieldStartBucket)
		}
		if len(args) > 0 {
			switch flagQueryField {
			case "title":
				rows = rows.and("uuid in (select uuid from texts where title regexp ?)", args[0])
			case "notes":
				rows = rows.and("uuid in (select uuid from texts where notes regexp ?)", args[0])
			default:
				rows = rows.and("uuid in (select uuid from texts where title regexp ? or notes regexp ?)", args[0], args[0])
			}
		}
		return rows
	}
	if todos && (flagQueryStatus != "open" || flagQueryIncludeTrashed) {
		rows := narrow(closedTodos)
		if flagQueryHasChecklist {
			rows = rows.and(checklistOwner.where)
		}
		if flagQueryHasTags {
			rows = rows.and(taggedTodos.where)
		}
		switch flagQueryDestination {
		case "inbox":
			rows = rows.and("coalesce(fields ->> ?, 0) = 0", "$."+dongxi.FieldDestination)
		case "today", "evening":
			rows = rows.and("fields ->> ? = 1", "$."+dongxi.FieldDestination)
		case "someday":
			rows = rows.and("fields ->> ? = 2", "$."+dongxi.FieldDestination)
		}
		want.rows = append(want.rows, rows.inParents(flagQueryProject, flagQueryArea, flagQueryTag))
	}
	if checklists {
		want.rows = append(want.rows, narrow(checklistItems))
		if flagQueryProject != "" || flagQueryArea != "" {
			// A checklist item takes these from its to-do.
			want.rows = append(want.rows, checklistOwner)
		}
	}
	return want
}
