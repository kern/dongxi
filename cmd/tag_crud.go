package cmd

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagCreateTagTitle    string
	flagCreateTagShortcut string
)

var createTagCmd = &cobra.Command{
	Use:   "create-tag",
	Short: "Create a new tag",
	RunE:  runCreateTag,
}

var editTagCmd = &cobra.Command{
	Use:   "edit-tag <uuid>",
	Short: "Rename a tag",
	Args:  cobra.ExactArgs(1),
	RunE:  runEditTag,
}

var deleteTagCmd = &cobra.Command{
	Use:   "delete-tag <uuid>",
	Short: "Delete a tag",
	Long: `Delete a tag and the tags nested under it, and take them off all items.

If that affects other tags or items, --yes is required.`,
	Args: cobra.ExactArgs(1),
	RunE: runDeleteTag,
}

var (
	flagEditTagTitle    string
	flagEditTagShortcut string

	flagDeleteTagConfirm bool
)

func init() {
	createTagCmd.Flags().StringVarP(&flagCreateTagTitle, "title", "t", "", "Tag title (required)")
	createTagCmd.Flags().StringVar(&flagCreateTagShortcut, "shortcut", "", "Keyboard shortcut (single character)")
	_ = createTagCmd.MarkFlagRequired("title")

	deleteTagCmd.Flags().BoolVar(&flagDeleteTagConfirm, "yes", false, "Also delete nested tags and take the tags off items")

	editTagCmd.Flags().StringVar(&flagEditTagTitle, "title", "", "New title")
	editTagCmd.Flags().StringVar(&flagEditTagShortcut, "shortcut", "", "Keyboard shortcut (single character, or \"\" to clear)")
}

func runCreateTag(cmd *cobra.Command, args []string) error {
	_, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	tagUUID := newUUID()
	payload := map[string]any{
		dongxi.FieldTitle:        flagCreateTagTitle,
		dongxi.FieldIndex:        dongxi.DefaultIndex,
		dongxi.FieldShortcut:     nil,
		dongxi.FieldParentTagIDs: []string{},
		dongxi.FieldSyncMeta:     dongxi.SyncMeta,
	}
	if flagCreateTagShortcut != "" {
		payload[dongxi.FieldShortcut] = flagCreateTagShortcut
	}
	commit := map[string]dongxi.CommitItem{
		tagUUID: {T: dongxi.ItemTypeCreate, E: dongxi.EntityTag, P: payload},
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(CreateOutput{
			UUID:        tagUUID,
			Type:        "tag",
			Title:       flagCreateTagTitle,
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	fmt.Printf("Created tag: %q  [%s]\n", flagCreateTagTitle, tagUUID)
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

func runEditTag(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	item, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if item.entity != string(dongxi.EntityTag) {
		return fmt.Errorf("%s is not a tag", args[0])
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	payload := map[string]any{}
	changes := []string{}

	if cmd.Flags().Changed("title") {
		payload[dongxi.FieldTitle] = flagEditTagTitle
		changes = append(changes, fmt.Sprintf("title -> %q", flagEditTagTitle))
	}

	if cmd.Flags().Changed("shortcut") {
		if flagEditTagShortcut == "" {
			payload[dongxi.FieldShortcut] = nil
			changes = append(changes, "cleared shortcut")
		} else {
			payload[dongxi.FieldShortcut] = flagEditTagShortcut
			changes = append(changes, fmt.Sprintf("shortcut -> %q", flagEditTagShortcut))
		}
	}

	if len(changes) == 0 {
		return fmt.Errorf("no changes specified (use --title or --shortcut)")
	}

	commit := map[string]dongxi.CommitItem{
		item.uuid: {
			T: dongxi.ItemTypeModify,
			E: dongxi.EntityTag,
			P: payload,
		},
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(EditOutput{
			UUID:        item.uuid,
			Title:       toStr(item.fields[dongxi.FieldTitle]),
			Changes:     changes,
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	title := toStr(item.fields[dongxi.FieldTitle])
	if title == "" {
		title = "(untitled)"
	}
	for _, c := range changes {
		fmt.Printf("  %s: %s\n", title, c)
	}
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

func runDeleteTag(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	item, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if item.entity != string(dongxi.EntityTag) {
		return fmt.Errorf("%s is not a tag", args[0])
	}

	commit, summary := s.deleteTag(item, float64(time.Now().UnixNano())/1e9)
	if summary != "" && !flagDeleteTagConfirm {
		return fmt.Errorf("deleting tag %q also %s; use --yes to confirm", item.title(), summary)
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	title := toStr(item.fields[dongxi.FieldTitle])
	if flagJSON {
		return printJSON(ActionItemOutput{UUID: item.uuid, Title: title, Action: "deleted"})
	}

	if title == "" {
		title = "(untitled)"
	}
	fmt.Printf("  Deleted tag: %s\n", title)
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

// deleteTag deletes a tag as Things does, with the tags nested under it, and
// takes them off every item. It also says what changes besides the tag itself.
func (s *thingsState) deleteTag(tag *replayedItem, now float64) (changeSet, string) {
	changes := changeSet{}
	scope := s.tagScope(tag.uuid)
	var nested []string
	uses := 0
	for i := range s.items {
		item := &s.items[i]
		if scope[item.uuid] {
			changes.remove(item)
			if item != tag {
				nested = append(nested, strconv.Quote(item.title()))
			}
			continue
		}
		tags := toStringSlice(item.fields[dongxi.FieldTagIDs])
		kept := slices.DeleteFunc(slices.Clone(tags), func(uuid string) bool { return scope[uuid] })
		if len(kept) == len(tags) {
			continue
		}
		uses++
		fields := map[string]any{dongxi.FieldTagIDs: append([]string{}, kept...)}
		if item.isTaskEntity() {
			fields[dongxi.FieldModificationDate] = now
		}
		changes.modify(item, fields)
	}

	var effects []string
	if len(nested) > 0 {
		effects = append(effects, fmt.Sprintf("deletes %d nested tag(s) (%s)", len(nested), strings.Join(nested, ", ")))
	}
	if uses > 0 {
		effects = append(effects, fmt.Sprintf("removes tags from %d item(s)", uses))
	}
	return changes, strings.Join(effects, " and ")
}
