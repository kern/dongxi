package cmd

import (
	"maps"

	"github.com/kern/dongxi/dongxi"
)

// changeSet collects the changes for one commit.
type changeSet map[string]dongxi.CommitItem

// modify adds fields to an item's changes.
func (c changeSet) modify(item *replayedItem, fields map[string]any) {
	if change, ok := c[item.uuid]; ok {
		maps.Copy(change.P, fields)
		return
	}
	c[item.uuid] = dongxi.CommitItem{T: dongxi.ItemTypeModify, E: dongxi.EntityType(item.entity), P: fields}
}

func (c changeSet) create(entity string, fields map[string]any) string {
	uuid := newUUID()
	c[uuid] = dongxi.CommitItem{T: dongxi.ItemTypeCreate, E: dongxi.EntityType(entity), P: fields}
	return uuid
}

func (c changeSet) remove(item *replayedItem) {
	c[item.uuid] = dongxi.CommitItem{T: dongxi.ItemTypeDelete, E: dongxi.EntityType(item.entity), P: map[string]any{}}
}

// value returns a field as it will be after these changes.
func (c changeSet) value(item *replayedItem, field string) any {
	if v, ok := c[item.uuid].P[field]; ok {
		return v
	}
	return item.fields[field]
}

func (c changeSet) id(item *replayedItem, field string) string {
	v := c.value(item, field)
	if ids, ok := v.([]string); ok && len(ids) > 0 {
		return ids[0]
	}
	return firstString(v)
}

func (c changeSet) isOpen(item *replayedItem) bool {
	return toInt(c.value(item, dongxi.FieldStatus)) == int(dongxi.TaskStatusOpen)
}

func (item *replayedItem) title() string {
	if title := toStr(item.fields[dongxi.FieldTitle]); title != "" {
		return title
	}
	return "(untitled)"
}

func taskTypeName(t dongxi.TaskType) string {
	switch t {
	case dongxi.TaskTypeProject:
		return "project"
	case dongxi.TaskTypeHeading:
		return "heading"
	default:
		return "task"
	}
}

func (item *replayedItem) hasType(t dongxi.TaskType) bool {
	return item.isTaskEntity() && toInt(item.fields[dongxi.FieldType]) == int(t)
}

// contents returns the to-dos and headings in a project, or the to-dos under a
// heading, that are not in the Trash.
func (s *thingsState) contents(changes changeSet, parentUUID string) []*replayedItem {
	var result []*replayedItem
	for i := range s.items {
		item := &s.items[i]
		if !item.isTaskEntity() || toBool(changes.value(item, dongxi.FieldTrashed)) {
			continue
		}
		heading := changes.id(item, dongxi.FieldHeadingIDs)
		project := changes.id(item, dongxi.FieldProjectIDs)
		if h := s.byUUID[heading]; project == "" && h != nil {
			project = changes.id(h, dongxi.FieldProjectIDs)
		}
		if parentUUID == heading || parentUUID == project {
			result = append(result, item)
		}
	}
	return result
}

// newTaskFields returns every field of a new open to-do in the Inbox. Things
// expects all of them when an item is created.
func newTaskFields(now float64) map[string]any {
	return map[string]any{
		dongxi.FieldTitle:              "",
		dongxi.FieldStatus:             int(dongxi.TaskStatusOpen),
		dongxi.FieldDestination:        int(dongxi.TaskDestinationInbox),
		dongxi.FieldType:               int(dongxi.TaskTypeTask),
		dongxi.FieldCreationDate:       now,
		dongxi.FieldModificationDate:   now,
		dongxi.FieldTrashed:            false,
		dongxi.FieldIndex:              dongxi.DefaultIndex,
		dongxi.FieldTodayIndex:         dongxi.DefaultTodayIndex,
		dongxi.FieldStartBucket:        0,
		dongxi.FieldDueOrder:           0,
		dongxi.FieldInstanceCount:      0,
		dongxi.FieldRepeatPaused:       false,
		dongxi.FieldLeavesTombstone:    false,
		dongxi.FieldAreaIDs:            []string{},
		dongxi.FieldProjectIDs:         []string{},
		dongxi.FieldTagIDs:             []string{},
		dongxi.FieldDelegateIDs:        []string{},
		dongxi.FieldHeadingIDs:         []string{},
		dongxi.FieldRepeatTemplateIDs:  []string{},
		dongxi.FieldStopDate:           nil,
		dongxi.FieldDeadline:           nil,
		dongxi.FieldScheduledDate:      nil,
		dongxi.FieldTodayIndexRef:      nil,
		dongxi.FieldReminderTime:       nil,
		dongxi.FieldNote:               dongxi.EmptyNote,
		dongxi.FieldRepeatRule:         nil,
		dongxi.FieldRepeater:           nil,
		dongxi.FieldRepeatMethodDate:   nil,
		dongxi.FieldDueDate:            nil,
		dongxi.FieldLastAlarmInteract:  nil,
		dongxi.FieldInstanceCreatedSrc: nil,
		dongxi.FieldAutoCompRepeatDate: nil,
		dongxi.FieldSyncMeta:           dongxi.SyncMeta,
	}
}

// copiedFields returns the fields for a new open item with the same details as
// item, and without any link to a repeat.
func copiedFields(item *replayedItem, now float64) map[string]any {
	fields := newTaskFields(now)
	for _, field := range []string{
		dongxi.FieldTitle, dongxi.FieldNote, dongxi.FieldType, dongxi.FieldDestination,
		dongxi.FieldIndex, dongxi.FieldTodayIndex, dongxi.FieldStartBucket,
		dongxi.FieldAreaIDs, dongxi.FieldProjectIDs, dongxi.FieldHeadingIDs, dongxi.FieldTagIDs,
		dongxi.FieldScheduledDate, dongxi.FieldTodayIndexRef, dongxi.FieldDeadline, dongxi.FieldReminderTime,
	} {
		if v, ok := item.fields[field]; ok {
			fields[field] = v
		}
	}
	return fields
}

// copyChecklist gives a new to-do an open copy of an item's checklist.
func (s *thingsState) copyChecklist(changes changeSet, item *replayedItem, taskUUID string, now float64) {
	for _, entry := range s.checklistForTask(item.uuid) {
		changes.create(entry.entity, map[string]any{
			dongxi.FieldTitle:            toStr(entry.fields[dongxi.FieldTitle]),
			dongxi.FieldStatus:           int(dongxi.TaskStatusOpen),
			dongxi.FieldTaskIDs:          []string{taskUUID},
			dongxi.FieldCreationDate:     now,
			dongxi.FieldModificationDate: now,
			dongxi.FieldIndex:            toInt(entry.fields[dongxi.FieldIndex]),
			dongxi.FieldStopDate:         nil,
			dongxi.FieldLeavesTombstone:  false,
			dongxi.FieldSyncMeta:         dongxi.SyncMeta,
		})
	}
}
