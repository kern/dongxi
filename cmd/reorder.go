package cmd

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagReorderAfter  string
	flagReorderBefore string
	flagReorderTop    bool
	flagReorderBottom bool
	flagReorderToday  bool
)

var reorderCmd = &cobra.Command{
	Use:   "reorder <uuid>",
	Short: "Reorder a task within its list",
	Long: `Reorder a task by placing it relative to another task.

Examples:
  dongxi reorder <uuid> --top              # move to top of list
  dongxi reorder <uuid> --bottom           # move to bottom of list
  dongxi reorder <uuid> --after <uuid>     # place after another task
  dongxi reorder <uuid> --before <uuid>    # place before another task
  dongxi reorder <uuid> --top --today      # move to top of Today list`,
	Args: cobra.ExactArgs(1),
	RunE: runReorder,
}

func init() {
	reorderCmd.Flags().StringVar(&flagReorderAfter, "after", "", "Place after this task UUID")
	reorderCmd.Flags().StringVar(&flagReorderBefore, "before", "", "Place before this task UUID")
	reorderCmd.Flags().BoolVar(&flagReorderTop, "top", false, "Move to top of list")
	reorderCmd.Flags().BoolVar(&flagReorderBottom, "bottom", false, "Move to bottom of list")
	reorderCmd.Flags().BoolVar(&flagReorderToday, "today", false, "Reorder within the Today list (uses today index)")
}

func runReorder(cmd *cobra.Command, args []string) error {
	opts := 0
	if flagReorderAfter != "" {
		opts++
	}
	if flagReorderBefore != "" {
		opts++
	}
	if flagReorderTop {
		opts++
	}
	if flagReorderBottom {
		opts++
	}
	if opts != 1 {
		return fmt.Errorf("specify exactly one of --top, --bottom, --after, or --before")
	}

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

	if flagReorderToday {
		if err := item.checkSchedulable(); err != nil {
			return err
		}
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	// Choose index field based on --today flag.
	indexField := dongxi.FieldIndex
	if flagReorderToday {
		indexField = dongxi.FieldTodayIndex
	}

	// Collect all sibling tasks to determine index range.
	// Siblings share the same destination and parent.
	itemDest := toInt(item.fields[dongxi.FieldDestination])
	itemProj := firstString(item.fields[dongxi.FieldProjectIDs])
	itemHeading := firstString(item.fields[dongxi.FieldHeadingIDs])
	itemArea := firstString(item.fields[dongxi.FieldAreaIDs])
	var siblings []replayedItem
	for _, t := range s.items {
		if !t.isTaskEntity() {
			continue
		}
		if toInt(t.fields[dongxi.FieldType]) != int(dongxi.TaskTypeTask) {
			continue
		}
		if toInt(t.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen) {
			continue
		}
		if toBool(t.fields[dongxi.FieldTrashed]) {
			continue
		}
		if flagReorderToday {
			// For today reordering, siblings are all tasks in the Today list.
			if toInt(t.fields[dongxi.FieldDestination]) != int(dongxi.TaskDestinationAnytime) ||
				toFloat(t.fields[dongxi.FieldScheduledDate]) == 0 {
				continue
			}
		} else {
			if toInt(t.fields[dongxi.FieldDestination]) != itemDest {
				continue
			}
			if firstString(t.fields[dongxi.FieldProjectIDs]) != itemProj ||
				firstString(t.fields[dongxi.FieldHeadingIDs]) != itemHeading ||
				firstString(t.fields[dongxi.FieldAreaIDs]) != itemArea {
				continue
			}
		}
		siblings = append(siblings, t)
	}

	// Items to push down so the moved item fits between its neighbors.
	shifted := map[string]int{}
	var newIx int
	var neighbor *replayedItem
	switch {
	case flagReorderTop:
		newIx = toInt(item.fields[indexField]) - 1000
		for i := range siblings {
			if ix := toInt(siblings[i].fields[indexField]) - 1000; ix < newIx {
				newIx = ix
			}
		}
	case flagReorderBottom:
		newIx = toInt(item.fields[indexField]) + 1000
		for i := range siblings {
			if ix := toInt(siblings[i].fields[indexField]) + 1000; ix > newIx {
				newIx = ix
			}
		}
	default:
		query, flag := flagReorderAfter, "--after"
		if query == "" {
			query, flag = flagReorderBefore, "--before"
		}
		neighbor, err = s.resolveUUID(query)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", flag, err)
		}
		if neighbor.uuid == item.uuid {
			return fmt.Errorf("cannot place an item next to itself")
		}
		newIx = placeNextTo(neighbor, siblings, indexField, flagReorderAfter != "", item.uuid, shifted)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	payload := map[string]any{indexField: newIx, dongxi.FieldModificationDate: now}
	if flagReorderToday {
		// Today sorts by this date, newest first, before the index.
		day := item.fields[dongxi.FieldTodayIndexRef]
		for i := range siblings {
			ref := siblings[i].fields[dongxi.FieldTodayIndexRef]
			if flagReorderTop && toFloat(ref) > toFloat(day) || flagReorderBottom && toFloat(ref) < toFloat(day) {
				day = ref
			}
		}
		if neighbor != nil {
			day = neighbor.fields[dongxi.FieldTodayIndexRef]
		}
		payload[dongxi.FieldTodayIndexRef] = day
	}
	commit := map[string]dongxi.CommitItem{
		item.uuid: {T: dongxi.ItemTypeModify, E: dongxi.EntityType(item.entity), P: payload},
	}
	for uuid, ix := range shifted {
		commit[uuid] = dongxi.CommitItem{
			T: dongxi.ItemTypeModify,
			E: dongxi.EntityType(s.byUUID[uuid].entity),
			P: map[string]any{indexField: ix},
		}
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(ReorderOutput{
			UUID:        item.uuid,
			Title:       toStr(item.fields[dongxi.FieldTitle]),
			Index:       newIx,
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	title := toStr(item.fields[dongxi.FieldTitle])
	if title == "" {
		title = "(untitled)"
	}
	fmt.Printf("  %s: reordered (ix=%d)\n", title, newIx)
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

// placeNextTo returns an index directly before or after a neighbor. If there is
// no room, it records higher indexes for the items that follow.
func placeNextTo(neighbor *replayedItem, siblings []replayedItem, field string, after bool, moved string, shifted map[string]int) int {
	list := []replayedItem{}
	for _, sib := range siblings {
		sameDay := toFloat(sib.fields[dongxi.FieldTodayIndexRef]) == toFloat(neighbor.fields[dongxi.FieldTodayIndexRef])
		if sib.uuid != moved && sib.uuid != neighbor.uuid && (field != dongxi.FieldTodayIndex || sameDay) {
			list = append(list, sib)
		}
	}
	list = append(list, *neighbor)
	sort.SliceStable(list, func(i, j int) bool {
		a, b := toInt(list[i].fields[field]), toInt(list[j].fields[field])
		if a != b {
			return a < b
		}
		return list[i].uuid < list[j].uuid
	})

	pos := slices.IndexFunc(list, func(sib replayedItem) bool { return sib.uuid == neighbor.uuid })
	if after {
		pos++
	}
	if pos == 0 {
		return toInt(neighbor.fields[field]) - 1
	}
	newIx := toInt(list[pos-1].fields[field]) + 1
	last := newIx
	for _, sib := range list[pos:] {
		if toInt(sib.fields[field]) > last {
			break
		}
		last++
		shifted[sib.uuid] = last
	}
	return newIx
}
