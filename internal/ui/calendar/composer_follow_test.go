package calendar

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The follow of a form's end gives way as soon as the person acts in it. A
// refusal lays out within one frame headless, so the hooks are tried on a
// container that is made to follow.
func TestTheFollowOfTheEndGivesWayToTheWheelAClickAndAKey(t *testing.T) {
	for name, act := range map[string]func(tt *ui.Tester){
		"wheel": func(tt *ui.Tester) { tt.Scroll(ui.Point{X: 100, Y: 100}, 0, -20) },
		"click": func(tt *ui.Tester) { tt.ClickAt(ui.Point{X: 100, Y: 100}) },
		"key":   func(tt *ui.Tester) { tt.Key(0, ui.KeyTab) },
	} {
		t.Run(name, func(t *testing.T) {
			follow := &endFollow{scroll: ui.NewScrollState()}
			tt := ui.NewTester(func() {
				follow.yieldTo(ui.ScrollView().TrackScroll(follow.scroll)).Children(func() {
					for i := range 30 {
						ui.Button(fmt.Sprintf("Row %d", i)).Key(fmt.Sprintf("row-%d", i))
					}
				})
			}, 300, 200)
			defer tt.Close()
			tt.Key(0, ui.KeyTab) // the focus goes into the form
			follow.on = true
			act(tt)
			if follow.on {
				t.Error("the form still follows its end after the person acted in it")
			}
		})
	}
}
