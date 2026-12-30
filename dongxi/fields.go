package dongxi

import "hash/crc32"

// Things Cloud API field key reference.
//
// All items in the history use short two-to-four character keys for fields.
// This file documents every known field and provides named constants.
//
// Entity types:
//   Task6            - Tasks, projects, and headings
//   ChecklistItem3   - Checklist items within tasks
//   Area3            - Areas of responsibility
//   Tag4             - Tags
//
// Operation types (the "t" field on each history entry):
//   0 = Create   - Creates a new item with all fields in "p"
//   1 = Modify   - Updates specific fields in "p" (merge semantics)
//   2 = Delete   - Removes the item entirely

// Commit structure keys (top-level keys on each history entry).
const (
	CommitKeyType    = "t" // int: operation type (0=create, 1=modify, 2=delete)
	CommitKeyEntity  = "e" // string: entity type (Task6, Area3, etc.)
	CommitKeyPayload = "p" // map: field payload
)

// FieldDeletedID is the ID of the deleted item on a Tombstone2.
const FieldDeletedID = "dloid"

// Field keys for Task6 entities.
const (
	FieldTitle              = "tt"   // string: task title
	FieldStatus             = "ss"   // int: 0=open, 2=cancelled, 3=completed
	FieldDestination        = "st"   // int: 0=inbox, 1=anytime/today, 2=someday
	FieldType               = "tp"   // int: 0=task, 1=project, 2=heading
	FieldCreationDate       = "cd"   // float64: unix timestamp of creation
	FieldModificationDate   = "md"   // float64: unix timestamp of last modification (nil for new inbox tasks)
	FieldTrashed            = "tr"   // bool: whether the item is in the trash
	FieldIndex              = "ix"   // int: ordering index within its list (lower = higher in list)
	FieldTodayIndex         = "ti"   // int: ordering index within Today view
	FieldStopDate           = "sp"   // float64: unix timestamp when completed/cancelled (nil if open)
	FieldScheduledDate      = "sr"   // int64: unix timestamp of scheduled date (UTC midnight)
	FieldDeadline           = "dd"   // int64: unix timestamp of deadline date (UTC midnight)
	FieldNote               = "nt"   // map: note object {"_t":"tx", "ch":<crc32>, "v":"<text>", "t":1}
	FieldAreaIDs            = "ar"   // []string: area UUID(s) this item belongs to
	FieldProjectIDs         = "pr"   // []string: project UUID(s) this item belongs to
	FieldTagIDs             = "tg"   // []string: tag UUID(s) applied to this item
	FieldDelegateIDs        = "dl"   // []string: delegate, unused; always empty
	FieldHeadingIDs         = "agr"  // []string: heading UUID this item is under; its project is then on the heading
	FieldRepeatRule         = "rr"   // map: repeat rule (see RepeatRule below), nil if not repeating
	FieldRepeater           = "rp"   // any: newer repeat format; only seen nil
	FieldRepeatMethodDate   = "rmd"  // any: when the rule moved to the newer format
	FieldTodayIndexRef      = "tir"  // int64: date that the today index applies to
	FieldDueDate            = "dds"  // any: when an overdue deadline was dismissed from Today
	FieldLastAlarmInteract  = "lai"  // any: last alarm interaction
	FieldInstanceCreatedSrc = "icsd" // int64: on a repeating template, date from which to create the next copy
	FieldAutoCompRepeatDate = "acrd" // int64: on a template that repeats after completion, last completion date
	FieldSyncMeta           = "xx"   // map: sync metadata, always {"sn":{}, "_t":"oo"}
	FieldStartBucket        = "sb"   // int: 0=Today (morning), 1=This Evening
	FieldDueOrder           = "do"   // int: days between start and deadline in older versions; now 0
	FieldInstanceCount      = "icc"  // int: on a repeating template, copies created so far
	FieldRepeatPaused       = "icp"  // bool: on a repeating template, whether it is paused
	FieldLeavesTombstone    = "lt"   // bool: whether deleting the item leaves a tombstone
	FieldRepeatTemplateIDs  = "rt"   // []string: repeating template that created this to-do
	FieldReminderTime       = "ato"  // int: reminder, in seconds after midnight on the start date
)

// Field keys for ChecklistItem3 entities.
const (
	// FieldTitle is shared (tt)
	// FieldStatus is shared (ss): 0=open, 3=completed
	// FieldStopDate is shared (sp)
	// FieldCreationDate is shared (cd)
	// FieldModificationDate is shared (md)
	// FieldIndex is shared (ix)
	// FieldLeavesTombstone is shared (lt)
	// FieldSyncMeta is shared (xx)
	FieldTaskIDs = "ts" // []string: parent task UUID(s) this checklist item belongs to
)

// Field keys for Area3 entities.
// Uses: FieldTitle (tt), FieldTagIDs (tg), FieldIndex (ix), FieldSyncMeta (xx)
// Areas have no trash state or modification date.

// Field keys for Tag4 entities.
// Uses: FieldTitle (tt), FieldIndex (ix), FieldSyncMeta (xx)
// Also has: "sh" (shortcut key)
const (
	FieldShortcut     = "sh" // string: keyboard shortcut for the tag
	FieldParentTagIDs = "pn" // []string: parent tag UUID
)

// RepeatRule field keys (nested inside FieldRepeatRule).
//
// Example: repeat every 2 weeks on Mondays
//
//	{
//	  "rrv": 4,            // repeat rule version
//	  "tp":  0,            // 0=fixed schedule, 1=after completion
//	  "fu":  256,          // frequency unit: 4=yearly, 8=monthly, 16=daily, 256=weekly
//	  "fa":  2,            // frequency amount (every N units)
//	  "of":  [{"wd": 1}], // offset: wd=weekday (0=Sun..6=Sat), dy=day of month
//	  "ia":  1609459200,   // instance anchor (start date, unix timestamp)
//	  "sr":  1609459200,   // scheduled reference (unix timestamp)
//	  "ed":  64092211200,  // end date (far future = never ends)
//	  "rc":  0,            // repeat count (0 = unlimited)
//	  "ts":  0,            // time shift in days (negative = remind before)
//	}
const (
	RepeatVersion      = "rrv" // int: always 4
	RepeatType         = "tp"  // int: 0=fixed schedule, 1=after completion
	RepeatFreqUnit     = "fu"  // int: 4=yearly, 8=monthly, 16=daily, 256=weekly
	RepeatFreqAmount   = "fa"  // int: every N units
	RepeatOffset       = "of"  // []map: offset array (dy=day of month, wd=weekday)
	RepeatAnchor       = "ia"  // int64: instance anchor timestamp
	RepeatScheduledRef = "sr"  // int64: scheduled reference timestamp
	RepeatEndDate      = "ed"  // int64: end date (64092211200 = never)
	RepeatCount        = "rc"  // int: max repetitions (0 = unlimited)
	RepeatTimeShift    = "ts"  // int: days to shift reminder (negative = before)
)

// Repeat offset keys (nested inside RepeatOffset array elements).
const (
	OffsetDay     = "dy" // int: day of month from zero (0=1st, 22=23rd, -1=last), or 0 for daily
	OffsetWeekday = "wd" // int: day of week (0=Sunday .. 6=Saturday)
	OffsetMonth   = "mo" // int: for yearly rules, month from zero (0=January .. 11=December)
)

// Frequency unit values for RepeatFreqUnit.
const (
	FreqUnitYearly  = 4
	FreqUnitMonthly = 8
	FreqUnitDaily   = 16
	FreqUnitWeekly  = 256
)

// Repeat type values for RepeatType.
const (
	RepeatFixedSchedule   = 0
	RepeatAfterCompletion = 1
)

// Repeat end date sentinel.
const (
	RepeatEndNever int64 = 64092211200 // Far-future sentinel meaning "repeat forever"
)

// Note object keys (nested inside FieldNote).
const (
	NoteKeyType     = "_t" // always "tx"
	NoteKeyChecksum = "ch" // int: CRC-32 (IEEE) of the text in UTF-8
	NoteKeyValue    = "v"  // string: note text content
	NoteKeyVersion  = "t"  // always 1
)

// NewNote constructs a Things note object with the given text.
func NewNote(text string) map[string]any {
	return map[string]any{NoteKeyType: "tx", NoteKeyChecksum: int(crc32.ChecksumIEEE([]byte(text))), NoteKeyValue: text, NoteKeyVersion: 1}
}

// NoteText extracts the text content from a note field value, or "".
func NoteText(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	s, _ := m[NoteKeyValue].(string)
	return s
}

// Default index values for new items.
const (
	DefaultIndex      = -373
	DefaultTodayIndex = -485
)
