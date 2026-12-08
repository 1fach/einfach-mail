package calendar

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"reflect"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

// recurrenceDocument is the JSON stored with a pending recurring creation.
// Every field is explicit, so decoding can reject anything the domain would not
// write itself.
type recurrenceDocument struct {
	Pattern patternDocument `json:"pattern"`
	Range   rangeDocument   `json:"range"`
}

type patternDocument struct {
	Type           string `json:"type"`
	Interval       int    `json:"interval"`
	DaysOfWeek     []int  `json:"daysOfWeek"`
	FirstDayOfWeek int    `json:"firstDayOfWeek"`
	DayOfMonth     int    `json:"dayOfMonth"`
	Month          int    `json:"month"`
	Index          string `json:"index"`
}

type rangeDocument struct {
	Type        string `json:"type"`
	StartDate   string `json:"startDate"`
	EndDate     string `json:"endDate"`
	Occurrences int    `json:"occurrences"`
	TimeZone    string `json:"timeZone"`
}

const recurrenceDateLayout = "2006-01-02"

func encodeRecurrence(recurrence domaincalendar.Recurrence) (string, error) {
	encoded, err := json.Marshal(documentOfRecurrence(recurrence))
	if err != nil {
		return "", appshared.ErrCacheInvalidData
	}
	return string(encoded), nil
}

func documentOfRecurrence(recurrence domaincalendar.Recurrence) recurrenceDocument {
	pattern, span := recurrence.Pattern(), recurrence.Range()
	document := recurrenceDocument{
		Pattern: patternDocument{
			Type:           string(pattern.Type()),
			Interval:       pattern.Interval(),
			DaysOfWeek:     []int{},
			FirstDayOfWeek: int(pattern.FirstDayOfWeek()),
			DayOfMonth:     pattern.DayOfMonth(),
			Month:          pattern.Month(),
			Index:          string(pattern.Index()),
		},
		Range: rangeDocument{
			Type:      string(span.Type()),
			StartDate: span.StartDate().String(),
			TimeZone:  span.TimeZone(),
		},
	}
	for _, day := range pattern.DaysOfWeek() {
		document.Pattern.DaysOfWeek = append(document.Pattern.DaysOfWeek, int(day))
	}
	if endDate, ok := span.EndDate(); ok {
		document.Range.EndDate = endDate.String()
	}
	if occurrences, ok := span.Occurrences(); ok {
		document.Range.Occurrences = occurrences
	}
	return document
}

// decodeRecurrence rebuilds a recurrence through the domain constructors and
// accepts the document only when encoding the result reproduces it, so unused
// fields, unsorted weekdays, and unknown keys all fail as invalid cache data.
func decodeRecurrence(encoded string) (domaincalendar.Recurrence, error) {
	var document recurrenceDocument
	decoder := json.NewDecoder(bytes.NewReader([]byte(encoded)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil || decoder.More() {
		return domaincalendar.Recurrence{}, appshared.ErrCacheInvalidData
	}
	pattern, err := document.Pattern.decode()
	if err != nil {
		return domaincalendar.Recurrence{}, err
	}
	span, err := document.Range.decode()
	if err != nil {
		return domaincalendar.Recurrence{}, err
	}
	recurrence, err := domaincalendar.NewRecurrence(pattern, span)
	if err != nil || !reflect.DeepEqual(documentOfRecurrence(recurrence), document) {
		return domaincalendar.Recurrence{}, appshared.ErrCacheInvalidData
	}
	return recurrence, nil
}

func (d patternDocument) decode() (domaincalendar.RecurrencePattern, error) {
	days := make([]time.Weekday, 0, len(d.DaysOfWeek))
	for _, day := range d.DaysOfWeek {
		days = append(days, time.Weekday(day))
	}
	index := domaincalendar.RecurrenceWeekIndex(d.Index)
	var (
		pattern domaincalendar.RecurrencePattern
		err     error
	)
	switch domaincalendar.RecurrencePatternType(d.Type) {
	case domaincalendar.RecurrenceDaily:
		pattern, err = domaincalendar.NewDailyRecurrencePattern(d.Interval)
	case domaincalendar.RecurrenceWeekly:
		pattern, err = domaincalendar.NewWeeklyRecurrencePattern(d.Interval, days, time.Weekday(d.FirstDayOfWeek))
	case domaincalendar.RecurrenceAbsoluteMonthly:
		pattern, err = domaincalendar.NewAbsoluteMonthlyRecurrencePattern(d.Interval, d.DayOfMonth)
	case domaincalendar.RecurrenceRelativeMonthly:
		pattern, err = domaincalendar.NewRelativeMonthlyRecurrencePattern(d.Interval, index, days)
	case domaincalendar.RecurrenceAbsoluteYearly:
		pattern, err = domaincalendar.NewAbsoluteYearlyRecurrencePattern(d.Interval, d.Month, d.DayOfMonth)
	case domaincalendar.RecurrenceRelativeYearly:
		pattern, err = domaincalendar.NewRelativeYearlyRecurrencePattern(d.Interval, d.Month, index, days)
	default:
		err = appshared.ErrCacheInvalidData
	}
	if err != nil {
		return domaincalendar.RecurrencePattern{}, appshared.ErrCacheInvalidData
	}
	return pattern, nil
}

func (d rangeDocument) decode() (domaincalendar.RecurrenceRange, error) {
	startDate, err := parseRecurrenceDate(d.StartDate)
	if err != nil {
		return domaincalendar.RecurrenceRange{}, err
	}
	var span domaincalendar.RecurrenceRange
	switch domaincalendar.RecurrenceRangeType(d.Type) {
	case domaincalendar.RecurrenceRangeNoEnd:
		span, err = domaincalendar.NewNoEndRecurrenceRange(startDate, d.TimeZone)
	case domaincalendar.RecurrenceRangeEndDate:
		var endDate domaincalendar.Date
		if endDate, err = parseRecurrenceDate(d.EndDate); err == nil {
			span, err = domaincalendar.NewEndDateRecurrenceRange(startDate, endDate, d.TimeZone)
		}
	case domaincalendar.RecurrenceRangeNumbered:
		span, err = domaincalendar.NewNumberedRecurrenceRange(startDate, d.Occurrences, d.TimeZone)
	default:
		err = appshared.ErrCacheInvalidData
	}
	if err != nil {
		return domaincalendar.RecurrenceRange{}, appshared.ErrCacheInvalidData
	}
	return span, nil
}

func parseRecurrenceDate(value string) (domaincalendar.Date, error) {
	parsed, err := time.Parse(recurrenceDateLayout, value)
	if err != nil {
		return domaincalendar.Date{}, appshared.ErrCacheInvalidData
	}
	return domaincalendar.DateOf(parsed), nil
}

// draftRecurrenceColumn is the recurrence_json value of a draft: NULL for a one-off event.
func draftRecurrenceColumn(draft domaincalendar.EventDraft) (sql.NullString, error) {
	recurrence, ok := draft.Recurrence().Get()
	if !ok {
		return sql.NullString{}, nil
	}
	encoded, err := encodeRecurrence(recurrence)
	return sql.NullString{String: encoded, Valid: true}, err
}
