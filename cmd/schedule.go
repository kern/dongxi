package cmd

import (
	"time"

	"github.com/kern/dongxi/dongxi"
)

// setStartDate schedules an item. As in Things, a future date puts it in
// Upcoming, and today or an earlier date puts it in Today.
func setStartDate(payload map[string]any, date int64) {
	payload[dongxi.FieldScheduledDate] = date
	payload[dongxi.FieldTodayIndexRef] = date
	payload[dongxi.FieldDestination] = int(startDestination(date))
}

func startDestination(date int64) dongxi.TaskDestination {
	now := nowFunc()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Unix()
	if date > today {
		return dongxi.TaskDestinationSomeday
	}
	return dongxi.TaskDestinationAnytime
}

// clearStartDate removes the date and leaves a scheduled item in Anytime.
func clearStartDate(item *replayedItem, payload map[string]any) {
	payload[dongxi.FieldScheduledDate] = nil
	payload[dongxi.FieldTodayIndexRef] = nil
	if toFloat(item.fields[dongxi.FieldScheduledDate]) > 0 {
		payload[dongxi.FieldDestination] = int(dongxi.TaskDestinationAnytime)
	}
}
