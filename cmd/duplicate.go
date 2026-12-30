package cmd

import (
	"fmt"
	"slices"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var duplicateCmd = &cobra.Command{
	Use:   "duplicate <uuid>",
	Short: "Duplicate a to-do, project, or heading",
	Long: `Duplicate a to-do, project, or heading. The copy is open.

A project or heading is copied with its open to-dos and their checklists. If the
original is already closed, everything in it is copied. Repeating items can't be
duplicated, which is also the case in Things.`,
	Args: cobra.ExactArgs(1),
	RunE: runDuplicate,
}

func runDuplicate(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	item, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if !item.isTaskEntity() {
		return fmt.Errorf("%s is a %s, not a task", args[0], item.entity)
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	commit := changeSet{}
	dupUUID, err := s.duplicateItem(commit, item, now)
	if err != nil {
		return err
	}
	checklistItems := s.checklistForTask(item.uuid)

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(CreateOutput{
			UUID:           dupUUID,
			Type:           taskTypeName(dongxi.TaskType(toInt(item.fields[dongxi.FieldType]))),
			Title:          toStr(item.fields[dongxi.FieldTitle]),
			ChecklistCount: len(checklistItems),
			ServerIndex:    resp.ServerHeadIndex,
		})
	}

	fmt.Printf("  Duplicated: %s  [%s]\n", item.title(), dupUUID)
	if len(checklistItems) > 0 {
		fmt.Printf("  with %d checklist item(s)\n", len(checklistItems))
	}
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

// duplicateItem adds an open copy of an item, its checklist, and its contents.
func (s *thingsState) duplicateItem(changes changeSet, item *replayedItem, now float64) (string, error) {
	contents := []*replayedItem{}
	if !item.hasType(dongxi.TaskTypeTask) {
		contents = s.contents(changeSet{}, item.uuid)
	}
	for _, part := range append([]*replayedItem{item}, contents...) {
		if part.isRepeatTemplate() {
			return "", fmt.Errorf("%q repeats, and repeating items can't be duplicated", part.title())
		}
	}

	copyOf := map[string]string{}
	add := func(original *replayedItem, fields map[string]any) {
		uuid := changes.create(original.entity, fields)
		copyOf[original.uuid] = uuid
		s.copyChecklist(changes, original, uuid, now)
	}
	add(item, copiedFields(item, now))

	closed := !changeSet{}.isOpen(item)
	// Headings first, so that the to-dos can point to the new ones.
	slices.SortStableFunc(contents, func(a, b *replayedItem) int {
		return boolToInt(b.hasType(dongxi.TaskTypeHeading)) - boolToInt(a.hasType(dongxi.TaskTypeHeading))
	})
	for _, part := range contents {
		if !closed && !(changeSet{}).isOpen(part) {
			continue
		}
		fields := copiedFields(part, now)
		if heading := copyOf[firstString(part.fields[dongxi.FieldHeadingIDs])]; heading != "" {
			setParent(fields, dongxi.FieldHeadingIDs, heading)
		} else {
			setParent(fields, dongxi.FieldProjectIDs, copyOf[item.uuid])
		}
		add(part, fields)
	}
	return copyOf[item.uuid], nil
}
