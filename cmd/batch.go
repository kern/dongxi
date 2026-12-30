package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var flagBatchDryRun bool

var batchCmd = &cobra.Command{
	Use:   "batch",
	Short: "Execute multiple operations in a single API call",
	Long: `Read a JSON array of operations from stdin and execute them all in one commit.

Instead of running many individual commands (each loading full state from the API),
batch combines everything into a single state load and a single API commit. This is
dramatically faster and avoids rate limiting.

INPUT FORMAT

The input is a JSON array of operation objects. Every object must have "op" and "uuid".
Additional fields depend on the operation. Fields marked with ? are optional.

  [
    {"op": "complete", "uuid": "<task-uuid>"},
    {"op": "reopen",   "uuid": "<task-uuid>"},
    {"op": "cancel",   "uuid": "<task-uuid>"},
    {"op": "trash",    "uuid": "<task-uuid>"},
    {"op": "untrash",  "uuid": "<task-uuid>"},
    {"op": "move",     "uuid": "<task-uuid>", "destination": "today", "area": "<area-uuid>", "project": "<project-uuid>"},
    {"op": "tag",      "uuid": "<task-uuid>", "tag": "<tag-uuid>"},
    {"op": "untag",    "uuid": "<task-uuid>", "tag": "<tag-uuid>"},
    {"op": "edit",     "uuid": "<task-uuid>", "title": "New title", "note": "New note", "scheduled": "2026-04-01", "deadline": "2026-05-01"},
    {"op": "convert",  "uuid": "<task-uuid>", "to": "project"}
  ]

OPERATIONS

  complete   Mark a task as completed.
             Fields: uuid, open_todos?
             For a project with open to-dos, set open_todos to "complete" or
             "cancel" to close them too.

  reopen     Reopen a completed or cancelled task.
             Fields: uuid

  cancel     Cancel a task (mark as cancelled).
             Fields: uuid, open_todos? (as for complete)

  trash      Move a task to the trash.
             Fields: uuid

  untrash    Restore a task from the trash.
             Fields: uuid

  move       Move a task to a different area, project, heading, or destination.
             Fields: uuid, area?, project?, heading?, destination?
             At least one of area/project/heading/destination is required.
             Set area, project, or heading to "" to clear it.
             Destination must be "inbox", "today", "anytime", or "someday".

  tag        Add a tag to a task.
             Fields: uuid, tag (the tag's UUID)

  untag      Remove a tag from a task.
             Fields: uuid, tag (the tag's UUID)

  edit       Edit a task's title, note, scheduled date, or deadline.
             Fields: uuid, title?, note?, scheduled?, deadline?
             At least one field is required.
             Set note/scheduled/deadline to "" to clear it.
             Dates use YYYY-MM-DD format.

  convert    Replace a task with a project or vice versa. The new item has a new
             UUID, and a checklist becomes the project's to-dos. Use a separate
             batch for other changes to the same item.
             Fields: uuid, to (must be "task" or "project")

MERGING

Multiple operations on the same UUID are merged into one commit entry.
For example, moving a task to today AND tagging it produces a single API
write. Tag/untag operations accumulate correctly — you can add and remove
multiple tags on the same task in one batch.

EXAMPLES

  Move all inbox tasks to today:
    dongxi list --json -f inbox \
      | jq '[.[] | {op: "move", uuid: .uuid, destination: "today"}]' \
      | dongxi batch

  Move inbox to today and assign to an area:
    dongxi list --json -f inbox \
      | jq '[.[] | {op: "move", uuid: .uuid, destination: "today", area: "AREA_UUID"}]' \
      | dongxi batch

  Complete all tasks in a project:
    dongxi list --json -f all --project <project-uuid> \
      | jq '[.[] | {op: "complete", uuid: .uuid}]' \
      | dongxi batch

  Tag all tasks matching a search:
    dongxi search --json "grocery" \
      | jq '[.[] | {op: "tag", uuid: .uuid, tag: "TAG_UUID"}]' \
      | dongxi batch

  Mix different operations:
    echo '[
      {"op": "complete", "uuid": "abc123"},
      {"op": "move", "uuid": "def456", "destination": "today"},
      {"op": "tag", "uuid": "def456", "tag": "ghi789"}
    ]' | dongxi batch

  Preview what would happen without committing:
    dongxi list --json -f inbox \
      | jq '[.[] | {op: "move", uuid: .uuid, destination: "today"}]' \
      | dongxi batch --dry-run

  Read operations from a file:
    dongxi batch < operations.json`,
	RunE: runBatch,
}

func init() {
	batchCmd.Flags().BoolVar(&flagBatchDryRun, "dry-run", false, "Preview operations without committing")
}

type batchOp struct {
	Op          string  `json:"op"`
	UUID        string  `json:"uuid" jsonschema:"item to change"`
	Area        *string `json:"area,omitempty" jsonschema:"for move: area UUID"`
	Project     *string `json:"project,omitempty" jsonschema:"for move: project UUID"`
	Heading     *string `json:"heading,omitempty" jsonschema:"for move: heading UUID"`
	Destination string  `json:"destination,omitempty" jsonschema:"for move: list to move it to"`
	Tag         string  `json:"tag,omitempty" jsonschema:"for tag and untag: tag UUID"`
	Title       *string `json:"title,omitempty" jsonschema:"for edit"`
	Note        *string `json:"note,omitempty" jsonschema:"for edit: replaces the existing notes"`
	Scheduled   *string `json:"scheduled,omitempty" jsonschema:"for edit: start date"`
	Deadline    *string `json:"deadline,omitempty" jsonschema:"for edit: due date"`
	OpenTodos   string  `json:"open_todos,omitempty" jsonschema:"for complete and cancel, on a project with open to-dos: complete or cancel them too"`
	To          string  `json:"to,omitempty" jsonschema:"for convert: target type"`
}

// conversion is a convert operation, by its position in the batch.
type conversion struct {
	item      *replayedItem
	to        dongxi.TaskType
	operation int
}

// batchAccum accumulates commit fields for a single UUID.
type batchAccum struct {
	uuid    string
	entity  dongxi.EntityType
	payload map[string]any
	// Tag tracking: we need to build the final tag list from current state + adds - removes.
	tagsToAdd    []string
	tagsToRemove []string
	hasTags      bool
	descriptions []string
}

func runBatch(cmd *cobra.Command, args []string) error {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}

	data = trimBOM(data)
	if len(strings.TrimSpace(string(data))) == 0 {
		fmt.Println("Nothing to do (empty input).")
		return nil
	}

	var ops []batchOp
	if err := json.Unmarshal(data, &ops); err != nil {
		return fmt.Errorf("parse JSON: expected a JSON array of operations (e.g. [{\"op\":\"complete\",\"uuid\":\"...\"}]): %w", err)
	}

	if len(ops) == 0 {
		fmt.Println("Nothing to do (empty array).")
		return nil
	}

	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	now := float64(time.Now().UnixNano()) / 1e9

	// Accumulate operations per UUID.
	accums := map[string]*batchAccum{}
	commit := changeSet{}
	var statuses []statusRequest
	var conversions []conversion
	var ordered []*batchAccum // In the order given.
	getAccum := func(uuid string, entity dongxi.EntityType) *batchAccum {
		a, ok := accums[uuid]
		if !ok {
			a = &batchAccum{
				uuid:    uuid,
				entity:  entity,
				payload: map[string]any{dongxi.FieldModificationDate: now},
			}
			accums[uuid] = a
			commit[uuid] = dongxi.CommitItem{T: dongxi.ItemTypeModify, E: entity, P: a.payload}
			ordered = append(ordered, a)
		}
		return a
	}

	validOps := map[string]bool{
		"complete": true, "reopen": true, "cancel": true, "trash": true, "untrash": true,
		"move": true, "tag": true, "untag": true, "edit": true, "convert": true,
	}

	for i, op := range ops {
		if op.Op == "" {
			return fmt.Errorf("operation %d: missing op field", i)
		}
		if !validOps[op.Op] {
			return fmt.Errorf("operation %d: unknown op %q (valid: complete, reopen, cancel, trash, untrash, move, tag, untag, edit, convert)", i, op.Op)
		}
		if op.UUID == "" {
			return fmt.Errorf("operation %d (%s): missing uuid", i, op.Op)
		}

		item, err := s.resolveUUID(op.UUID)
		if err != nil {
			return fmt.Errorf("operation %d (%s): %w", i, op.Op, err)
		}

		title := toStr(item.fields[dongxi.FieldTitle])
		if title == "" {
			title = "(untitled)"
		}

		switch op.Op {
		case "complete":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			statuses = append(statuses, statusRequest{item, dongxi.TaskStatusCompleted, op.OpenTodos, fmt.Sprintf("operation %d (complete): ", i)})
			a.descriptions = append(a.descriptions, fmt.Sprintf("complete %q", title))

		case "reopen":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			statuses = append(statuses, statusRequest{item, dongxi.TaskStatusOpen, "", fmt.Sprintf("operation %d (reopen): ", i)})
			a.descriptions = append(a.descriptions, fmt.Sprintf("reopen %q", title))

		case "cancel":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			statuses = append(statuses, statusRequest{item, dongxi.TaskStatusCancelled, op.OpenTodos, fmt.Sprintf("operation %d (cancel): ", i)})
			a.descriptions = append(a.descriptions, fmt.Sprintf("cancel %q", title))

		case "trash":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			if err := s.checkTrash(item); err != nil {
				return fmt.Errorf("operation %d: %w", i, err)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			a.payload[dongxi.FieldTrashed] = true
			a.descriptions = append(a.descriptions, fmt.Sprintf("trash %q", title))

		case "untrash":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			a.payload[dongxi.FieldTrashed] = false
			a.descriptions = append(a.descriptions, fmt.Sprintf("untrash %q", title))

		case "move":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			changes := []string{}

			if op.Area != nil {
				if *op.Area == "" {
					a.payload[dongxi.FieldAreaIDs] = []string{}
					changes = append(changes, "clear area")
				} else {
					area, err := s.resolveUUID(*op.Area)
					if err != nil {
						return fmt.Errorf("operation %d: resolve area: %w", i, err)
					}
					if area.entity != string(dongxi.EntityArea) {
						return fmt.Errorf("operation %d: %s is not an area", i, *op.Area)
					}
					setParent(a.payload, dongxi.FieldAreaIDs, area.uuid)
					changes = append(changes, fmt.Sprintf("area -> %s", toStr(area.fields[dongxi.FieldTitle])))
				}
			}

			if op.Project != nil {
				if *op.Project == "" {
					a.payload[dongxi.FieldProjectIDs] = []string{}
					a.payload[dongxi.FieldHeadingIDs] = []string{}
					changes = append(changes, "clear project")
				} else {
					proj, err := s.resolveUUID(*op.Project)
					if err != nil {
						return fmt.Errorf("operation %d: resolve project: %w", i, err)
					}
					if toInt(proj.fields[dongxi.FieldType]) != int(dongxi.TaskTypeProject) {
						return fmt.Errorf("operation %d: %s is not a project", i, *op.Project)
					}
					setParent(a.payload, dongxi.FieldProjectIDs, proj.uuid)
					changes = append(changes, fmt.Sprintf("project -> %s", toStr(proj.fields[dongxi.FieldTitle])))
				}
			}

			if op.Destination != "" {
				if err := item.checkSchedulable(); err != nil {
					return fmt.Errorf("operation %d: %w", i, err)
				}
				switch strings.ToLower(op.Destination) {
				case "inbox":
					a.payload[dongxi.FieldDestination] = int(dongxi.TaskDestinationInbox)
					a.payload[dongxi.FieldScheduledDate] = nil
					a.payload[dongxi.FieldTodayIndexRef] = nil
					changes = append(changes, "destination -> inbox")
				case "anytime":
					a.payload[dongxi.FieldDestination] = int(dongxi.TaskDestinationAnytime)
					a.payload[dongxi.FieldScheduledDate] = nil
					a.payload[dongxi.FieldTodayIndexRef] = nil
					a.payload[dongxi.FieldStartBucket] = 0
					changes = append(changes, "destination -> anytime")
				case "today":
					a.payload[dongxi.FieldDestination] = int(dongxi.TaskDestinationAnytime)
					t := time.Now()
					midnight := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix()
					a.payload[dongxi.FieldScheduledDate] = midnight
					a.payload[dongxi.FieldTodayIndexRef] = midnight
					changes = append(changes, "destination -> today")
				case "someday":
					a.payload[dongxi.FieldDestination] = int(dongxi.TaskDestinationSomeday)
					a.payload[dongxi.FieldScheduledDate] = nil
					a.payload[dongxi.FieldTodayIndexRef] = nil
					changes = append(changes, "destination -> someday")
				default:
					return fmt.Errorf("operation %d: unknown destination %q", i, op.Destination)
				}
			}

			if op.Heading != nil {
				if *op.Heading == "" {
					clearHeading(s, item, a.payload)
					changes = append(changes, "clear heading")
				} else {
					heading, err := s.resolveUUID(*op.Heading)
					if err != nil {
						return fmt.Errorf("operation %d: resolve heading: %w", i, err)
					}
					if toInt(heading.fields[dongxi.FieldType]) != int(dongxi.TaskTypeHeading) {
						return fmt.Errorf("operation %d: %s is not a heading", i, *op.Heading)
					}
					setParent(a.payload, dongxi.FieldHeadingIDs, heading.uuid)
					changes = append(changes, fmt.Sprintf("heading -> %s", toStr(heading.fields[dongxi.FieldTitle])))
				}
			}

			leaveInbox(item, a.payload)

			if len(changes) == 0 {
				return fmt.Errorf("operation %d: move requires at least one of area, project, heading, or destination", i)
			}
			a.descriptions = append(a.descriptions, fmt.Sprintf("move %q: %s", title, strings.Join(changes, ", ")))

		case "tag":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			if op.Tag == "" {
				return fmt.Errorf("operation %d: tag op requires a tag UUID", i)
			}
			tag, err := s.resolveUUID(op.Tag)
			if err != nil {
				return fmt.Errorf("operation %d: resolve tag: %w", i, err)
			}
			if tag.entity != string(dongxi.EntityTag) {
				return fmt.Errorf("operation %d: %s is not a tag", i, op.Tag)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			a.tagsToAdd = append(a.tagsToAdd, tag.uuid)
			a.hasTags = true
			a.descriptions = append(a.descriptions, fmt.Sprintf("tag %q + %s", title, toStr(tag.fields[dongxi.FieldTitle])))

		case "untag":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			if op.Tag == "" {
				return fmt.Errorf("operation %d: untag op requires a tag UUID", i)
			}
			tag, err := s.resolveUUID(op.Tag)
			if err != nil {
				return fmt.Errorf("operation %d: resolve tag: %w", i, err)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			a.tagsToRemove = append(a.tagsToRemove, tag.uuid)
			a.hasTags = true
			a.descriptions = append(a.descriptions, fmt.Sprintf("untag %q - %s", title, toStr(tag.fields[dongxi.FieldTitle])))

		case "edit":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task", i, op.UUID)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			changes := []string{}

			if op.Title != nil {
				a.payload[dongxi.FieldTitle] = *op.Title
				changes = append(changes, fmt.Sprintf("title -> %q", *op.Title))
			}

			if op.Note != nil {
				if *op.Note == "" {
					a.payload[dongxi.FieldNote] = dongxi.EmptyNote
					changes = append(changes, "clear note")
				} else {
					a.payload[dongxi.FieldNote] = dongxi.NewNote(*op.Note)
					changes = append(changes, "update note")
				}
			}

			if op.Scheduled != nil || op.Deadline != nil {
				if err := item.checkSchedulable(); err != nil {
					return fmt.Errorf("operation %d: %w", i, err)
				}
			}

			if op.Scheduled != nil {
				if *op.Scheduled == "" {
					clearStartDate(item, a.payload)
					changes = append(changes, "clear scheduled")
				} else {
					t, err := time.Parse("2006-01-02", *op.Scheduled)
					if err != nil {
						return fmt.Errorf("operation %d: parse scheduled date %q: %w", i, *op.Scheduled, err)
					}
					setStartDate(a.payload, t.Unix())
					changes = append(changes, fmt.Sprintf("scheduled -> %s", *op.Scheduled))
				}
			}

			if op.Deadline != nil {
				if *op.Deadline == "" {
					a.payload[dongxi.FieldDeadline] = nil
					changes = append(changes, "clear deadline")
				} else {
					t, err := time.Parse("2006-01-02", *op.Deadline)
					if err != nil {
						return fmt.Errorf("operation %d: parse deadline date %q: %w", i, *op.Deadline, err)
					}
					a.payload[dongxi.FieldDeadline] = t.Unix()
					changes = append(changes, fmt.Sprintf("deadline -> %s", *op.Deadline))
				}
			}

			if len(changes) == 0 {
				return fmt.Errorf("operation %d: edit requires at least one of title, note, scheduled, or deadline", i)
			}
			a.descriptions = append(a.descriptions, fmt.Sprintf("edit %q: %s", title, strings.Join(changes, ", ")))

		case "convert":
			if !item.isTaskEntity() {
				return fmt.Errorf("operation %d: %s is not a task or project", i, op.UUID)
			}
			if op.To == "" {
				return fmt.Errorf("operation %d: convert requires a 'to' field (task or project)", i)
			}
			var targetType dongxi.TaskType
			switch op.To {
			case "task":
				targetType = dongxi.TaskTypeTask
			case "project":
				targetType = dongxi.TaskTypeProject
			default:
				return fmt.Errorf("operation %d: unknown convert target %q", i, op.To)
			}
			a := getAccum(item.uuid, dongxi.EntityType(item.entity))
			conversions = append(conversions, conversion{item, targetType, i})
			a.descriptions = append(a.descriptions, fmt.Sprintf("convert %q -> %s", title, op.To))

		}
	}

	if err := s.setStatuses(commit, statuses, now); err != nil {
		return err
	}

	// Resolve tag accumulations against current state.
	for uuid, a := range accums {
		if !a.hasTags {
			continue
		}
		currentTags := toStringSlice(s.byUUID[uuid].fields[dongxi.FieldTagIDs])

		finalTags := []string{}
		for _, t := range append(currentTags, a.tagsToAdd...) {
			if !slices.Contains(finalTags, t) && !slices.Contains(a.tagsToRemove, t) {
				finalTags = append(finalTags, t)
			}
		}
		a.payload[dongxi.FieldTagIDs] = finalTags
	}

	// Converting replaces the item, so nothing else can change it.
	for _, c := range conversions {
		if len(accums[c.item.uuid].descriptions) > 1 {
			return fmt.Errorf("operation %d (convert): convert %q in a separate batch from its other changes", c.operation, c.item.title())
		}
		if _, err := s.convertItem(commit, c.item, c.to, now); err != nil {
			return fmt.Errorf("operation %d (convert): %w", c.operation, err)
		}
		accums[c.item.uuid].payload = commit[c.item.uuid].P
	}

	// Dry run.
	if flagBatchDryRun {
		if flagJSON {
			var ops []BatchOpOutput
			for _, a := range ordered {
				ops = append(ops, BatchOpOutput{
					UUID:         a.uuid,
					Descriptions: a.descriptions,
					Payload:      a.payload,
				})
			}
			return printJSON(BatchOutput{DryRun: true, Operations: ops, Count: len(commit)})
		}

		fmt.Printf("Dry run: %d item(s) would be modified\n\n", len(commit))
		for _, a := range ordered {
			for _, d := range a.descriptions {
				fmt.Printf("  %s\n", d)
			}
		}
		return nil
	}

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		var ops []BatchOpOutput
		for _, a := range ordered {
			ops = append(ops, BatchOpOutput{
				UUID:         a.uuid,
				Descriptions: a.descriptions,
			})
		}
		return printJSON(BatchOutput{
			Committed:   len(commit),
			Operations:  ops,
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	for _, a := range ordered {
		for _, d := range a.descriptions {
			fmt.Printf("  %s\n", d)
		}
	}
	fmt.Printf("\n%d item(s) committed. Server index: %d\n", len(commit), resp.ServerHeadIndex)
	return nil
}

// trimBOM removes a UTF-8 BOM if present.
func trimBOM(data []byte) []byte {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return data[3:]
	}
	return data
}
