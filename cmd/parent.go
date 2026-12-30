package cmd

import "github.com/kern/dongxi/dongxi"

// setParent files an item under one area, project, or heading. Things keeps a
// single parent, so this clears the others. An item under a heading gets its
// project from the heading.
func setParent(payload map[string]any, field, uuid string) {
	for _, f := range []string{dongxi.FieldAreaIDs, dongxi.FieldProjectIDs, dongxi.FieldHeadingIDs} {
		payload[f] = []string{}
	}
	payload[field] = []string{uuid}
}

// clearHeading takes an item out of its heading and keeps it in the project.
func clearHeading(s *thingsState, item *replayedItem, payload map[string]any) {
	payload[dongxi.FieldHeadingIDs] = []string{}
	if _, moved := payload[dongxi.FieldProjectIDs]; moved {
		return
	}
	heading := s.byUUID[firstString(item.fields[dongxi.FieldHeadingIDs])]
	if heading == nil {
		return
	}
	if project := firstString(heading.fields[dongxi.FieldProjectIDs]); project != "" {
		payload[dongxi.FieldProjectIDs] = []string{project}
	}
}

// leaveInbox moves an Inbox item to Anytime when the payload gives it a parent.
// Things never keeps an item with a parent in the Inbox.
func leaveInbox(item *replayedItem, payload map[string]any) {
	if _, chosen := payload[dongxi.FieldDestination]; chosen || toInt(item.fields[dongxi.FieldDestination]) != int(dongxi.TaskDestinationInbox) {
		return
	}
	for _, f := range []string{dongxi.FieldAreaIDs, dongxi.FieldProjectIDs, dongxi.FieldHeadingIDs} {
		if ids, _ := payload[f].([]string); len(ids) > 0 {
			payload[dongxi.FieldDestination] = int(dongxi.TaskDestinationAnytime)
		}
	}
}
