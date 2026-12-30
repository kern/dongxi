package cmd

import (
	"fmt"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var flagEmptyTrashConfirm bool

var emptyTrashCmd = &cobra.Command{
	Use:   "empty-trash",
	Short: "Permanently delete all trashed items",
	Long: `Permanently delete all items in the trash. This cannot be undone.

Use --yes to skip the confirmation prompt.`,
	RunE: runEmptyTrash,
}

func init() {
	emptyTrashCmd.Flags().BoolVar(&flagEmptyTrashConfirm, "yes", false, "Skip confirmation prompt")
}

func runEmptyTrash(cmd *cobra.Command, args []string) error {
	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	trashed := s.trashContents()
	if len(trashed) == 0 {
		fmt.Println("Trash is empty.")
		return nil
	}

	if !flagEmptyTrashConfirm {
		return fmt.Errorf("this will permanently delete %d item(s), including the contents of trashed projects; use --yes to confirm", len(trashed))
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	commit := map[string]dongxi.CommitItem{}
	for _, item := range trashed {
		commit[item.uuid] = dongxi.CommitItem{
			T: dongxi.ItemTypeDelete,
			E: dongxi.EntityType(item.entity),
			P: map[string]any{},
		}
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(BulkActionOutput{
			Items:       []ActionItemOutput{{Action: "emptied trash", Title: fmt.Sprintf("%d items", len(trashed))}},
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	fmt.Printf("Permanently deleted %d item(s).\n", len(trashed))
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

// trashContents returns the trashed items, everything in trashed projects, and
// the checklists of both. Without their parents, these would show up in Anytime.
func (s *thingsState) trashContents() []replayedItem {
	var result []replayedItem
	deleted := map[string]bool{}
	for _, item := range s.items {
		if toBool(item.fields[dongxi.FieldTrashed]) || s.isOrphanedByTrashedParent(&item) {
			deleted[item.uuid] = true
			result = append(result, item)
		}
	}
	for _, item := range s.items {
		if deleted[firstString(item.fields[dongxi.FieldTaskIDs])] {
			result = append(result, item)
		}
	}
	return result
}
