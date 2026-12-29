package cmd

import (
	"testing"
	"time"

	"github.com/kern/dongxi/dongxi"
)

func TestProjectedRepeatDate(t *testing.T) {
	tomorrow := time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		rule    map[string]any
		history repeatHistory
		want    string
	}{
		{
			name: "weekly fixed weekday",
			rule: map[string]any{
				dongxi.RepeatAnchor:     float64(time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC).Unix()),
				dongxi.RepeatFreqUnit:   dongxi.FreqUnitWeekly,
				dongxi.RepeatFreqAmount: 1,
				dongxi.RepeatOffset:     []any{map[string]any{dongxi.OffsetWeekday: int(time.Wednesday)}},
			},
			want: "2026-12-30",
		},
		{
			name: "monthly deadline with advance start",
			rule: map[string]any{
				dongxi.RepeatAnchor:     float64(time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC).Unix()),
				dongxi.RepeatFreqUnit:   dongxi.FreqUnitMonthly,
				dongxi.RepeatFreqAmount: 1,
				dongxi.RepeatOffset:     []any{map[string]any{dongxi.OffsetDay: -1}},
				dongxi.RepeatTimeShift:  -7,
			},
			want: "2027-01-31",
		},
		{
			name: "monthly from completion",
			rule: map[string]any{
				dongxi.RepeatAnchor:     float64(time.Date(2026, time.November, 7, 0, 0, 0, 0, time.UTC).Unix()),
				dongxi.RepeatType:       1,
				dongxi.RepeatFreqUnit:   dongxi.FreqUnitMonthly,
				dongxi.RepeatFreqAmount: 1,
			},
			history: repeatHistory{
				lastStop: float64(time.Date(2026, time.December, 27, 12, 0, 0, 0, nowFunc().Location()).Unix()),
			},
			want: "2027-01-27",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := projectedRepeatDate(tt.rule, tt.history, tomorrow).Format("2006-01-02"); got != tt.want {
				t.Errorf("projected repeat date = %s, want %s", got, tt.want)
			}
		})
	}
}
