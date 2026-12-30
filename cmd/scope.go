package cmd

import (
	"database/sql/driver"
	"regexp"
	"strings"
	"sync"

	"github.com/kern/dongxi/dongxi"
	"modernc.org/sqlite"
)

// scope says which part of the state a command needs. The zero value loads
// everything.
//
// Row filters only save time. They may select too many items but never too few,
// because the commands still apply their own rules to every loaded item.
type scope struct {
	partial    bool        // Load only kindActive and the rows below.
	rows       []rowFilter // Items that match any of these are loaded too.
	groups     todoGrouping
	checklists bool // Also find out which to-dos have a checklist.
	write      bool // Lock out other changes, and sync first.
}

// active is everything a view of open items can refer to, plus the given rows.
func active(rows ...rowFilter) scope {
	return scope{partial: true, rows: rows}
}

// rowFilter is an SQL condition on the items table.
type rowFilter struct {
	where string
	args  []any
}

// and narrows the filter.
func (f rowFilter) and(where string, args ...any) rowFilter {
	return rowFilter{f.where + " and (" + where + ")", append(append([]any{}, f.args...), args...)}
}

var (
	closedTodos    = rowFilter{where: "kind >= 3"} // Closed or trashed.
	checklistItems = rowFilter{where: "kind in (1, 2)"}
	checklistOwner = rowFilter{where: "uuid in (select task from items where task <> '')"}
	trashedTodos   = rowFilter{where: "kind >= 3 and trashed = 1"}
	taggedTodos    = rowFilter{where: "tagged = 1"}
)

// withUUID matches items whose UUID starts with prefix, and their checklists.
func withUUID(prefix string) rowFilter {
	end := prefix + "\U0010FFFF"
	return rowFilter{"uuid >= ? and uuid < ? or task >= ? and task < ?", []any{prefix, end, prefix, end}}
}

// containing matches items with text in the title or notes, ignoring case, and
// the to-dos of matching checklist items.
func containing(text string) rowFilter {
	const found = "select uuid from texts where instr(folded, ?) > 0"
	text = strings.ToLower(text)
	return rowFilter{"uuid in (" + found + ") or uuid in (select task from items where task <> '' and uuid in (" + found + "))",
		[]any{text, text}}
}

const (
	// notOrphaned leaves out to-dos of trashed projects.
	notOrphaned = `project not in (select uuid from items where kind = 0 and trashed = 1)
		and heading not in (select uuid from items where kind = 0 and project in
			(select uuid from items where kind = 0 and trashed = 1))`

	// Logged projects represent their child to-dos in the top-level Logbook.
	notInLoggedProject = `project not in (select uuid from items where kind = 0 and type = 1 and status in (2, 3))
		and heading not in (select uuid from items where kind = 0 and type = 2 and project in
			(select uuid from items where kind = 0 and type = 1 and status in (2, 3)))`

	namedProjects = "select uuid from items where kind = 0 and type = 1 and names(?, uuid, fields ->> '$.tt')"
	namedAreas    = "select uuid from items where kind = 0 and entity = 'Area3' and names(?, uuid, fields ->> '$.tt')"

	// namedTags also selects the tags nested under a match.
	namedTags = `with recursive tag(id) as (
			select uuid from items where kind = 0 and entity = 'Tag4' and names(?, uuid, fields ->> '$.tt')
			union select uuid from items join tag on fields ->> '$.pn[0]' = tag.id where kind = 0 and entity = 'Tag4'
		) select id from tag`
	hasTag = "exists (select 1 from json_each(fields, '$.tg') where value in (" + namedTags + "))"
)

// inProjects matches to-dos in the selected projects, also under a heading.
func (f rowFilter) inProjects(projects string, args ...any) rowFilter {
	return f.and("project in ("+projects+") or heading in (select uuid from items where kind = 0 and project in ("+projects+"))",
		append(append([]any{}, args...), args...)...)
}

// inParents narrows to-dos to a project, an area, and a tag, each given by UUID
// prefix or title. An empty value matches everything.
func (f rowFilter) inParents(project, area, tag string) rowFilter {
	if project != "" {
		f = f.inProjects(namedProjects, project)
	}
	if area != "" {
		in := rowFilter{where: "1"}.inProjects("select uuid from items where kind = 0 and type = 1 and area in ("+namedAreas+")", area)
		f = f.and("area in ("+namedAreas+") or "+in.where, append([]any{area}, in.args...)...)
	}
	if tag != "" {
		// Tags are inherited from the area and the project, and from its area.
		areas := "select uuid from items where kind = 0 and entity = 'Area3' and " + hasTag
		in := rowFilter{where: "1"}.inProjects("select uuid from items where kind = 0 and type = 1 and ("+hasTag+" or area in ("+areas+"))", tag, tag)
		f = f.and("tagged = 1 and "+hasTag+" or area in ("+areas+") or "+in.where, append([]any{tag, tag}, in.args...)...)
	}
	return f
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("names", 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		value, uuid, title := sqlText(args[0]), sqlText(args[1]), sqlText(args[2])
		return strings.HasPrefix(uuid, value) || strings.EqualFold(title, value), nil
	})
	// SQLite calls this for "text regexp pattern".
	var compiled sync.Map
	sqlite.MustRegisterDeterministicScalarFunction("regexp", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		pattern := sqlText(args[0])
		re, ok := compiled.Load(pattern)
		if !ok {
			var err error
			if re, err = regexp.Compile(pattern); err != nil {
				return nil, err
			}
			compiled.Store(pattern, re)
		}
		return re.(*regexp.Regexp).MatchString(sqlText(args[1])), nil
	})
}

func sqlText(v driver.Value) string {
	s, _ := v.(string)
	return s
}

// todoGrouping says how to count the closed and trashed to-dos.
type todoGrouping int

const (
	noGroups todoGrouping = iota
	// byParent is enough for totals, project progress, and repeats.
	byParent
	// byParentAndDate also separates areas and quarter hours, so that a group
	// never spans two days in any time zone.
	byParentAndDate
)

func (g todoGrouping) query() string {
	const parents = "status, trashed, project, heading, template"
	columns, by := parents+", '', 0", parents
	if g == byParentAndDate {
		by = parents + ", area, cast(stopped / 900 as integer)"
		columns = by
	}
	// The order of the columns matches items_by_group.
	return "select " + columns + ", count(*), max(stopped) from items indexed by items_by_group where kind >= 3 group by " + by
}

// todoGroup stands for a number of closed or trashed to-dos.
type todoGroup struct {
	item  replayedItem // Has only the fields that the to-dos share, and the last stop date.
	count int
}

func newTodoGroup(status, trashed, count int, project, heading, template, area string, lastStop float64) todoGroup {
	list := func(uuid string) []any {
		if uuid == "" {
			return []any{}
		}
		return []any{uuid}
	}
	return todoGroup{count: count, item: replayedItem{entity: string(dongxi.EntityTask), fields: map[string]any{
		dongxi.FieldType:              float64(dongxi.TaskTypeTask),
		dongxi.FieldStatus:            float64(status),
		dongxi.FieldTrashed:           trashed == 1,
		dongxi.FieldProjectIDs:        list(project),
		dongxi.FieldHeadingIDs:        list(heading),
		dongxi.FieldRepeatTemplateIDs: list(template),
		dongxi.FieldAreaIDs:           list(area),
		dongxi.FieldStopDate:          lastStop,
	}}}
}

// eachItem calls visit once for every item or group of to-dos. If there are
// groups, they already count every closed or trashed to-do that is loaded.
func (s *thingsState) eachItem(visit func(item *replayedItem, count int)) {
	for i := range s.items {
		if s.groups == nil || kindOf(&s.items[i]) < kindClosedCopy {
			visit(&s.items[i], 1)
		}
	}
	for i := range s.groups {
		visit(&s.groups[i].item, s.groups[i].count)
	}
}
