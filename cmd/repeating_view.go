package cmd

import (
	"sort"
	"time"

	"github.com/kern/dongxi/dongxi"
)

func (s *thingsState) sortRepeating(items []replayedItem, now time.Time) map[string]scheduledTask {
	dates := make(map[string]scheduledTask)
	for _, row := range s.upcomingTasks(now) {
		if row.projected || row.repeating {
			dates[row.uuid] = row
		}
	}
	type rowPosition struct {
		area, project, phase, index int
		date                        float64
	}
	positions := make(map[string]rowPosition, len(items))
	for i := range items {
		item := &items[i]
		p := rowPosition{index: toInt(item.fields[dongxi.FieldIndex])}
		if area := s.areas[s.itemAreaID(item)]; area != nil {
			p.area = toInt(area.fields[dongxi.FieldIndex])
		}
		if project := s.projects[s.parentProjectID(item)]; project != nil {
			p.project = toInt(project.fields[dongxi.FieldIndex])
		}
		if date := dates[item.uuid]; date.projected {
			p.phase = 1
			p.date = date.sortDate
		} else if item.fields[dongxi.FieldRepeatRule] != nil {
			p.phase = 2
			p.index = toInt(item.fields[dongxi.FieldTodayIndex])
		}
		positions[item.uuid] = p
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := positions[items[i].uuid], positions[items[j].uuid]
		switch {
		case a.area != b.area:
			return a.area < b.area
		case a.project != b.project:
			return a.project < b.project
		case a.phase != b.phase:
			return a.phase < b.phase
		case a.date != b.date:
			return a.date < b.date
		case a.index != b.index:
			return a.index < b.index
		default:
			return items[i].uuid < items[j].uuid
		}
	})
	return dates
}
