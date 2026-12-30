package cmd

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/kern/dongxi/dongxi"
)

const openTodosHelp = "For a project with open to-dos: complete or cancel them too"

// statusRequest asks to complete, cancel, or reopen an item.
type statusRequest struct {
	item      *replayedItem
	status    dongxi.TaskStatus
	openTodos string // What to do with a project's open to-dos: complete or cancel.
	context   string // Starts any error message.
}

// setStatuses changes projects last, so that a request can close a project and
// its to-dos together.
func (s *thingsState) setStatuses(changes changeSet, requests []statusRequest, now float64) error {
	requests = slices.Clone(requests)
	slices.SortStableFunc(requests, func(a, b statusRequest) int {
		return boolToInt(a.item.hasType(dongxi.TaskTypeProject)) - boolToInt(b.item.hasType(dongxi.TaskTypeProject))
	})
	for _, r := range requests {
		if err := s.setStatus(changes, r, now); err != nil {
			return fmt.Errorf("%s%w", r.context, err)
		}
	}
	return nil
}

func (s *thingsState) setStatus(changes changeSet, r statusRequest, now float64) error {
	if r.item.isRepeatTemplate() {
		return fmt.Errorf("%q is the template of a repeating item; change its current copy instead", r.item.title())
	}
	closing := r.status != dongxi.TaskStatusOpen
	if r.item.hasType(dongxi.TaskTypeProject) {
		if closing {
			if err := s.closeContents(changes, r, now); err != nil {
				return err
			}
		} else {
			s.reopenHeadings(changes, r.item, now)
		}
	}
	if closing == changes.isOpen(r.item) {
		if err := s.updateRepeat(changes, r.item, closing); err != nil {
			return err
		}
	}
	changes.modify(r.item, statusFields(r.status, now))
	return nil
}

func statusFields(status dongxi.TaskStatus, now float64) map[string]any {
	fields := map[string]any{
		dongxi.FieldStatus:           int(status),
		dongxi.FieldStopDate:         nil,
		dongxi.FieldModificationDate: now,
	}
	if status != dongxi.TaskStatusOpen {
		fields[dongxi.FieldStopDate] = now
	}
	return fields
}

// closeContents closes a project's open to-dos and headings with it. Things
// asks what to do with open to-dos, so the request has to say.
func (s *thingsState) closeContents(changes changeSet, r statusRequest, now float64) error {
	todoStatus, ok := map[string]dongxi.TaskStatus{
		"":         dongxi.TaskStatusOpen,
		"complete": dongxi.TaskStatusCompleted,
		"cancel":   dongxi.TaskStatusCancelled,
	}[r.openTodos]
	if !ok {
		return fmt.Errorf("unknown choice %q for open to-dos: must be complete or cancel", r.openTodos)
	}

	var todos []*replayedItem
	for _, item := range s.contents(changes, r.item.uuid) {
		switch {
		case item.isRepeatTemplate():
			return fmt.Errorf("project %q contains the repeating to-do %q; close the project in Things", r.item.title(), item.title())
		case !changes.isOpen(item):
		case item.hasType(dongxi.TaskTypeHeading):
			changes.modify(item, statusFields(dongxi.TaskStatusCompleted, now))
		default:
			todos = append(todos, item)
		}
	}
	if len(todos) > 0 && todoStatus == dongxi.TaskStatusOpen {
		return fmt.Errorf("project %q still has %d open to-do(s); choose whether to complete or cancel them (--open-todos, or open_todos in a batch)", r.item.title(), len(todos))
	}
	for _, todo := range todos {
		if err := s.setStatus(changes, statusRequest{item: todo, status: todoStatus}, now); err != nil {
			return err
		}
	}
	return nil
}

// reopenHeadings reopens the headings that were closed together with a project.
// Others were archived earlier and stay closed.
func (s *thingsState) reopenHeadings(changes changeSet, project *replayedItem, now float64) {
	closed := toFloat(project.fields[dongxi.FieldStopDate])
	for _, item := range s.contents(changes, project.uuid) {
		stop := toFloat(item.fields[dongxi.FieldStopDate])
		if item.hasType(dongxi.TaskTypeHeading) && stop > 0 && math.Abs(stop-closed) < 1 {
			changes.modify(item, statusFields(dongxi.TaskStatusOpen, now))
		}
	}
}

func (item *replayedItem) isRepeatTemplate() bool {
	return item.isTaskEntity() && item.fields[dongxi.FieldRepeatRule] != nil
}

// afterCompletionTemplate returns the template of a copy that repeats after
// completion, or nil.
func (s *thingsState) afterCompletionTemplate(item *replayedItem) *replayedItem {
	template := s.byUUID[firstString(item.fields[dongxi.FieldRepeatTemplateIDs])]
	if template == nil || !template.isRepeatTemplate() || toBool(template.fields[dongxi.FieldTrashed]) {
		return nil
	}
	rule, _ := template.fields[dongxi.FieldRepeatRule].(map[string]any)
	if toInt(rule[dongxi.RepeatType]) != dongxi.RepeatAfterCompletion {
		return nil
	}
	return template
}

// updateRepeat schedules the next copy of a to-do that repeats after
// completion. The apps create that copy only if the template has its date, so
// closing a copy without this would end the repeat.
func (s *thingsState) updateRepeat(changes changeSet, item *replayedItem, closing bool) error {
	template := s.afterCompletionTemplate(item)
	if template == nil {
		return nil
	}
	if !closing {
		changes.modify(template, map[string]any{dongxi.FieldAutoCompRepeatDate: nil, dongxi.FieldTodayIndexRef: nil})
		return nil
	}
	rule, _ := template.fields[dongxi.FieldRepeatRule].(map[string]any)
	today := utcToday()
	next := addRepeatInterval(today, toInt(rule[dongxi.RepeatFreqUnit]), toInt(rule[dongxi.RepeatFreqAmount]))
	end := toFloat(rule[dongxi.RepeatEndDate])
	if next.IsZero() || toInt(rule[dongxi.RepeatCount]) > 0 || end > 0 && float64(next.Unix()) > end ||
		toBool(template.fields[dongxi.FieldRepeatPaused]) {
		return fmt.Errorf("dongxi can't tell when %q repeats next; close it in Things so that the repeat stays correct", item.title())
	}
	changes.modify(template, map[string]any{
		dongxi.FieldAutoCompRepeatDate: today.Unix(),
		dongxi.FieldTodayIndexRef:      next.AddDate(0, 0, toInt(rule[dongxi.RepeatTimeShift])).Unix(),
	})
	return nil
}

// checkTrash refuses to trash a copy when only the apps know how its repeat
// goes on.
func (s *thingsState) checkTrash(item *replayedItem) error {
	if s.afterCompletionTemplate(item) != nil && toInt(item.fields[dongxi.FieldStatus]) == int(dongxi.TaskStatusOpen) {
		return fmt.Errorf("%q repeats after completion, and trashing it with dongxi would end the repeat; trash it in Things, or cancel it", item.title())
	}
	return nil
}

// checkSchedulable refuses dates on a repeating template, which has a rule instead.
func (item *replayedItem) checkSchedulable() error {
	if item.isRepeatTemplate() {
		return fmt.Errorf("%q is the template of a repeating item, so its dates come from its rule; change the rule in Things", item.title())
	}
	return nil
}

// utcToday returns today's local date in the form Things stores.
func utcToday() time.Time {
	now := nowFunc()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}
