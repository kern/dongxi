package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var (
	flagRepeatFrequency string
	flagRepeatClear     bool
	flagRepeatType      string
	flagRepeatDays      string
	flagRepeatEndDate   string
	flagRepeatEndCount  int
)

// maxRepeatEndCount keeps --end-count within dates that Things can show.
const maxRepeatEndCount = 1000

var repeatCmd = &cobra.Command{
	Use:   "repeat <uuid>",
	Short: "Make a to-do repeat",
	Long: `Make a to-do repeat, as Repeat does in Things.

Things keeps the rule on a hidden template. The to-do becomes the first copy,
dated today or on the first day that matches the rule. If the to-do already has
a later start date, the rule starts there. The Things apps create the later
copies, so one of them has to run.

Frequency format: <number> <unit>
Units: daily, weekly, monthly, yearly

Repeat types:
  fixed       Repeat on a fixed schedule (default)
  completion  Repeat N days/weeks/months/years after completion

Fixed schedules only:
  --days mon,wed,fri      Repeat on specific weekdays (weekly)
  --end-date 2026-12-31   Stop repeating after this date
  --end-count 10          Stop after N dates, counting the first

To change, pause, or stop a repeat, use the Things app.

Examples:
  dongxi repeat <uuid> --every "1 daily"
  dongxi repeat <uuid> --every "2 weekly" --days mon,wed,fri
  dongxi repeat <uuid> --every "1 monthly" --type completion
  dongxi repeat <uuid> --every "1 yearly"
  dongxi repeat <uuid> --every "1 daily" --end-date 2026-12-31
  dongxi repeat <uuid> --every "1 weekly" --end-count 10`,
	Args: cobra.ExactArgs(1),
	RunE: runRepeat,
}

func init() {
	repeatCmd.Flags().StringVar(&flagRepeatFrequency, "every", "", "Repeat frequency (e.g. \"1 daily\", \"2 weekly\", \"1 monthly\", \"1 yearly\")")
	repeatCmd.Flags().BoolVar(&flagRepeatClear, "clear", false, "Not supported: stop a repeat in the Things app")
	repeatCmd.Flags().StringVar(&flagRepeatType, "type", "fixed", "Repeat type: fixed or completion")
	repeatCmd.Flags().StringVar(&flagRepeatDays, "days", "", "Weekdays for weekly repeat (e.g. \"mon,wed,fri\")")
	repeatCmd.Flags().StringVar(&flagRepeatEndDate, "end-date", "", "End date (YYYY-MM-DD)")
	repeatCmd.Flags().IntVar(&flagRepeatEndCount, "end-count", 0, "Maximum number of repetitions")
}

func runRepeat(cmd *cobra.Command, args []string) error {
	if flagRepeatClear {
		return fmt.Errorf("dongxi can't stop a repeat yet; open the to-do in Things and choose Repeat > Stop")
	}
	if flagRepeatFrequency == "" {
		return fmt.Errorf("specify --every")
	}

	s, client, historyKey, err := loadStateForWrite()
	if err != nil {
		return err
	}

	item, err := s.resolveUUID(args[0])
	if err != nil {
		return err
	}
	if err := s.checkRepeatable(item); err != nil {
		return err
	}

	start := utcToday()
	if sr := int64(toFloat(item.fields[dongxi.FieldScheduledDate])); sr > start.Unix() {
		start = time.Unix(sr, 0).UTC()
	}
	schedule, err := newRepeatSchedule(flagRepeatFrequency, start)
	if err != nil {
		return err
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	commit := changeSet{}
	s.makeRepeating(commit, item, schedule, now)

	resp, err := client.Commit(historyKey, histInfo.LatestServerIndex, commit)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	if flagJSON {
		return printJSON(RepeatOutput{
			UUID:        item.uuid,
			Title:       toStr(item.fields[dongxi.FieldTitle]),
			Action:      "set repeat: " + flagRepeatFrequency,
			ServerIndex: resp.ServerHeadIndex,
		})
	}

	fmt.Printf("  %s: repeats every %s, starting %s\n", item.title(), flagRepeatFrequency, schedule.first.Format("2006-01-02"))
	fmt.Printf("Server index: %d\n", resp.ServerHeadIndex)
	return nil
}

// checkRepeatable allows only the open to-dos that Things can make repeat, less
// the cases where the apps' own changes have not been seen.
func (s *thingsState) checkRepeatable(item *replayedItem) error {
	title := item.title()
	project := s.byUUID[s.parentProjectID(item)]
	switch {
	case item.isRepeatTemplate(), firstString(item.fields[dongxi.FieldRepeatTemplateIDs]) != "":
		return fmt.Errorf("%q already repeats; change its rule in Things", title)
	case item.hasType(dongxi.TaskTypeProject):
		return fmt.Errorf("dongxi can't make projects repeat yet; use Things for %q", title)
	case !item.hasType(dongxi.TaskTypeTask):
		return fmt.Errorf("%q is not a to-do", title)
	case toInt(item.fields[dongxi.FieldStatus]) != int(dongxi.TaskStatusOpen):
		return fmt.Errorf("%q is already closed", title)
	case toBool(item.fields[dongxi.FieldTrashed]) || s.isOrphanedByTrashedParent(item):
		return fmt.Errorf("%q is in the Trash", title)
	case project != nil && (project.isRepeatTemplate() || firstString(project.fields[dongxi.FieldRepeatTemplateIDs]) != ""):
		return fmt.Errorf("%q is in a repeating project, so it can't have its own rule", title)
	case taskDeadline(item.fields) > 0:
		return fmt.Errorf("dongxi can't repeat a to-do with a deadline yet; clear the deadline of %q, or use Things", title)
	}
	return nil
}

// repeatSchedule is a new rule with its first two dates. The second date is
// zero for a rule that waits for completion.
type repeatSchedule struct {
	rule        map[string]any
	first, next time.Time
}

// makeRepeating writes the same change as the apps: it creates a template with
// the rule and turns the to-do into the template's first copy.
func (s *thingsState) makeRepeating(changes changeSet, item *replayedItem, schedule repeatSchedule, now float64) {
	first := schedule.first.Unix()

	template := copiedFields(item, now)
	template[dongxi.FieldRepeatRule] = schedule.rule
	template[dongxi.FieldDestination] = int(dongxi.TaskDestinationSomeday)
	template[dongxi.FieldScheduledDate] = nil
	template[dongxi.FieldStartBucket] = 0
	template[dongxi.FieldInstanceCount] = 1
	if schedule.next.IsZero() {
		template[dongxi.FieldTodayIndexRef] = nil
		template[dongxi.FieldInstanceCreatedSrc] = schedule.first.AddDate(0, 0, 1).Unix()
	} else {
		template[dongxi.FieldTodayIndexRef] = schedule.next.Unix()
		template[dongxi.FieldInstanceCreatedSrc] = schedule.next.Unix()
	}
	templateUUID := changes.create(item.entity, template)
	s.copyChecklist(changes, item, templateUUID, now)

	fields := map[string]any{
		dongxi.FieldModificationDate:  now,
		dongxi.FieldRepeatTemplateIDs: []string{templateUUID},
	}
	setStartDate(fields, first)
	changes.modify(item, fields)
}

var weekdayNames = map[string]int{
	"sun": 0, "sunday": 0,
	"mon": 1, "monday": 1,
	"tue": 2, "tuesday": 2,
	"wed": 3, "wednesday": 3,
	"thu": 4, "thursday": 4,
	"fri": 5, "friday": 5,
	"sat": 6, "saturday": 6,
}

// newRepeatSchedule builds a rule from "N unit" and the flags, starting on or
// after the given date.
func newRepeatSchedule(freq string, start time.Time) (repeatSchedule, error) {
	var none repeatSchedule
	parts := strings.Fields(freq)
	if len(parts) != 2 {
		return none, fmt.Errorf("frequency must be \"<number> <unit>\" (e.g. \"1 daily\")")
	}
	amount, err := strconv.Atoi(parts[0])
	if err != nil || amount < 1 || amount > 1000 {
		return none, fmt.Errorf("frequency amount must be a whole number from 1 to 1000")
	}

	var unit int
	var offsets []any
	switch strings.ToLower(parts[1]) {
	case "daily", "day", "days":
		unit = dongxi.FreqUnitDaily
		offsets = []any{map[string]any{dongxi.OffsetDay: 0}}
	case "weekly", "week", "weeks":
		unit = dongxi.FreqUnitWeekly
		offsets = []any{map[string]any{dongxi.OffsetWeekday: int(start.Weekday())}}
	case "monthly", "month", "months":
		unit = dongxi.FreqUnitMonthly
		offsets = []any{map[string]any{dongxi.OffsetDay: start.Day() - 1}}
	case "yearly", "year", "years":
		unit = dongxi.FreqUnitYearly
		offsets = []any{map[string]any{dongxi.OffsetMonth: int(start.Month()) - 1, dongxi.OffsetDay: start.Day() - 1}}
	default:
		return none, fmt.Errorf("unknown unit %q: use daily, weekly, monthly, or yearly", parts[1])
	}

	if flagRepeatDays != "" {
		if unit != dongxi.FreqUnitWeekly {
			return none, fmt.Errorf("--days needs a weekly repeat")
		}
		offsets = nil
		for _, name := range strings.Split(flagRepeatDays, ",") {
			day, ok := weekdayNames[strings.TrimSpace(strings.ToLower(name))]
			if !ok {
				return none, fmt.Errorf("unknown weekday %q: use mon, tue, wed, thu, fri, sat, sun", strings.TrimSpace(name))
			}
			offsets = append(offsets, map[string]any{dongxi.OffsetWeekday: day})
		}
	}

	rule := map[string]any{
		dongxi.RepeatVersion:      4,
		dongxi.RepeatType:         dongxi.RepeatFixedSchedule,
		dongxi.RepeatFreqUnit:     unit,
		dongxi.RepeatFreqAmount:   amount,
		dongxi.RepeatOffset:       offsets,
		dongxi.RepeatAnchor:       int(start.Unix()),
		dongxi.RepeatScheduledRef: int(start.Unix()),
		dongxi.RepeatEndDate:      int(dongxi.RepeatEndNever),
		dongxi.RepeatCount:        0,
		dongxi.RepeatTimeShift:    0,
	}

	switch flagRepeatType {
	case "completion":
		if flagRepeatDays != "" || flagRepeatEndDate != "" || flagRepeatEndCount != 0 {
			return none, fmt.Errorf("--days, --end-date, and --end-count need a fixed schedule")
		}
		rule[dongxi.RepeatType] = dongxi.RepeatAfterCompletion
		rule[dongxi.RepeatOffset] = []any{}
		rule[dongxi.RepeatAnchor] = 0
		return repeatSchedule{rule: rule, first: start}, nil
	case "fixed":
	default:
		return none, fmt.Errorf("unknown repeat type %q: must be fixed or completion", flagRepeatType)
	}

	// Things counts the interval from the first date, which is the next matching
	// day even if the item repeats only every few weeks.
	first := nextCalendarRepeat(rule, start, start, unit, 1)
	rule[dongxi.RepeatAnchor] = int(first.Unix())
	after := func(day time.Time) time.Time {
		return nextCalendarRepeat(rule, first, day.AddDate(0, 0, 1), unit, amount)
	}
	next := after(first)

	end := time.Unix(dongxi.RepeatEndNever, 0).UTC()
	switch {
	case flagRepeatEndDate != "" && flagRepeatEndCount != 0:
		return none, fmt.Errorf("use either --end-date or --end-count")
	case flagRepeatEndDate != "":
		end, err = time.Parse("2006-01-02", flagRepeatEndDate)
		if err != nil {
			return none, fmt.Errorf("parse --end-date %q: %w", flagRepeatEndDate, err)
		}
	case flagRepeatEndCount != 0:
		if flagRepeatEndCount < 2 || flagRepeatEndCount > maxRepeatEndCount {
			return none, fmt.Errorf("--end-count must be from 2 to %d", maxRepeatEndCount)
		}
		// Things offers only an end date, so end on the last of the dates.
		end = first
		for range flagRepeatEndCount - 1 {
			end = after(end)
		}
	}
	if end.Before(next) {
		return none, fmt.Errorf("the repeat ends before its second date, %s", next.Format("2006-01-02"))
	}
	rule[dongxi.RepeatEndDate] = int(end.Unix())
	return repeatSchedule{rule: rule, first: first, next: next}, nil
}
