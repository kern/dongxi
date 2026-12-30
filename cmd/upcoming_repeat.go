package cmd

import (
	"time"

	"github.com/kern/dongxi/dongxi"
)

type repeatHistory struct {
	openDate float64
	lastStop float64
	count    int
}

func projectedRepeatDate(rule map[string]any, history repeatHistory, tomorrow time.Time) time.Time {
	amount := toInt(rule[dongxi.RepeatFreqAmount])
	if amount < 1 || amount > 10000 {
		return time.Time{}
	}
	if limit := toInt(rule[dongxi.RepeatCount]); limit > 0 && history.count >= limit {
		return time.Time{}
	}

	unit := toInt(rule[dongxi.RepeatFreqUnit])
	anchor := toFloat(rule[dongxi.RepeatAnchor])

	var occurrence time.Time
	if toInt(rule[dongxi.RepeatType]) == dongxi.RepeatAfterCompletion && history.lastStop > 0 {
		stopped := time.Unix(int64(history.lastStop), 0).In(nowFunc().Location())
		day := time.Date(stopped.Year(), stopped.Month(), stopped.Day(), 0, 0, 0, 0, time.UTC)
		occurrence = addRepeatInterval(day, unit, amount)
	} else if anchor <= 0 {
		return time.Time{}
	} else {
		occurrence = nextCalendarRepeat(rule, time.Unix(int64(anchor), 0).UTC(), tomorrow, unit, amount)
	}
	if occurrence.IsZero() || float64(occurrence.Unix()) > toFloat(rule[dongxi.RepeatEndDate]) && toFloat(rule[dongxi.RepeatEndDate]) > 0 {
		return time.Time{}
	}
	return occurrence
}

// addRepeatInterval returns the next date of an item that repeats after
// completion, or the zero time if the rule is not understood.
func addRepeatInterval(day time.Time, unit, amount int) time.Time {
	if amount < 1 {
		return time.Time{}
	}
	switch unit {
	case dongxi.FreqUnitDaily:
		return day.AddDate(0, 0, amount)
	case dongxi.FreqUnitWeekly:
		return day.AddDate(0, 0, 7*amount)
	case dongxi.FreqUnitYearly:
		amount *= 12
	case dongxi.FreqUnitMonthly:
	default:
		return time.Time{}
	}
	month := time.Date(day.Year(), day.Month()+time.Month(amount), 1, 0, 0, 0, 0, time.UTC)
	return repeatMonthDay(month, day.Day())
}

func nextCalendarRepeat(rule map[string]any, anchor, tomorrow time.Time, unit, amount int) time.Time {
	// The calendar date is the occurrence date plus the start offset.
	first := tomorrow.AddDate(0, 0, -toInt(rule[dongxi.RepeatTimeShift]))
	if first.Before(anchor) {
		first = anchor
	}
	if unit == dongxi.FreqUnitDaily {
		days := int((first.Unix() - anchor.Unix()) / 86400)
		return anchor.AddDate(0, 0, ((days+amount-1)/amount)*amount)
	}

	offsets, _ := rule[dongxi.RepeatOffset].([]any)
	var next time.Time
	for _, raw := range offsets {
		offset, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		var candidate time.Time
		switch unit {
		case dongxi.FreqUnitWeekly:
			week := anchor.AddDate(0, 0, -int(anchor.Weekday()))
			candidate = week.AddDate(0, 0, toInt(offset[dongxi.OffsetWeekday]))
			days := int((first.Unix() - candidate.Unix()) / 86400)
			if days > 0 {
				period := 7 * amount
				candidate = candidate.AddDate(0, 0, ((days+period-1)/period)*period)
			}
		case dongxi.FreqUnitMonthly, dongxi.FreqUnitYearly:
			start, period := anchor.Month(), amount
			if unit == dongxi.FreqUnitYearly {
				start, period = time.Month(toInt(offset[dongxi.OffsetMonth])+1), 12*amount
			}
			months := (first.Year()-anchor.Year())*12 + int(first.Month()-start)
			if months < 0 {
				months = 0
			}
			month := time.Date(anchor.Year(), start+time.Month(months/period*period), 1, 0, 0, 0, 0, time.UTC)
			day := toInt(offset[dongxi.OffsetDay])
			if day >= 0 {
				day++ // Things counts days of the month from zero.
			}
			candidate = repeatMonthDay(month, day)
			if candidate.Before(first) {
				candidate = repeatMonthDay(month.AddDate(0, period, 0), day)
			}
		default:
			continue
		}
		if !candidate.Before(first) && (next.IsZero() || candidate.Before(next)) {
			next = candidate
		}
	}
	return next
}

func repeatMonthDay(month time.Time, day int) time.Time {
	last := month.AddDate(0, 1, -1).Day()
	if day < 0 {
		day = last + day + 1
	}
	if day < 1 {
		day = 1
	}
	if day > last {
		day = last
	}
	return month.AddDate(0, 0, day-1)
}
