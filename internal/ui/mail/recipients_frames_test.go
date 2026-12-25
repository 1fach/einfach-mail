package mail

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// frameBudget is the time one frame may take with the longest list open.
const frameBudget = 8 * time.Millisecond

// listed counts the people built, also those the header's scroll hides.
func listed(tt *ui.Tester) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.Contains(info.Name, "@example.test") {
			n++
		}
	}
	return n
}

func median(d []time.Duration) time.Duration {
	slices.Sort(d)
	return d[len(d)/2]
}

func TestAThousandRecipientsKeepFramesUnderTheBudget(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(1000), nil, nil), 1440, 900)
	start := time.Now()
	if err := e.tt.Click("and 997 more"); err != nil {
		t.Fatal(err)
	}
	opening := []time.Duration{time.Since(start)}
	// The list grows by a batch a frame. No frame of it may pass the budget.
	for listed(e.tt) < 1000 {
		begin := time.Now()
		e.tt.Frame()
		opening = append(opening, time.Since(begin))
		if len(opening) > 100 {
			t.Fatalf("the list holds %d names after %d frames", listed(e.tt), len(opening))
		}
	}
	slices.Sort(opening)
	t.Logf("opening the list took %d frames, the slowest %v", len(opening), opening[len(opening)-1])
	if worst := opening[len(opening)-1]; worst > frameBudget && !raceEnabled {
		t.Errorf("a frame of opening the list takes %v, over %v", worst, frameBudget)
	}
	group, ok := e.line("To")
	if !ok {
		t.Fatal("no To line")
	}
	at := ui.Point{X: group.Bounds.X + group.Bounds.W/2, Y: group.Bounds.Y + group.Bounds.H/2}
	var scrolling, idle, typing []time.Duration
	for range 30 {
		begin := time.Now()
		e.tt.Scroll(at, 0, 40)
		e.tt.Frame()
		scrolling = append(scrolling, time.Since(begin))
	}
	for range 30 {
		begin := time.Now()
		e.tt.Frame()
		idle = append(idle, time.Since(begin))
	}
	e.tt.Key(ui.Ctrl, ui.KeyF)
	for _, r := range "quarterly plan" {
		begin := time.Now()
		e.tt.Type(string(r))
		typing = append(typing, time.Since(begin))
	}
	t.Logf("median frame: scrolling %v, idle %v, typing %v", median(scrolling), median(idle), median(typing))
	for name, frames := range map[string][]time.Duration{"scrolling": scrolling, "idle": idle, "typing": typing} {
		if got := median(frames); got > frameBudget && !raceEnabled {
			t.Errorf("a %s frame takes %v with 1000 recipients open, over %v", name, got, frameBudget)
		}
	}
}
