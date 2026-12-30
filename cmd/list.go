package cmd

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagListFilter         string
	flagListProject        string
	flagListArea           string
	flagListTag            string
	flagListLater          bool
	flagListExpandPreviews bool
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List tasks from Things Cloud",
	Long: `List tasks by replaying the Things Cloud history.

Examples:
  dongxi list                          # inbox tasks (default)
  dongxi list -f today                 # today tasks
  dongxi list -f evening               # this evening tasks
  dongxi list -f all                   # all open tasks
  dongxi list -f all --area <uuid>     # all open tasks in an area
  dongxi list -f all --project <uuid>  # all open tasks in a project
  dongxi list -f any-status --project <uuid> # open, completed, and cancelled tasks`,
	RunE: runList,
}

func init() {
	listCmd.Flags().StringVarP(&flagListFilter, "filter", "f", "inbox", "Filter: inbox, today, anytime, evening, someday, repeating, completed, cancelled, trash, all (open), any-status")
	listCmd.Flags().StringVar(&flagListProject, "project", "", "Filter by project UUID or exact title")
	listCmd.Flags().StringVar(&flagListArea, "area", "", "Filter by area UUID or exact title")
	listCmd.Flags().StringVar(&flagListTag, "tag", "", "Filter by tag UUID or exact title, including nested and inherited tags")
	listCmd.Flags().BoolVar(&flagListLater, "show-later", false, "Reveal Upcoming and Someday in the default area view")
	listCmd.Flags().BoolVar(&flagListExpandPreviews, "expand-previews", false, "Show all to-dos in Anytime area and project previews")
	rootCmd.AddCommand(listCmd)
}

func runList(cmd *cobra.Command, args []string) error {
	s, _, _, err := loadScope(listScope())
	if err != nil {
		return err
	}

	// Parse filter.
	var destFilter *int
	statusFilter := dongxi.TaskStatusOpen
	anyStatus := false
	showTrashed := false
	showEvening := false
	showToday := false
	showRepeating := false
	sidebarList := false
	filter := strings.ToLower(flagListFilter)
	defaultFilter := cmd != nil && !cmd.Flags().Changed("filter")
	areaView := defaultFilter && flagListArea != "" && flagListProject == ""
	if flagListLater && !areaView {
		return fmt.Errorf("--show-later requires --area without --project or --filter")
	}
	if defaultFilter && (flagListProject != "" || flagListTag != "" || areaView) {
		filter = "all"
	}
	switch filter {
	case "inbox":
		d := int(dongxi.TaskDestinationInbox)
		destFilter = &d
	case "today":
		d := int(dongxi.TaskDestinationAnytime)
		destFilter = &d
		showToday = true
	case "anytime":
		sidebarList = true
		d := int(dongxi.TaskDestinationAnytime)
		destFilter = &d
	case "evening":
		d := int(dongxi.TaskDestinationAnytime)
		destFilter = &d
		showEvening = true
		showToday = true
	case "someday":
		sidebarList = true
		d := int(dongxi.TaskDestinationSomeday)
		destFilter = &d
	case "repeating":
		showRepeating = true
	case "completed":
		statusFilter = dongxi.TaskStatusCompleted
	case "cancelled":
		statusFilter = dongxi.TaskStatusCancelled
	case "any-status":
		anyStatus = true
	case "trash":
		showTrashed = true
	case "all":
		// no filter
	default:
		return fmt.Errorf("unknown filter %q: must be inbox, today, anytime, evening, someday, repeating, completed, cancelled, trash, all, or any-status", flagListFilter)
	}

	// Resolve optional project/area/tag filters.
	var projectUUID, areaUUID, tagUUID string
	if flagListProject != "" {
		proj, err := s.resolveListFilter(flagListProject, "project")
		if err != nil {
			return fmt.Errorf("resolve project: %w", err)
		}
		projectUUID = proj.uuid
	}
	if flagListArea != "" {
		area, err := s.resolveListFilter(flagListArea, "area")
		if err != nil {
			return fmt.Errorf("resolve area: %w", err)
		}
		areaUUID = area.uuid
	}
	if flagListTag != "" {
		tag, err := s.resolveListFilter(flagListTag, "tag")
		if err != nil {
			return fmt.Errorf("resolve tag: %w", err)
		}
		tagUUID = tag.uuid
	}

	var tagScope map[string]bool
	if tagUUID != "" {
		tagScope = s.tagScope(tagUUID)
	}

	if flagListExpandPreviews && (filter != "anytime" || projectUUID != "") {
		return fmt.Errorf("--expand-previews requires --filter anytime without --project")
	}

	// Filter.
	sidebarList = sidebarList && projectUUID == ""
	anytimePreview := sidebarList && *destFilter == int(dongxi.TaskDestinationAnytime)
	now := nowFunc()
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	var filtered []replayedItem
	for _, t := range s.items {
		if !t.isTaskEntity() {
			continue
		}
		kind := dongxi.TaskType(toInt(t.fields[dongxi.FieldType]))
		if kind != dongxi.TaskTypeTask && !((sidebarList || showTrashed || areaView) && kind == dongxi.TaskTypeProject) {
			continue
		}

		trashed := toBool(t.fields[dongxi.FieldTrashed]) || s.isOrphanedByTrashedParent(&t)
		if showTrashed {
			if !toBool(t.fields[dongxi.FieldTrashed]) {
				continue
			}
		} else {
			if trashed {
				continue
			}
		}

		if !showTrashed && !anyStatus && dongxi.TaskStatus(toInt(t.fields[dongxi.FieldStatus])) != statusFilter {
			continue
		}

		if destFilter != nil && toInt(t.fields[dongxi.FieldDestination]) != *destFilter {
			continue
		}
		if sidebarList && (!anytimePreview && s.parentProjectID(&t) != "" ||
			t.fields[dongxi.FieldRepeatRule] != nil ||
			toFloat(t.fields[dongxi.FieldScheduledDate]) >= float64(tomorrow.Unix())) {
			continue
		}
		if showToday && !isToday(t.fields, now) {
			continue
		}
		if showEvening && toInt(t.fields[dongxi.FieldStartBucket]) != 1 {
			continue
		}
		if showRepeating && t.fields[dongxi.FieldRepeatRule] == nil && s.repeatTemplate(&t) == nil {
			continue
		}
		if areaView && (s.isInProjectInSameArea(&t) || t.fields[dongxi.FieldRepeatRule] != nil) {
			continue
		}
		if areaView && !flagListLater &&
			(toInt(t.fields[dongxi.FieldDestination]) == int(dongxi.TaskDestinationSomeday) ||
				toFloat(t.fields[dongxi.FieldScheduledDate]) >= float64(tomorrow.Unix())) {
			continue
		}
		if projectUUID != "" && s.parentProjectID(&t) != projectUUID {
			continue
		}
		if areaUUID != "" {
			taskArea := firstString(t.fields[dongxi.FieldAreaIDs])
			// Inherit area from parent project if task has none.
			if taskArea == "" {
				if projID := s.parentProjectID(&t); projID != "" {
					if proj, ok := s.projects[projID]; ok {
						taskArea = firstString(proj.fields[dongxi.FieldAreaIDs])
					}
				}
			}
			if taskArea != areaUUID {
				continue
			}
		}
		if tagScope != nil && !s.matchesTagView(&t, tagScope) {
			continue
		}
		filtered = append(filtered, t)
	}

	var repeatDates map[string]scheduledTask
	if showRepeating {
		repeatDates = s.sortRepeating(filtered, now)
	} else if showToday {
		s.sortToday(filtered)
	} else if anytimePreview {
		filtered = s.anytimePreview(filtered, flagListExpandPreviews)
	} else if areaView {
		s.sortSidebarList(filtered)
		sortSomedayLast(filtered)
	} else if sidebarList {
		s.sortSidebarList(filtered)
	} else if showTrashed {
		sortByNewestField(filtered, dongxi.FieldModificationDate)
	} else if statusFilter != dongxi.TaskStatusOpen {
		sortByNewestField(filtered, dongxi.FieldStopDate)
	} else {
		sortByIndex(filtered)
	}

	headingByID := make(map[string]replayedItem)
	projectView := projectUUID != "" && areaUUID == "" && tagUUID == "" && (filter == "all" || filter == "any-status")
	if projectView {
		filtered = projectViewRows(filtered, s.headingsForProject(projectUUID), anyStatus)
	} else if projectUUID != "" && !showTrashed && !showRepeating {
		headings := s.headingsForProject(projectUUID)
		rank := make(map[string]int, len(headings))
		for i, heading := range headings {
			headingByID[heading.uuid] = heading
			rank[heading.uuid] = i + 1
		}
		sort.SliceStable(filtered, func(i, j int) bool {
			a, b := filtered[i], filtered[j]
			openA := dongxi.TaskStatus(toInt(a.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen
			openB := dongxi.TaskStatus(toInt(b.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen
			if openA != openB {
				return openA
			}
			if !openA {
				closedA := toFloat(a.fields[dongxi.FieldStopDate])
				closedB := toFloat(b.fields[dongxi.FieldStopDate])
				if closedA != closedB {
					return closedA > closedB
				}
				return a.uuid < b.uuid
			}
			return rank[firstString(a.fields[dongxi.FieldHeadingIDs])] < rank[firstString(b.fields[dongxi.FieldHeadingIDs])]
		})
	}

	laterAt := len(filtered)
	if flagListLater {
		repeatDates = make(map[string]scheduledTask)
		var later []replayedItem
		for _, date := range s.upcomingTasks(now) {
			item := date.item
			if s.itemAreaID(item) != areaUUID || s.isInProjectInSameArea(item) ||
				(!date.repeating && !date.projected && toFloat(item.fields[dongxi.FieldScheduledDate]) == 0) ||
				(tagScope != nil && !s.matchesTagView(item, tagScope)) {
				continue
			}
			repeatDates[item.uuid] = date
			later = append(later, *item)
		}
		if len(later) > 0 {
			filtered = slices.DeleteFunc(filtered, func(item replayedItem) bool {
				_, found := repeatDates[item.uuid]
				return found
			})
			laterAt = sort.Search(len(filtered), func(i int) bool {
				return toInt(filtered[i].fields[dongxi.FieldDestination]) == int(dongxi.TaskDestinationSomeday)
			})
			filtered = slices.Insert(filtered, laterAt, later...)
		}
	}

	if flagJSON {
		out := []ItemOutput{}
		for _, t := range filtered {
			item := s.itemToOutput(&t)
			if showTrashed && item.Title == "" {
				item.Title = untitledItemTitle(t)
			}
			if date := repeatDates[t.uuid]; date.projected {
				item = projectedUpcomingItem(item, date)
			} else {
				item.WaitingForCompletion = date.repeating
			}
			out = append(out, item)
		}
		return printJSON(out)
	}

	lastHeading := ""
	printedSomeday := false
	taskCount := len(filtered)
	for i, t := range filtered {
		_, later := repeatDates[t.uuid]
		if flagListLater && later && i == laterAt {
			fmt.Println("\n  --- Upcoming ---")
		}
		if areaView && !later && !printedSomeday && dongxi.TaskDestination(toInt(t.fields[dongxi.FieldDestination])) == dongxi.TaskDestinationSomeday {
			if i > 0 {
				fmt.Println()
			}
			fmt.Println("  --- Someday ---")
			printedSomeday = true
		}
		if projectView && toInt(t.fields[dongxi.FieldType]) == int(dongxi.TaskTypeHeading) {
			fmt.Printf("\n  --- %s ---\n", toStr(t.fields[dongxi.FieldTitle]))
			taskCount--
			continue
		}
		hID := firstString(t.fields[dongxi.FieldHeadingIDs])
		if heading, ok := headingByID[hID]; ok && hID != lastHeading && dongxi.TaskStatus(toInt(t.fields[dongxi.FieldStatus])) == dongxi.TaskStatusOpen {
			if i > 0 {
				fmt.Println()
			}
			fmt.Printf("  --- %s ---\n", toStr(heading.fields[dongxi.FieldTitle]))
			lastHeading = hID
		}
		title := toStr(t.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
			if showTrashed {
				title = untitledItemTitle(t)
			}
		}
		if date := repeatDates[t.uuid]; date.repeating {
			title += "  (waiting)"
		} else if date.projected || (flagListLater && date.item != nil) {
			title += "  (" + time.Unix(int64(date.sortDate), 0).UTC().Format("2006-01-02") + ")"
		}
		fmt.Printf("  %s  [%s]\n", title, t.uuid)
	}

	if len(filtered) == 0 {
		if filter == "inbox" {
			fmt.Println("  (the Inbox is empty; use --filter for another list, such as today, anytime, or all)")
		} else {
			fmt.Println("  (no tasks)")
		}
	} else {
		fmt.Printf("\n%d task(s)\n", taskCount)
	}

	return nil
}

func untitledItemTitle(item replayedItem) string {
	if toInt(item.fields[dongxi.FieldType]) == int(dongxi.TaskTypeProject) {
		return "New Project"
	}
	return "New To-Do"
}

// projectViewRows groups open and logged rows under their visible headings.
func projectViewRows(tasks, headings []replayedItem, showLogged bool) []replayedItem {
	var openHeadings, loggedHeadings []replayedItem
	openGroups := make(map[string][]replayedItem)
	loggedGroups := make(map[string][]replayedItem)
	for _, h := range headings {
		if toBool(h.fields[dongxi.FieldTrashed]) {
			continue
		}
		if toInt(h.fields[dongxi.FieldStatus]) == int(dongxi.TaskStatusOpen) {
			openHeadings = append(openHeadings, h)
			openGroups[h.uuid] = nil
		} else if showLogged {
			loggedHeadings = append(loggedHeadings, h)
			loggedGroups[h.uuid] = nil
		}
	}
	sortByIndex(openHeadings)
	sortByNewestField(loggedHeadings, dongxi.FieldStopDate)

	for _, task := range tasks {
		groups := openGroups
		if toInt(task.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen) {
			groups = loggedGroups
		}
		heading := firstString(task.fields[dongxi.FieldHeadingIDs])
		if _, visible := groups[heading]; !visible {
			heading = ""
		}
		groups[heading] = append(groups[heading], task)
	}

	rows := openGroups[""]
	for _, h := range openHeadings {
		rows = append(rows, h)
		rows = append(rows, openGroups[h.uuid]...)
	}
	sortByNewestField(loggedGroups[""], dongxi.FieldStopDate)
	rows = append(rows, loggedGroups[""]...)
	for _, h := range loggedHeadings {
		rows = append(rows, h)
		sortByNewestField(loggedGroups[h.uuid], dongxi.FieldStopDate)
		rows = append(rows, loggedGroups[h.uuid]...)
	}
	return rows
}

// resolveListFilter accepts a UUID, UUID prefix, or unique exact title.
// listScope selects the closed or trashed to-dos that the list can show.
func listScope() scope {
	filter := strings.ToLower(flagListFilter)
	want := active()
	if flagListLater || filter == "repeating" {
		want.groups = byParent // For the dates of repeats.
	}
	rows := closedTodos.and("trashed = 0")
	switch filter {
	case "completed":
		rows = rows.and("status = 3")
	case "cancelled":
		rows = rows.and("status = 2")
	case "any-status":
	case "trash":
		rows = trashedTodos
	default:
		return want
	}
	want.rows = append(want.rows, rows.inParents(flagListProject, flagListArea, flagListTag))
	return want
}

func (s *thingsState) resolveListFilter(value, kind string) (*replayedItem, error) {
	if item, err := s.resolveUUID(value); err == nil && queryMatchesType(*item, kind) {
		return item, nil
	}
	var match *replayedItem
	for _, item := range s.byUUID {
		if !queryMatchesType(*item, kind) || !strings.EqualFold(toStr(item.fields[dongxi.FieldTitle]), value) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("ambiguous %s title %q; use its UUID", kind, value)
		}
		match = item
	}
	if match == nil {
		return nil, fmt.Errorf("no %s found matching %q", kind, value)
	}
	return match, nil
}

func hasString(v any, target string) bool {
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range arr {
		if s, ok := item.(string); ok && s == target {
			return true
		}
	}
	return false
}

type replayedItem struct {
	uuid     string
	entity   string
	fields   map[string]any
	position int // Order of creation in the history.
}

func (item replayedItem) isTaskEntity() bool {
	return item.entity == string(dongxi.EntityTask) || item.entity == string(dongxi.EntityTask7)
}

// replayHistory replays all commits to get the current state of all items.
func replayHistory(commits []map[string]any) []replayedItem {
	replay := newReplayer()
	for _, commit := range commits {
		replay.apply(commit)
	}
	var result []replayedItem
	for _, item := range replay.items {
		if item != nil {
			result = append(result, *item)
		}
	}
	sortByPosition(result)
	return result
}

func sortByPosition(items []replayedItem) {
	slices.SortFunc(items, func(a, b replayedItem) int { return cmp.Compare(a.position, b.position) })
}

// replayer applies commits to items.
type replayer struct {
	items map[string]*replayedItem        // Items seen so far. A deleted item is nil.
	find  func(uuid string) *replayedItem // Returns an item from before the first commit, or nil.
	next  int                             // Position of the next new item.
}

func newReplayer() *replayer {
	return &replayer{
		items: make(map[string]*replayedItem),
		find:  func(string) *replayedItem { return nil },
	}
}

func (r *replayer) item(uuid string) *replayedItem {
	item, seen := r.items[uuid]
	if !seen {
		item = r.find(uuid)
		if item != nil {
			r.items[uuid] = item
		}
	}
	return item
}

func (r *replayer) apply(commit map[string]any) {
	// Sort the IDs so that output order is the same on every run.
	for _, uuid := range slices.Sorted(maps.Keys(commit)) {
		val, ok := commit[uuid].(map[string]any)
		if !ok {
			continue
		}
		p, _ := val[dongxi.CommitKeyPayload].(map[string]any)
		switch dongxi.ItemType(toInt(val[dongxi.CommitKeyType])) {
		case dongxi.ItemTypeCreate:
			entity, _ := val[dongxi.CommitKeyEntity].(string)
			if entity == string(dongxi.EntityTombstone) {
				r.items[toStr(p[dongxi.FieldDeletedID])] = nil
			}
			fields := copyMap(p)
			if note, ok := fields[dongxi.FieldNote]; ok {
				fields[dongxi.FieldNote] = replayNote(nil, note)
			}
			position := r.next
			if existing := r.item(uuid); existing != nil {
				position = existing.position
			} else {
				r.next++
			}
			r.items[uuid] = &replayedItem{uuid: uuid, entity: entity, fields: fields, position: position}
		case dongxi.ItemTypeModify:
			if item := r.item(uuid); item != nil {
				for k, v := range p {
					if k == dongxi.FieldNote {
						v = replayNote(item.fields[k], v)
					}
					item.fields[k] = v
				}
			}
		case dongxi.ItemTypeDelete:
			r.items[uuid] = nil
		}
	}
}

// replayNote resolves Things note changes that carry replacement patches
// instead of a complete note string.
func replayNote(previous, incoming any) any {
	note, _ := incoming.(map[string]any)
	patches, ok := note["ps"].([]any)
	if !ok {
		return incoming
	}
	// Positions and lengths count UTF-8 bytes.
	text := dongxi.NoteText(previous)
	for _, raw := range patches {
		patch, ok := raw.(map[string]any)
		if !ok {
			return previous
		}
		replacement, ok := patch["r"].(string)
		start, length := toInt(patch["p"]), toInt(patch["l"])
		if !ok || start < 0 || start > len(text) || length < 0 || length > len(text)-start {
			return previous
		}
		text = text[:start] + replacement + text[start+length:]
	}
	return dongxi.NewNote(text)
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

func toBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func toStr(v any) string {
	s, _ := v.(string)
	return s
}

// sortByIndex sorts by list index, with UUID as the tie-breaker.
func sortByIndex(items []replayedItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		indexA, indexB := toInt(a.fields[dongxi.FieldIndex]), toInt(b.fields[dongxi.FieldIndex])
		if indexA != indexB {
			return indexA < indexB
		}
		return a.uuid < b.uuid
	})
}

// sortByNewestField orders dated views by timestamp, then UUID for ties.
func sortByNewestField(items []replayedItem, field string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		dateA, dateB := toFloat(a.fields[field]), toFloat(b.fields[field])
		if dateA != dateB {
			return dateA > dateB
		}
		return a.uuid < b.uuid
	})
}

// sortSomedayLast preserves each section’s list order.
func sortSomedayLast(items []replayedItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a := dongxi.TaskDestination(toInt(items[i].fields[dongxi.FieldDestination]))
		b := dongxi.TaskDestination(toInt(items[j].fields[dongxi.FieldDestination]))
		return a != dongxi.TaskDestinationSomeday && b == dongxi.TaskDestinationSomeday
	})
}

// sortToday follows Things' Today layout when grouping is enabled: daytime
// before evening, then unfiled tasks and sidebar sections in their order.
func (s *thingsState) sortToday(items []replayedItem) {
	type position struct {
		bucket, area, project, index, listIndex int
		hasArea, hasProject                     bool
		reference                               float64
	}
	positions := make(map[string]position, len(items))
	for _, item := range items {
		f := item.fields
		p := position{
			bucket:    toInt(f[dongxi.FieldStartBucket]),
			reference: toFloat(f[dongxi.FieldTodayIndexRef]),
			index:     toInt(f[dongxi.FieldTodayIndex]),
			listIndex: toInt(f[dongxi.FieldIndex]),
		}
		if p.reference == 0 {
			p.reference = toFloat(f[dongxi.FieldScheduledDate])
		}
		if p.bucket == 0 {
			if project := s.projects[s.parentProjectID(&item)]; project != nil {
				p.hasProject = true
				p.project = toInt(project.fields[dongxi.FieldIndex])
			}
			if area := s.areas[s.itemAreaID(&item)]; area != nil {
				p.hasArea = true
				p.area = toInt(area.fields[dongxi.FieldIndex])
			}
		}
		positions[item.uuid] = p
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := positions[items[i].uuid], positions[items[j].uuid]
		switch {
		case a.bucket != b.bucket:
			return a.bucket < b.bucket
		case a.hasArea != b.hasArea:
			return !a.hasArea
		case a.area != b.area:
			return a.area < b.area
		case a.hasProject != b.hasProject:
			return !a.hasProject
		case a.project != b.project:
			return a.project < b.project
		case a.reference != b.reference:
			return a.reference > b.reference
		case a.index != b.index:
			return a.index < b.index
		default:
			return a.listIndex < b.listIndex
		}
	})
}

// sortSidebarList groups visible rows by area, with projects before to-dos.
func (s *thingsState) sortSidebarList(items []replayedItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].fields, items[j].fields
		areaA := s.areas[firstString(a[dongxi.FieldAreaIDs])]
		areaB := s.areas[firstString(b[dongxi.FieldAreaIDs])]
		if areaA != areaB {
			if areaA == nil || areaB == nil {
				return areaA == nil
			}
			indexA, indexB := toInt(areaA.fields[dongxi.FieldIndex]), toInt(areaB.fields[dongxi.FieldIndex])
			if indexA != indexB {
				return indexA < indexB
			}
			return areaA.uuid < areaB.uuid
		}
		kindA, kindB := toInt(a[dongxi.FieldType]), toInt(b[dongxi.FieldType])
		if kindA != kindB {
			return kindA == int(dongxi.TaskTypeProject)
		}
		indexA, indexB := toInt(a[dongxi.FieldIndex]), toInt(b[dongxi.FieldIndex])
		if indexA != indexB {
			return indexA < indexB
		}
		return items[i].uuid < items[j].uuid
	})
}
