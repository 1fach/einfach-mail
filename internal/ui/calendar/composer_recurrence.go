package calendar

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	repeatNone    = "Does not repeat"
	repeatDaily   = "Daily"
	repeatWeekly  = "Weekly"
	repeatMonthly = "Monthly"
	repeatYearly  = "Yearly"
)

var repeatChoices = []string{repeatNone, repeatDaily, repeatWeekly, repeatMonthly, repeatYearly}

const (
	repeatByDate    = "On the same date"
	repeatByWeekday = "On the same weekday"
)

var repeatDayModes = []string{repeatByDate, repeatByWeekday}

const (
	endsNever = "Never"
	endsOnDay = "On a date"
	endsAfter = "After a number of times"
)

var repeatEnds = []string{endsNever, endsOnDay, endsAfter}

const defaultRepeatCount = 10

// weekdayAbbreviations are indexed by time.Weekday.
var weekdayAbbreviations = [...]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// repeatForm stays comparable, so a form the person left alone is known.
type repeatForm struct {
	choice   string
	interval float64
	days     [7]bool // indexed by time.Weekday
	firstDay time.Weekday
	monthly  string
	yearly   string
	ends     string
	endDate  time.Time
	count    float64
}

func newRepeatForm(start time.Time, firstDay time.Weekday) repeatForm {
	form := repeatForm{
		choice:   repeatNone,
		interval: 1,
		firstDay: firstDay,
		monthly:  repeatByDate,
		yearly:   repeatByDate,
		ends:     endsNever,
		endDate:  start.AddDate(0, 3, 0),
		count:    defaultRepeatCount,
	}
	form.days[start.Weekday()] = true
	return form
}

// repeatFormOf reports false when the form cannot express the recurrence
// exactly, so it is shown but never rewritten from the form.
func repeatFormOf(
	recurrence domaincalendar.Recurrence,
	start time.Time,
	zone string,
	firstDay time.Weekday,
) (repeatForm, bool) {
	pattern, span := recurrence.Pattern(), recurrence.Range()
	form := newRepeatForm(start, firstDay)
	form.interval = float64(pattern.Interval())
	switch pattern.Type() {
	case domaincalendar.RecurrenceDaily:
		form.choice = repeatDaily
	case domaincalendar.RecurrenceWeekly:
		form.choice, form.firstDay, form.days = repeatWeekly, pattern.FirstDayOfWeek(), [7]bool{}
		for _, day := range pattern.DaysOfWeek() {
			form.days[day] = true
		}
	case domaincalendar.RecurrenceAbsoluteMonthly:
		form.choice = repeatMonthly
	case domaincalendar.RecurrenceRelativeMonthly:
		form.choice, form.monthly = repeatMonthly, repeatByWeekday
	case domaincalendar.RecurrenceAbsoluteYearly:
		form.choice = repeatYearly
	case domaincalendar.RecurrenceRelativeYearly:
		form.choice, form.yearly = repeatYearly, repeatByWeekday
	}
	switch span.Type() {
	case domaincalendar.RecurrenceRangeEndDate:
		end, _ := span.EndDate()
		form.ends = endsOnDay
		form.endDate = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, start.Location())
	case domaincalendar.RecurrenceRangeNumbered:
		count, _ := span.Occurrences()
		form.ends, form.count = endsAfter, float64(count)
	}
	rebuilt, draftErr := form.recurrence(start, zone)
	return form, draftErr == draftOK && rebuilt.Equal(recurrence)
}

func (f repeatForm) repeats() bool { return f.choice != repeatNone }

func (f repeatForm) selectedDays() []time.Weekday {
	var days []time.Weekday
	for day, checked := range f.days {
		if checked {
			days = append(days, time.Weekday(day))
		}
	}
	return days
}

func (f repeatForm) intervalValue() int { return int(math.Round(f.interval)) }

// recurrence fixes the local time in zone. It must only be called for a form
// that repeats.
func (f repeatForm) recurrence(start time.Time, zone string) (domaincalendar.Recurrence, draftError) {
	startDate, err := toDomainDate(components.DateOf(start))
	if err != nil {
		return domaincalendar.Recurrence{}, draftInvalidTime
	}
	pattern, draftErr := f.pattern(start)
	if draftErr != draftOK {
		return domaincalendar.Recurrence{}, draftErr
	}
	span, draftErr := f.span(startDate, zone)
	if draftErr != draftOK {
		return domaincalendar.Recurrence{}, draftErr
	}
	recurrence, err := domaincalendar.NewRecurrence(pattern, span)
	if err != nil {
		return domaincalendar.Recurrence{}, draftRepeatInvalid
	}
	return recurrence, draftOK
}

func (f repeatForm) pattern(start time.Time) (domaincalendar.RecurrencePattern, draftError) {
	interval := f.intervalValue()
	weekday, index := start.Weekday(), weekIndexOf(start)
	var (
		pattern domaincalendar.RecurrencePattern
		err     error
	)
	switch f.choice {
	case repeatDaily:
		pattern, err = domaincalendar.NewDailyRecurrencePattern(interval)
	case repeatWeekly:
		days := f.selectedDays()
		switch {
		case len(days) == 0:
			return domaincalendar.RecurrencePattern{}, draftRepeatNeedsDay
		case !f.days[weekday]:
			return domaincalendar.RecurrencePattern{}, draftRepeatStartNotOnDay
		}
		pattern, err = domaincalendar.NewWeeklyRecurrencePattern(interval, days, f.firstDay)
	case repeatMonthly:
		if f.monthly == repeatByWeekday {
			pattern, err = domaincalendar.NewRelativeMonthlyRecurrencePattern(interval, index, []time.Weekday{weekday})
		} else {
			pattern, err = domaincalendar.NewAbsoluteMonthlyRecurrencePattern(interval, start.Day())
		}
	case repeatYearly:
		if f.yearly == repeatByWeekday {
			pattern, err = domaincalendar.NewRelativeYearlyRecurrencePattern(
				interval, int(start.Month()), index, []time.Weekday{weekday})
		} else {
			pattern, err = domaincalendar.NewAbsoluteYearlyRecurrencePattern(interval, int(start.Month()), start.Day())
		}
	default:
		return domaincalendar.RecurrencePattern{}, draftRepeatInvalid
	}
	if err != nil {
		return domaincalendar.RecurrencePattern{}, draftRepeatInvalid
	}
	return pattern, draftOK
}

func (f repeatForm) span(startDate domaincalendar.Date, zone string) (domaincalendar.RecurrenceRange, draftError) {
	var (
		span domaincalendar.RecurrenceRange
		err  error
	)
	switch f.ends {
	case endsOnDay:
		endDate, dateErr := toDomainDate(components.DateOf(f.endDate))
		if dateErr != nil || endDate.Compare(startDate) < 0 {
			return domaincalendar.RecurrenceRange{}, draftRepeatEndBeforeStart
		}
		span, err = domaincalendar.NewEndDateRecurrenceRange(startDate, endDate, zone)
	case endsAfter:
		span, err = domaincalendar.NewNumberedRecurrenceRange(startDate, int(math.Round(f.count)), zone)
	default:
		span, err = domaincalendar.NewNoEndRecurrenceRange(startDate, zone)
	}
	if err != nil {
		return domaincalendar.RecurrenceRange{}, draftRepeatInvalid
	}
	return span, draftOK
}

// weekIndexOf calls the fifth occurrence the last, as not every month has a
// fifth.
func weekIndexOf(date time.Time) domaincalendar.RecurrenceWeekIndex {
	switch (date.Day() - 1) / 7 {
	case 0:
		return domaincalendar.WeekIndexFirst
	case 1:
		return domaincalendar.WeekIndexSecond
	case 2:
		return domaincalendar.WeekIndexThird
	case 3:
		return domaincalendar.WeekIndexFourth
	default:
		return domaincalendar.WeekIndexLast
	}
}

func (f repeatForm) summary(start time.Time) string {
	if !f.repeats() {
		return ""
	}
	interval := f.intervalValue()
	unit := map[string]string{repeatDaily: "day", repeatWeekly: "week", repeatMonthly: "month", repeatYearly: "year"}[f.choice]
	every := "Every " + unit
	if interval > 1 {
		every = fmt.Sprintf("Every %d %ss", interval, unit)
	}
	weekday := start.Weekday().String()
	var detail string
	switch {
	case f.choice == repeatWeekly:
		names := make([]string, 0, 7)
		for _, day := range f.selectedDays() {
			names = append(names, weekdayAbbreviations[day])
		}
		detail = " on " + strings.Join(names, ", ")
	case f.choice == repeatMonthly && f.monthly == repeatByWeekday:
		detail = fmt.Sprintf(" on the %s %s", weekIndexOf(start), weekday)
	case f.choice == repeatMonthly:
		detail = fmt.Sprintf(" on day %d", start.Day())
	case f.choice == repeatYearly && f.yearly == repeatByWeekday:
		detail = fmt.Sprintf(" on the %s %s of %s", weekIndexOf(start), weekday, start.Month())
	case f.choice == repeatYearly:
		detail = fmt.Sprintf(" on %s %d", start.Month(), start.Day())
	}
	switch f.ends {
	case endsOnDay:
		detail += ", until " + dateLabel(components.DateOf(f.endDate))
	case endsAfter:
		detail += fmt.Sprintf(", %d times", int(math.Round(f.count)))
	}
	return every + detail + "."
}

func (v *View) buildRepeatFields(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteRecurringEvents) {
		return
	}
	form, inputs := &comp.repeat, comp.form()
	ui.Show(v.when(comp.repeatEditable), func() {
		v.composerRow(comp, rowRepeat, "event-repeat-row", "Repeat", func() {
			valueLine("event-repeat-line", func() {
				v.rowFocus.Target(rowRepeat).Bind(quietSelect("event-repeat", "Repeat", inputs.choice, comp.repeatChoices, store(v, inputs.choice, &form.choice)))
			})
		})
		ui.Show(v.when(func() bool { return form.repeats() }), func() { v.buildRepeatRule(comp) })
	})
}

func (v *View) buildRepeatRule(comp *composer) {
	form, inputs := &comp.repeat, comp.form()
	v.composerRow(comp, rowNone, "event-repeat-every-row", "Every", func() {
		valueLine("event-repeat-every", func() {
			quietNumber("event-repeat-interval", "Every", inputs.interval,
				domaincalendar.MinRecurrenceInterval, domaincalendar.MaxRecurrenceInterval, store(v, inputs.interval, &form.interval))
			ui.Text(live(v, func() string { return repeatUnits(form.choice) })).Style(s.FontSize(theme.Label))
		})
	})
	choice := components.Derive(&v.rev, func() string { return form.choice })
	ui.DynamicOn(choice.Get, func(choice string) {
		switch choice {
		case repeatWeekly:
			v.composerRow(comp, rowOn, "event-repeat-days-row", "On", func() {
				ui.Row().Key("event-repeat-days").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.MinHeight(theme.Length(composerRowHeight)), s.Align(s.Center)).Children(func() {
					// The week starts where the calendar's does.
					for i := range weekdayAbbreviations {
						day := (int(v.period.FirstWeekday()) + i) % len(weekdayAbbreviations)
						pill := weekdayPill(weekdayAbbreviations[day], inputs.days[day], store(v, inputs.days[day], &form.days[day]))
						if i == 0 {
							v.rowFocus.Target(rowOn).Bind(pill)
						}
					}
				})
			})
		case repeatMonthly:
			v.buildDayMode(comp, "event-repeat-monthly-mode", inputs.monthly, &form.monthly)
		case repeatYearly:
			v.buildDayMode(comp, "event-repeat-yearly-mode", inputs.yearly, &form.yearly)
		}
	})
	v.composerRow(comp, rowUntil, "event-repeat-until-row", "Until", func() {
		valueLine("event-repeat-until", func() {
			v.rowFocus.Target(rowUntil).Bind(quietSelect("event-repeat-ends", "Until", inputs.ends, func() []string { return repeatEnds }, store(v, inputs.ends, &form.ends)))
			ends := components.Derive(&v.rev, func() string { return form.ends })
			ui.DynamicOn(ends.Get, func(ends string) {
				switch ends {
				case endsOnDay:
					quietDate("event-repeat-end-date", "End date", inputs.endDate, store(v, inputs.endDate, &form.endDate))
				case endsAfter:
					quietNumber("event-repeat-count", "Number of times", inputs.count,
						domaincalendar.MinRecurrenceOccurrences, domaincalendar.MaxRecurrenceOccurrences, store(v, inputs.count, &form.count))
					ui.Text("times").Style(s.FontSize(theme.Label))
				}
			})
		})
		buildFieldNote("event-repeat-summary", live(v, func() string { return form.summary(comp.start) }))
	})
}

// weekdayPill is a day of the week that is on or off.
func weekdayPill(name string, on *ui.Signal[bool], changed func()) ui.Element {
	p := theme.Of()
	return ui.CheckboxBase(on).Key("event-repeat-day-"+strings.ToLower(name)).Label(name).OnChange(changed).
		Style(
			s.Height(theme.Length(composerRowHeight)), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.Center),
			s.FontSize(theme.Label), s.TextColor(p.Text), s.Radius(theme.RadiusXS), s.BorderWidth(1), s.BorderColor(p.HairlineStrong),
			s.Hover(s.Background(p.ListHover)),
			s.Checked(s.Background(p.ListActive), s.BorderColor(p.Primary), s.TextColor(p.TextAccent)),
		).
		Children(func() { ui.Text(name) })
}

func (v *View) buildDayMode(comp *composer, key string, value *ui.Signal[string], field *string) {
	v.composerRow(comp, rowOn, key+"-row", "On", func() {
		valueLine(key+"-line", func() {
			v.rowFocus.Target(rowOn).Bind(quietSelect(key, "On", value, func() []string { return repeatDayModes }, store(v, value, field)))
		})
	})
}

func repeatUnits(choice string) string {
	switch choice {
	case repeatDaily:
		return "days"
	case repeatWeekly:
		return "weeks"
	case repeatMonthly:
		return "months"
	default:
		return "years"
	}
}
