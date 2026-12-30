package cmd

import (
	"fmt"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var convertCmd = &cobra.Command{
	Use:   "convert <uuid>",
	Short: "Convert a task to a project or vice versa",
	Long: `Convert between task and project types.

Examples:
  dongxi convert <uuid> --to project     # convert task to project
  dongxi convert <uuid> --to task        # convert project to task`,
	Args: cobra.ExactArgs(1),
	RunE: runConvert,
}

var flagConvertTo string

func init() {
	convertCmd.Flags().StringVar(&flagConvertTo, "to", "", "Target type: task or project (required)")
	_ = convertCmd.MarkFlagRequired("to")
}

func runConvert(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	item, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if !item.isTaskEntity() {
		return fmt.Errorf("%s is a %s, not a task or project", args[0], item.entity)
	}

	var targetType dongxi.TaskType
	switch flagConvertTo {
	case "task":
		targetType = dongxi.TaskTypeTask
	case "project":
		targetType = dongxi.TaskTypeProject
	default:
		return fmt.Errorf("unknown target type %q: must be task or project", flagConvertTo)
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	commit := changeSet{}
	newUUID, err := s.convertItem(commit, item, targetType, now)
	if err != nil {
		return err
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(EditOutput{
			UUID:        newUUID,
			Title:       toStr(item.fields[dongxi.FieldTitle]),
			Changes:     []string{fmt.Sprintf("type -> %s", flagConvertTo)},
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	fmt.Printf("  Converted %q to %s  [%s]\n", item.title(), flagConvertTo, newUUID)
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

// convertItem replaces an item with a new one of the other type and returns the
// new ID. Things does this too: it never changes the type of an item. Checklist
// items become the to-dos of a new project.
func (s *thingsState) convertItem(changes changeSet, item *replayedItem, target dongxi.TaskType, now float64) (string, error) {
	switch {
	case item.hasType(target):
		return "", fmt.Errorf("%q is already a %s", item.title(), taskTypeName(target))
	case item.hasType(dongxi.TaskTypeHeading):
		return "", fmt.Errorf("%q is a heading; convert it in Things", item.title())
	case item.isRepeatTemplate() || firstString(item.fields[dongxi.FieldRepeatTemplateIDs]) != "":
		return "", fmt.Errorf("%q repeats, so it can't be converted", item.title())
	case item.hasType(dongxi.TaskTypeProject) && len(s.contents(changes, item.uuid)) > 0:
		return "", fmt.Errorf("project %q is not empty; move or trash what is in it first", item.title())
	}

	fields := copiedFields(item, now)
	fields[dongxi.FieldType] = int(target)
	for _, field := range []string{dongxi.FieldStatus, dongxi.FieldStopDate, dongxi.FieldTrashed} {
		if v, ok := item.fields[field]; ok {
			fields[field] = v
		}
	}
	if target == dongxi.TaskTypeProject {
		// A project can only be in an area, and never in the Inbox.
		fields[dongxi.FieldProjectIDs] = []string{}
		fields[dongxi.FieldHeadingIDs] = []string{}
		if area := s.itemAreaID(item); area != "" {
			fields[dongxi.FieldAreaIDs] = []string{area}
		}
		if toInt(fields[dongxi.FieldDestination]) == int(dongxi.TaskDestinationInbox) {
			fields[dongxi.FieldDestination] = int(dongxi.TaskDestinationAnytime)
		}
	}
	uuid := changes.create(item.entity, fields)
	changes.remove(item)

	for _, entry := range s.checklistForTask(item.uuid) {
		todo := newTaskFields(now)
		todo[dongxi.FieldTitle] = toStr(entry.fields[dongxi.FieldTitle])
		todo[dongxi.FieldStatus] = toInt(entry.fields[dongxi.FieldStatus])
		todo[dongxi.FieldStopDate] = entry.fields[dongxi.FieldStopDate]
		todo[dongxi.FieldIndex] = toInt(entry.fields[dongxi.FieldIndex])
		todo[dongxi.FieldTodayIndex] = 0
		todo[dongxi.FieldDestination] = int(dongxi.TaskDestinationAnytime)
		todo[dongxi.FieldProjectIDs] = []string{uuid}
		changes.create(item.entity, todo)
		changes.remove(&entry)
	}
	return uuid, nil
}
