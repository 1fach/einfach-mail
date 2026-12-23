package wire

import (
	"errors"
	"strings"
	"time"
)

// DateTimeLayout is the outbound EWS timestamp format: whole-second UTC.
const DateTimeLayout = "2006-01-02T15:04:05Z"

// DateTime is an xs:dateTime that encodes as whole-second UTC and decodes
// leniently.
type DateTime struct {
	time.Time
}

func NewDateTime(t time.Time) *DateTime { return &DateTime{Time: t} }

func FormatDateTime(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(DateTimeLayout)
}

func (d DateTime) MarshalText() ([]byte, error) {
	return []byte(FormatDateTime(d.Time)), nil
}

func (d *DateTime) UnmarshalText(text []byte) error {
	t, err := ParseDateTime(string(text))
	if err != nil {
		return err
	}
	d.Time = t
	return nil
}

var dateTimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02Z07:00",
	"2006-01-02",
}

var ErrInvalidDateTime = errors.New("invalid ews date-time")

// ParseDateTime accepts RFC 3339 with Z or numeric offsets and optional
// fractions, zone-less timestamps (read as UTC), and xs:date values.
func ParseDateTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	for _, layout := range dateTimeLayouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t, nil
		}
	}
	return time.Time{}, ErrInvalidDateTime
}
