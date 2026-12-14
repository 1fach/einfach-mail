package calendar

import "testing"

func TestHexDigitCoversEveryDigitAndRejectsTheirNeighbors(t *testing.T) {
	t.Parallel()
	valid := "0123456789abcdefABCDEF"
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 10, 11, 12, 13, 14, 15}
	for i := range valid {
		if got, ok := hexDigit(valid[i]); !ok || got != want[i] {
			t.Errorf("hexDigit(%q) = (%d, %t), want (%d, true)", valid[i], got, ok, want[i])
		}
	}
	for _, neighbor := range []byte{'/', ':', '@', 'G', '`', 'g', 0, 0xff} {
		if got, ok := hexDigit(neighbor); ok {
			t.Errorf("hexDigit(%q) = (%d, true), want false", neighbor, got)
		}
	}
}

// TestCalendarColorFromHexSplitsBucketsExactlyAtTheirEdges pins each half-open
// edge: a hue or lightness on the edge belongs to the bucket above it.
func TestCalendarColorFromHexSplitsBucketsExactlyAtTheirEdges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		hex  string
		want CalendarColor
		note string
	}{
		{"#c01800", CalendarColorLightRed, "hue 7.5 is red"},
		{"#c02000", CalendarColorLightBrown, "hue 10 and dark is brown"},
		{"#f02000", CalendarColorLightRed, "hue 10 and light is red"},
		{"#f03c00", CalendarColorLightOrange, "hue 15 is orange"},
		{"#f03a00", CalendarColorLightRed, "hue just under 15 is red"},
		{"#c06000", CalendarColorLightBrown, "hue 30 below the lightness edge is brown"},
		{"#cc6600", CalendarColorLightOrange, "hue 30 on the lightness edge is orange"},
		{"#c09000", CalendarColorLightYellow, "hue 45 and dark is yellow, not brown"},
		{"#f0b400", CalendarColorLightYellow, "hue 45 is yellow"},
		{"#f0b200", CalendarColorLightOrange, "hue just under 45 is orange"},
		{"#c4f000", CalendarColorLightGreen, "hue just over 70 is green"},
		{"#c8ee00", CalendarColorLightYellow, "hue just under 70 is yellow"},
		{"#d8ff15", CalendarColorLightGreen, "hue exactly 70 is green"},
		{"#00f0b4", CalendarColorLightTeal, "hue 165 is teal"},
		{"#00f0b2", CalendarColorLightGreen, "hue just under 165 is green"},
		{"#00a0f0", CalendarColorLightBlue, "hue 200 is blue"},
		{"#009ef0", CalendarColorLightBlue, "hue just over 200 is blue"},
		{"#00a2f0", CalendarColorLightTeal, "hue just under 200 is teal"},
		{"#6400f0", CalendarColorLightPink, "hue 265 is pink"},
		{"#6200f0", CalendarColorLightBlue, "hue just under 265 is blue"},
		{"#f0003c", CalendarColorLightRed, "hue 345 is red"},
		{"#f0003e", CalendarColorLightPink, "hue just under 345 is pink"},
		{"#d9bfbf", CalendarColorLightRed, "a light color with real chroma is not gray"},
		{"#7f8c7f", CalendarColorLightGray, "a muted color is gray"},
		{"#081018", CalendarColorLightGray, "a very dark color is gray"},
		{"#f0f4ff", CalendarColorLightGray, "a very light color is gray"},
	} {
		got, ok := CalendarColorFromHex(tc.hex)
		if !ok || got != tc.want {
			t.Errorf("%s: CalendarColorFromHex(%q) = (%v, %t), want %v", tc.note, tc.hex, got, ok, tc.want)
		}
	}
}
