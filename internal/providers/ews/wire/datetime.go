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

// NewDateTime wraps t.
func NewDateTime(t time.Time) *DateTime { return &DateTime{Time: t} }

// FormatDateTime renders t as whole-second UTC, e.g. 2026-01-02T03:04:05Z.
func FormatDateTime(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(DateTimeLayout)
}

// MarshalText implements encoding.TextMarshaler.
func (d DateTime) MarshalText() ([]byte, error) {
	return []byte(FormatDateTime(d.Time)), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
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

// ErrInvalidDateTime reports an unparseable xs:dateTime or xs:date.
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
