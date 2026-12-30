package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var flagTagsItems bool

type tagUsage struct {
	Open      int `json:"open"`
	Completed int `json:"completed"`
	Cancelled int `json:"cancelled"`
	Trashed   int `json:"trashed"`
}

type tagListItem struct {
	ItemOutput
	TaskCount int           `json:"task_count"`
	Counts    tagUsage      `json:"counts"`
	Items     *[]ItemOutput `json:"items,omitempty"`
}

func init() {
	tagsCmd.Flags().BoolVar(&flagTagsItems, "items", false, "Include to-dos directly assigned to each tag, including logged and trashed to-dos")
}

var tagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "List tags and count directly tagged to-dos by status",
	Long:  "Count directly tagged to-dos by status. Task count is the open, untrashed count. Trashed includes to-dos hidden by a trashed parent. Inherited tags are excluded.",
	RunE:  runTags,
}

var tagCmd = &cobra.Command{
	Use:   "tag <task-uuid> <tag-uuid>",
	Short: "Add a tag to a task",
	Args:  cobra.ExactArgs(2),
	RunE:  runTag,
}

var untagCmd = &cobra.Command{
	Use:   "untag <task-uuid> <tag-uuid>",
	Short: "Remove a tag from a task",
	Args:  cobra.ExactArgs(2),
	RunE:  runUntag,
}

func runTags(cmd *cobra.Command, args []string) error {
	s, _, _, err := loadScope(active(taggedTodos))
	if err != nil {
		return err
	}

	var filtered []replayedItem
	for _, item := range s.items {
		if item.entity != string(dongxi.EntityTag) {
			continue
		}
		filtered = append(filtered, item)
	}

	filtered, depth := sortTagHierarchy(filtered)

	counts := make(map[string]tagUsage)
	tagItems := make(map[string][]ItemOutput)
	for i := range s.items {
		item := &s.items[i]
		if !item.isTaskEntity() || dongxi.TaskType(toInt(item.fields[dongxi.FieldType])) != dongxi.TaskTypeTask {
			continue
		}
		tags := toStringSlice(item.fields[dongxi.FieldTagIDs])
		if len(tags) == 0 {
			continue
		}
		trashed := toBool(item.fields[dongxi.FieldTrashed]) || s.isOrphanedByTrashedParent(item)
		status := dongxi.TaskStatus(toInt(item.fields[dongxi.FieldStatus]))
		for _, id := range tags {
			usage := counts[id]
			switch {
			case trashed:
				usage.Trashed++
			case status == dongxi.TaskStatusOpen:
				usage.Open++
			case status == dongxi.TaskStatusCompleted:
				usage.Completed++
			case status == dongxi.TaskStatusCancelled:
				usage.Cancelled++
			}
			counts[id] = usage
			if flagTagsItems {
				tagItems[id] = append(tagItems[id], s.itemToOutput(item))
			}
		}
	}

	out := []tagListItem{}
	for _, item := range filtered {
		usage := counts[item.uuid]
		row := tagListItem{ItemOutput: s.itemToOutput(&item), TaskCount: usage.Open, Counts: usage}
		if flagTagsItems {
			items := append([]ItemOutput{}, tagItems[item.uuid]...)
			row.Items = &items
		}
		out = append(out, row)
	}
	if flagJSON {
		return printJSON(out)
	}

	for _, tag := range out {
		title := tag.Title
		if title == "" {
			title = "(untitled)"
		}
		if tag.Shortcut != "" {
			title += fmt.Sprintf("  (shortcut: %s)", tag.Shortcut)
		}
		fmt.Printf("  %s  [%s]  %d open, %d completed, %d cancelled, %d trashed\n",
			strings.Repeat("  ", depth[tag.UUID])+title, tag.UUID, tag.Counts.Open, tag.Counts.Completed, tag.Counts.Cancelled, tag.Counts.Trashed)
		if tag.Items != nil {
			for _, item := range *tag.Items {
				status := item.Status
				if item.EffectivelyTrashed != nil && *item.EffectivelyTrashed {
					status = "trashed"
				}
				fmt.Printf("    %s  (%s)  [%s]\n", item.Title, status, item.UUID)
			}
		}
	}

	if len(filtered) == 0 {
		fmt.Println("  (no tags)")
	} else {
		fmt.Printf("\n%d tag(s)\n", len(filtered))
	}
	return nil
}

// sortTagHierarchy orders each group by its sibling index and emits parents
// immediately before their descendants, as Things does with groups expanded.
func sortTagHierarchy(tags []replayedItem) ([]replayedItem, map[string]int) {
	sortByIndex(tags)
	known := make(map[string]bool, len(tags))
	for _, tag := range tags {
		known[tag.uuid] = true
	}
	children := make(map[string][]replayedItem)
	for _, tag := range tags {
		parent := firstString(tag.fields[dongxi.FieldParentTagIDs])
		if !known[parent] {
			parent = ""
		}
		children[parent] = append(children[parent], tag)
	}

	ordered := make([]replayedItem, 0, len(tags))
	depth := make(map[string]int, len(tags))
	var visit func(replayedItem, int)
	visit = func(tag replayedItem, level int) {
		if _, seen := depth[tag.uuid]; seen {
			return
		}
		depth[tag.uuid] = level
		ordered = append(ordered, tag)
		for _, child := range children[tag.uuid] {
			visit(child, level+1)
		}
	}
	for _, root := range children[""] {
		visit(root, 0)
	}
	// A malformed cycle has no root. Keep its tags visible without looping.
	for _, tag := range tags {
		visit(tag, 0)
	}
	return ordered, depth
}

func (s *thingsState) tagScope(tagUUID string) map[string]bool {
	children := make(map[string][]string)
	for i := range s.items {
		item := &s.items[i]
		if item.entity == string(dongxi.EntityTag) {
			parent := firstString(item.fields[dongxi.FieldParentTagIDs])
			children[parent] = append(children[parent], item.uuid)
		}
	}
	scope := map[string]bool{tagUUID: true}
	queue := []string{tagUUID}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range children[parent] {
			if !scope[child] {
				scope[child] = true
				queue = append(queue, child)
			}
		}
	}
	return scope
}

func (s *thingsState) matchesTagView(item *replayedItem, scope map[string]bool) bool {
	project := s.projects[s.parentProjectID(item)]
	area := s.areas[s.itemAreaID(item)]
	var projectArea *replayedItem
	if project != nil {
		projectArea = s.areas[firstString(project.fields[dongxi.FieldAreaIDs])]
	}
	for _, source := range []*replayedItem{item, project, area, projectArea} {
		if source == nil {
			continue
		}
		for _, tag := range toStringSlice(source.fields[dongxi.FieldTagIDs]) {
			if scope[tag] {
				return true
			}
		}
	}
	return false
}

func runTag(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	task, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if !task.isTaskEntity() {
		return fmt.Errorf("%s is not a task", args[0])
	}

	tag, err := s.resolveUUID(args[1])
	if err != nil {
		return err
	}
	if tag.entity != string(dongxi.EntityTag) {
		return fmt.Errorf("%s is not a tag", args[1])
	}

	// Get current tags and append.
	currentTags := toStringSlice(task.fields[dongxi.FieldTagIDs])
	for _, t := range currentTags {
		if t == tag.uuid {
			fmt.Printf("  %s already has tag %s\n", toStr(task.fields[dongxi.FieldTitle]), toStr(tag.fields[dongxi.FieldTitle]))
			return nil
		}
	}
	newTags := append(currentTags, tag.uuid)

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	commit := map[string]dongxi.CommitItem{
		task.uuid: {
			T: dongxi.ItemTypeModify,
			E: dongxi.EntityType(task.entity),
			P: map[string]any{
				dongxi.FieldTagIDs:           newTags,
				dongxi.FieldModificationDate: now,
			},
		},
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(TagActionOutput{
			TaskUUID:    task.uuid,
			TagUUID:     tag.uuid,
			Action:      "tagged",
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	fmt.Printf("  Tagged %s with %s\n", toStr(task.fields[dongxi.FieldTitle]), toStr(tag.fields[dongxi.FieldTitle]))
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

func runUntag(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	task, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if !task.isTaskEntity() {
		return fmt.Errorf("%s is not a task", args[0])
	}

	tag, err := s.resolveUUID(args[1])
	if err != nil {
		return err
	}

	currentTags := toStringSlice(task.fields[dongxi.FieldTagIDs])
	var newTags []string
	found := false
	for _, t := range currentTags {
		if t == tag.uuid {
			found = true
		} else {
			newTags = append(newTags, t)
		}
	}
	if !found {
		return fmt.Errorf("task does not have that tag")
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	commit := map[string]dongxi.CommitItem{
		task.uuid: {
			T: dongxi.ItemTypeModify,
			E: dongxi.EntityType(task.entity),
			P: map[string]any{
				dongxi.FieldTagIDs:           newTags,
				dongxi.FieldModificationDate: now,
			},
		},
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(TagActionOutput{
			TaskUUID:    task.uuid,
			TagUUID:     tag.uuid,
			Action:      "untagged",
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	fmt.Printf("  Untagged %s from %s\n", toStr(tag.fields[dongxi.FieldTitle]), toStr(task.fields[dongxi.FieldTitle]))
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var result []string
	for _, item := range arr {
		if s, ok := item.(string); ok {
			result = append(result, s)
		}
	}
	return result
}
