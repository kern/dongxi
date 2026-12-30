package cmd

import (
	"errors"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpNoInput struct{}

type mcpUUIDInput struct {
	UUID string `json:"uuid" jsonschema:"item UUID or unique prefix"`
}

type mcpUUIDsInput struct {
	UUIDs []string `json:"uuids" jsonschema:"item UUIDs"`
}

type mcpListTasksInput struct {
	Filter  string `json:"filter,omitempty" jsonschema:"which list to show (default inbox); all means every open to-do and any-status adds completed and cancelled ones"`
	Project string `json:"project,omitempty" jsonschema:"project UUID or exact title"`
	Area    string `json:"area,omitempty" jsonschema:"area UUID or exact title"`
	Tag     string `json:"tag,omitempty" jsonschema:"tag UUID or exact title, including nested and inherited tags"`
}

type mcpQueryInput struct {
	Pattern         string `json:"pattern,omitempty" jsonschema:"regular expression to match; omit to match everything"`
	Field           string `json:"field,omitempty" jsonschema:"field to match (default all)"`
	Type            string `json:"type,omitempty" jsonschema:"item type (default all, which includes checklist items)"`
	Status          string `json:"status,omitempty" jsonschema:"status (default open)"`
	Destination     string `json:"destination,omitempty" jsonschema:"list the item belongs to (default any)"`
	Area            string `json:"area,omitempty" jsonschema:"area UUID or exact title"`
	Project         string `json:"project,omitempty" jsonschema:"project UUID or exact title"`
	Tag             string `json:"tag,omitempty" jsonschema:"tag UUID or exact title"`
	ScheduledAfter  string `json:"scheduled_after,omitempty" jsonschema:"inclusive date"`
	ScheduledBefore string `json:"scheduled_before,omitempty" jsonschema:"exclusive date"`
	DeadlineAfter   string `json:"deadline_after,omitempty" jsonschema:"inclusive date"`
	DeadlineBefore  string `json:"deadline_before,omitempty" jsonschema:"exclusive date"`
	CreatedAfter    string `json:"created_after,omitempty" jsonschema:"inclusive date"`
	CreatedBefore   string `json:"created_before,omitempty" jsonschema:"exclusive date"`
	ClosedAfter     string `json:"closed_after,omitempty" jsonschema:"inclusive date completed or cancelled"`
	ClosedBefore    string `json:"closed_before,omitempty" jsonschema:"exclusive date completed or cancelled"`
	HasNotes        bool   `json:"has_notes,omitempty"`
	HasChecklist    bool   `json:"has_checklist,omitempty"`
	HasTags         bool   `json:"has_tags,omitempty"`
	HasDeadline     bool   `json:"has_deadline,omitempty"`
	NoArea          bool   `json:"no_area,omitempty"`
	NoProject       bool   `json:"no_project,omitempty"`
	NoTags          bool   `json:"no_tags,omitempty"`
	Repeating       bool   `json:"repeating,omitempty" jsonschema:"only repeating to-do templates"`
	Overdue         bool   `json:"overdue,omitempty"`
	DueSoon         bool   `json:"due_soon,omitempty" jsonschema:"due today or in the next seven days"`
	IncludeTrashed  bool   `json:"include_trashed,omitempty"`
	Count           bool   `json:"count,omitempty" jsonschema:"return only the number of matches"`
}

type mcpProjectsInput struct {
	Filter string `json:"filter,omitempty" jsonschema:"which projects to show (default active); open also includes someday"`
	Area   string `json:"area,omitempty" jsonschema:"area UUID or exact title"`
}

type mcpLogbookInput struct {
	Limit        *int   `json:"limit,omitempty" jsonschema:"maximum rows (default 20, 0 for all)"`
	ClosedAfter  string `json:"closed_after,omitempty" jsonschema:"inclusive date"`
	ClosedBefore string `json:"closed_before,omitempty" jsonschema:"exclusive date"`
	GroupBy      string `json:"group_by,omitempty" jsonschema:"return counts by year or area instead of rows"`
}

var (
	taskFilters    = []any{"inbox", "today", "anytime", "evening", "someday", "repeating", "completed", "cancelled", "trash", "all", "any-status"}
	projectFilters = []any{"active", "open", "someday", "logged", "completed", "cancelled", "trash", "all"}
)

func addMCPReadTools(s *mcp.Server, r *mcpRunner) {
	addCLITool(s, r, toolRead, "get_summary", "Get an overview of Things: areas, projects, tags, inbox, today, and counts.", nil,
		func(mcpNoInput) (cliCall, error) { return cliCall{args: []string{"summary"}}, nil })

	addCLITool(s, r, toolRead, "list_tasks", "List to-dos in a Things list, project, area, or tag.", enums{"filter": taskFilters},
		func(in mcpListTasksInput) (cliCall, error) {
			a := cliArgs{"list"}
			a.str("filter", in.Filter)
			a.str("project", in.Project)
			a.str("area", in.Area)
			a.str("tag", in.Tag)
			return cliCall{args: a}, nil
		})

	addCLITool(s, r, toolRead, "query_items", "Search items by regular expression, status, dates, and other filters. Filters combine with AND.",
		enums{
			"field":       {"title", "notes", "all"},
			"type":        {"task", "project", "heading", "area", "tag", "checklist", "all"},
			"status":      {"open", "completed", "cancelled", "any"},
			"destination": {"inbox", "today", "evening", "someday", "any"},
		},
		func(in mcpQueryInput) (cliCall, error) {
			a := cliArgs{"query"}
			a.str("field", in.Field)
			a.str("type", in.Type)
			a.str("status", in.Status)
			a.str("destination", in.Destination)
			a.str("area", in.Area)
			a.str("project", in.Project)
			a.str("tag", in.Tag)
			a.str("scheduled-after", in.ScheduledAfter)
			a.str("scheduled-before", in.ScheduledBefore)
			a.str("deadline-after", in.DeadlineAfter)
			a.str("deadline-before", in.DeadlineBefore)
			a.str("created-after", in.CreatedAfter)
			a.str("created-before", in.CreatedBefore)
			a.str("closed-after", in.ClosedAfter)
			a.str("closed-before", in.ClosedBefore)
			a.flag("has-notes", in.HasNotes)
			a.flag("has-checklist", in.HasChecklist)
			a.flag("has-tags", in.HasTags)
			a.flag("has-deadline", in.HasDeadline)
			a.flag("no-area", in.NoArea)
			a.flag("no-project", in.NoProject)
			a.flag("no-tags", in.NoTags)
			a.flag("repeating", in.Repeating)
			a.flag("overdue", in.Overdue)
			a.flag("due-soon", in.DueSoon)
			a.flag("include-trashed", in.IncludeTrashed)
			a.flag("count", in.Count)
			if in.Pattern == "" {
				return cliCall{args: a}, nil
			}
			return a.with(in.Pattern), nil
		})

	addCLITool(s, r, toolRead, "get_item", "Get full details of one task, project, or area, including notes and checklist.", nil,
		func(in mcpUUIDInput) (cliCall, error) { return cliArgs{"show"}.with(in.UUID), nil })

	addCLITool(s, r, toolRead, "list_projects", "List projects with their progress.", enums{"filter": projectFilters},
		func(in mcpProjectsInput) (cliCall, error) {
			a := cliArgs{"projects"}
			a.str("filter", in.Filter)
			a.str("area", in.Area)
			return cliCall{args: a}, nil
		})

	addCLITool(s, r, toolRead, "list_areas", "List areas of responsibility.", nil,
		func(mcpNoInput) (cliCall, error) { return cliCall{args: []string{"areas"}}, nil })

	addCLITool(s, r, toolRead, "list_tags", "List tags with the number of to-dos using each one.", nil,
		func(mcpNoInput) (cliCall, error) { return cliCall{args: []string{"tags"}}, nil })

	addCLITool(s, r, toolRead, "list_upcoming", "List scheduled to-dos by date, including the next repeats.", nil,
		func(mcpNoInput) (cliCall, error) { return cliCall{args: []string{"upcoming"}}, nil })

	addCLITool(s, r, toolRead, "list_logbook", "List completed and cancelled to-dos and projects, newest first.", enums{"group_by": {"year", "area"}},
		func(in mcpLogbookInput) (cliCall, error) {
			a := cliArgs{"logbook"}
			if in.Limit != nil {
				a.str("limit", strconv.Itoa(*in.Limit))
			}
			a.str("closed-after", in.ClosedAfter)
			a.str("closed-before", in.ClosedBefore)
			a.str("group-by", in.GroupBy)
			return cliCall{args: a}, nil
		})
}

type mcpCreateItemInput struct {
	Title       string   `json:"title"`
	Type        string   `json:"type,omitempty" jsonschema:"item type (default task)"`
	Notes       string   `json:"notes,omitempty"`
	Destination string   `json:"destination,omitempty" jsonschema:"list to add it to (default inbox)"`
	Evening     bool     `json:"evening,omitempty" jsonschema:"show under This Evening; use with destination today"`
	Area        string   `json:"area,omitempty" jsonschema:"full area UUID"`
	Project     string   `json:"project,omitempty" jsonschema:"full project UUID"`
	Heading     string   `json:"heading,omitempty" jsonschema:"full heading UUID"`
	Scheduled   string   `json:"scheduled,omitempty" jsonschema:"start date"`
	Deadline    string   `json:"deadline,omitempty" jsonschema:"due date"`
	Tags        []string `json:"tags,omitempty" jsonschema:"full tag UUIDs"`
	Checklist   []string `json:"checklist,omitempty" jsonschema:"checklist item titles; add titles that contain commas with add_checklist_item"`
}

type mcpCreateAreaInput struct {
	Title string `json:"title"`
}

type mcpCreateTagInput struct {
	Title    string `json:"title"`
	Shortcut string `json:"shortcut,omitempty" jsonschema:"single-character keyboard shortcut"`
}

type mcpEditItemInput struct {
	UUID      string  `json:"uuid" jsonschema:"task or project UUID"`
	Title     *string `json:"title,omitempty"`
	Notes     *string `json:"notes,omitempty" jsonschema:"replaces the existing notes"`
	Scheduled *string `json:"scheduled,omitempty" jsonschema:"start date"`
	Deadline  *string `json:"deadline,omitempty" jsonschema:"due date"`
	Evening   *bool   `json:"evening,omitempty" jsonschema:"move to or from This Evening"`
}

type mcpMoveItemInput struct {
	UUID        string  `json:"uuid" jsonschema:"task or project UUID"`
	Area        *string `json:"area,omitempty" jsonschema:"area UUID"`
	Project     *string `json:"project,omitempty" jsonschema:"project UUID"`
	Heading     *string `json:"heading,omitempty" jsonschema:"heading UUID"`
	Destination string  `json:"destination,omitempty" jsonschema:"list to move it to"`
}

type mcpSetStatusInput struct {
	UUIDs  []string `json:"uuids" jsonschema:"task or project UUIDs"`
	Status string   `json:"status"`

	OpenTodos string `json:"open_todos,omitempty" jsonschema:"required to complete or cancel a project that has open to-dos: what to do with them"`
}

type mcpBatchInput struct {
	Operations []batchOp `json:"operations" jsonschema:"operations to apply together"`
	DryRun     bool      `json:"dry_run,omitempty" jsonschema:"validate and preview without changing anything"`
}

type mcpRepeatInput struct {
	UUID     string `json:"uuid" jsonschema:"task UUID"`
	Every    string `json:"every" jsonschema:"number and unit, such as 1 daily, 2 weekly, 1 monthly, or 1 yearly"`
	Type     string `json:"type,omitempty" jsonschema:"repeat on a fixed schedule or after completion (default fixed)"`
	Days     string `json:"days,omitempty" jsonschema:"comma-separated weekdays for weekly repeats, such as mon,wed,fri"`
	EndDate  string `json:"end_date,omitempty" jsonschema:"last date to repeat"`
	EndCount int    `json:"end_count,omitempty" jsonschema:"maximum number of repetitions"`
}

type mcpReorderInput struct {
	UUID   string `json:"uuid" jsonschema:"task UUID"`
	After  string `json:"after,omitempty" jsonschema:"place after this task UUID"`
	Before string `json:"before,omitempty" jsonschema:"place before this task UUID"`
	Top    bool   `json:"top,omitempty"`
	Bottom bool   `json:"bottom,omitempty"`
	Today  bool   `json:"today,omitempty" jsonschema:"reorder within Today"`
}

type mcpAddChecklistInput struct {
	TaskUUID string `json:"task_uuid"`
	Title    string `json:"title"`
}

type mcpEditChecklistInput struct {
	UUID  string `json:"uuid" jsonschema:"checklist item UUID"`
	Title string `json:"title"`
}

func addMCPWriteTools(s *mcp.Server, r *mcpRunner) {
	addCLITool(s, r, toolAdd, "create_item", "Create a task, project, or heading.",
		enums{"type": {"task", "project", "heading"}, "destination": {"inbox", "today", "anytime", "someday"}},
		func(in mcpCreateItemInput) (cliCall, error) {
			tags, tagErr := joinList("tags", in.Tags)
			checklist, listErr := joinList("checklist", in.Checklist)
			a := cliArgs{"create"}
			a.str("title", in.Title)
			a.str("type", in.Type)
			a.str("note", in.Notes)
			a.str("destination", in.Destination)
			a.flag("evening", in.Evening)
			a.str("area", in.Area)
			a.str("project", in.Project)
			a.str("heading", in.Heading)
			a.str("scheduled", in.Scheduled)
			a.str("deadline", in.Deadline)
			a.str("tags", tags)
			a.str("checklist", checklist)
			return cliCall{args: a}, errors.Join(tagErr, listErr)
		})

	addCLITool(s, r, toolAdd, "create_area", "Create an area of responsibility.", nil,
		func(in mcpCreateAreaInput) (cliCall, error) {
			a := cliArgs{"create-area"}
			a.str("title", in.Title)
			return cliCall{args: a}, nil
		})

	addCLITool(s, r, toolAdd, "create_tag", "Create a tag.", nil,
		func(in mcpCreateTagInput) (cliCall, error) {
			a := cliArgs{"create-tag"}
			a.str("title", in.Title)
			a.str("shortcut", in.Shortcut)
			return cliCall{args: a}, nil
		})

	addCLITool(s, r, toolAdd, "duplicate_item", "Duplicate a to-do, or a project or heading with its open to-dos.", nil,
		func(in mcpUUIDInput) (cliCall, error) { return cliArgs{"duplicate"}.with(in.UUID), nil })

	addCLITool(s, r, toolAdd, "add_checklist_item", "Add a checklist item to a task.", nil,
		func(in mcpAddChecklistInput) (cliCall, error) {
			return cliArgs{"checklist", "add"}.with(in.TaskUUID, in.Title), nil
		})

	addCLITool(s, r, toolChange, "edit_item", "Edit a task or project's title, notes, or dates.", nil,
		func(in mcpEditItemInput) (cliCall, error) {
			a := cliArgs{"edit"}
			a.opt("title", in.Title)
			a.opt("note", in.Notes)
			a.opt("scheduled", in.Scheduled)
			a.opt("deadline", in.Deadline)
			if in.Evening != nil {
				a.str("evening", strconv.FormatBool(*in.Evening))
			}
			return a.with(in.UUID), nil
		})

	addCLITool(s, r, toolChange, "move_item", "Move a task or project to another area, project, heading, or list.",
		enums{"destination": {"inbox", "today", "evening", "anytime", "someday"}},
		func(in mcpMoveItemInput) (cliCall, error) {
			a := cliArgs{"move"}
			a.opt("area", in.Area)
			a.opt("project", in.Project)
			a.opt("heading", in.Heading)
			a.str("destination", in.Destination)
			return a.with(in.UUID), nil
		})

	addCLITool(s, r, toolChange, "set_status", "Complete, cancel, or reopen tasks or projects.",
		enums{"status": {"completed", "cancelled", "open"}, "open_todos": {"complete", "cancel"}},
		func(in mcpSetStatusInput) (cliCall, error) {
			a := cliArgs{map[string]string{"completed": "complete", "cancelled": "cancel", "open": "reopen"}[in.Status]}
			if in.Status != "open" {
				a.str("open-todos", in.OpenTodos)
			}
			return a.with(in.UUIDs...), nil
		})

	addCLITool(s, r, toolChange, "trash_items", "Move tasks or projects to the trash. restore_items undoes this.", nil,
		func(in mcpUUIDsInput) (cliCall, error) { return cliArgs{"trash"}.with(in.UUIDs...), nil })

	addCLITool(s, r, toolChange, "restore_items", "Restore tasks or projects from the trash.", nil,
		func(in mcpUUIDsInput) (cliCall, error) { return cliArgs{"untrash"}.with(in.UUIDs...), nil })

	addCLITool(s, r, toolChange, "batch_update", "Apply many changes in one commit, including adding and removing tags and converting between tasks and projects. If any operation is invalid, nothing changes.",
		enums{
			"operations.op":          {"complete", "reopen", "cancel", "trash", "untrash", "move", "tag", "untag", "edit", "convert"},
			"operations.destination": {"inbox", "today", "anytime", "someday"},
			"operations.to":          {"task", "project"},
			"operations.open_todos":  {"complete", "cancel"},
		},
		func(in mcpBatchInput) (cliCall, error) { return batchCall(in.Operations, in.DryRun) })

	addCLITool(s, r, toolChange, "set_repeat", "Make a to-do repeat. It becomes the first copy, and the Things apps create later ones. Changing or stopping a repeat needs the Things app.", enums{"type": {"fixed", "completion"}},
		func(in mcpRepeatInput) (cliCall, error) {
			a := cliArgs{"repeat"}
			a.str("every", in.Every)
			a.str("type", in.Type)
			a.str("days", in.Days)
			a.str("end-date", in.EndDate)
			if in.EndCount != 0 {
				a.str("end-count", strconv.Itoa(in.EndCount))
			}
			return a.with(in.UUID), nil
		})

	addCLITool(s, r, toolChange, "reorder_item", "Change a task's position within its list. Requires one of after, before, top, or bottom.", nil,
		func(in mcpReorderInput) (cliCall, error) {
			a := cliArgs{"reorder"}
			a.str("after", in.After)
			a.str("before", in.Before)
			a.flag("top", in.Top)
			a.flag("bottom", in.Bottom)
			a.flag("today", in.Today)
			return a.with(in.UUID), nil
		})

	addCLITool(s, r, toolChange, "edit_checklist_item", "Rename a checklist item.", nil,
		func(in mcpEditChecklistInput) (cliCall, error) {
			return cliArgs{"checklist", "edit"}.with(in.UUID, in.Title), nil
		})

	addCLITool(s, r, toolChange, "complete_checklist_item", "Complete a checklist item.", nil,
		func(in mcpUUIDInput) (cliCall, error) { return cliArgs{"checklist", "complete"}.with(in.UUID), nil })

	addCLITool(s, r, toolChange, "remove_checklist_item", "Permanently remove a checklist item.", nil,
		func(in mcpUUIDInput) (cliCall, error) { return cliArgs{"checklist", "remove"}.with(in.UUID), nil })
}
