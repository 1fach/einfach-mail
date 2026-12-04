package wire

import (
	"testing"
	"time"
)

func TestFormatDateTime_WholeSecondUTC(t *testing.T) {
	t.Parallel()
	in := time.Date(2026, 1, 2, 4, 4, 5, 987654321, time.FixedZone("CET", 3600))
	if got := FormatDateTime(in); got != "2026-01-02T03:04:05Z" {
		t.Fatalf("FormatDateTime = %q", got)
	}
	text, err := DateTime{Time: in}.MarshalText()
	if err != nil || string(text) != "2026-01-02T03:04:05Z" {
		t.Fatalf("MarshalText = %q, %v", text, err)
	}
}

func TestParseDateTime(t *testing.T) {
	t.Parallel()
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name, in string
		want     time.Time
	}{
		{name: "zulu", in: "2026-01-02T03:04:05Z", want: want},
		{name: "offset", in: "2026-01-02T05:04:05+02:00", want: want},
		{name: "fraction", in: "2026-01-02T03:04:05.1234567Z", want: want.Add(123456700)},
		{name: "no zone is utc", in: "2026-01-02T03:04:05", want: want},
		{name: "date with zulu", in: "2026-01-02Z", want: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
		{name: "plain date", in: " 2026-01-02 ", want: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseDateTime(tt.in)
			if err != nil || !got.Equal(tt.want) {
				t.Fatalf("ParseDateTime(%q) = %v, %v; want %v", tt.in, got, err, tt.want)
			}
		})
	}
	if _, err := ParseDateTime("yesterday"); err == nil {
		t.Fatal("garbage must fail")
	}
}
