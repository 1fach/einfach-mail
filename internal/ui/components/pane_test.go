package components

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type paneApp struct {
	tag, tagStatus, status string
	iconOnly, disabled     bool
	refreshes, composes    int
}

func (a *paneApp) view() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		PaneHeader(PaneHeaderSpec{
			ID:        "header",
			Title:     Fixed("Inbox"),
			Tag:       Fixed(a.tag),
			TagStatus: Fixed(a.tagStatus),
			Status:    Fixed(a.status),
			Actions: func() {
				ui.Button("Refresh").Key("refresh").OnClick(func() {
					a.refreshes++
				})
			},
		})
		PaneAction(PaneActionSpec{
			ID:       "compose",
			Label:    Fixed("New mail"),
			Icon:     testIcon,
			IconOnly: a.iconOnly,
			Disabled: Fixed(a.disabled),
			OnClick:  func() { a.composes++ },
			// The action's glow is not cut at the header's hairline above it.
		}).Style(s.Margin(theme.SpaceL))
		GroupHeader("today", Fixed("Today"))
		ui.Text("Row")
	})
}

func TestPaneHeaderReadsTitleTagStatusAndActions(t *testing.T) {
	app := &paneApp{tag: "Read-only", tagStatus: "Folder is read-only", status: "Updated 5 min ago"}
	tt := newTester(t, app.view, 1000, 400)

	title, ok := tt.AccessByRole(ui.RoleHeading, "Inbox")
	if !ok || title.Level != 2 {
		t.Fatalf("title = %+v found %v, want a level 2 heading", title, ok)
	}
	tag, ok := tt.AccessByRole(ui.RoleStatus, "Folder is read-only")
	if !ok {
		t.Fatalf("the tag is not a named status; texts %q", tt.Texts())
	}
	caption, ok := tt.AccessByRole(ui.RoleStatus, "Updated 5 min ago")
	if !ok {
		t.Fatal("the status caption is not a status")
	}
	refresh := mustAccess(t, tt, "Refresh").Bounds
	if !(title.Bounds.X < tag.Bounds.X && tag.Bounds.X < caption.Bounds.X && caption.Bounds.X < refresh.X) {
		t.Errorf("order wrong: title %v tag %v caption %v action %v",
			title.Bounds.X, tag.Bounds.X, caption.Bounds.X, refresh.X)
	}
	if refresh.X+refresh.W > 1000-theme.SpaceL+1 {
		t.Errorf("the actions overflow the header's end padding: %v", refresh)
	}
	if err := tt.Click("Refresh"); err != nil {
		t.Fatal(err)
	}
	if app.refreshes != 1 {
		t.Errorf("refreshes = %d", app.refreshes)
	}
}

func TestPaneHeaderOptionalPartsAreAbsentWhenEmpty(t *testing.T) {
	app := &paneApp{}
	tt := newTester(t, app.view, 1000, 400)
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleStatus {
			t.Errorf("unexpected status %+v in a header with no tag or status", info)
		}
	}
	if !tt.HasText("Inbox") || !tt.HasText("Refresh") {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestPaneHeaderTruncatesALongStatusInsteadOfPushingActionsOut(t *testing.T) {
	app := &paneApp{tag: "Read-only", status: strings.Repeat("A very long status caption. ", 20)}
	tt := newTester(t, app.view, 640, 400)
	refresh := mustAccess(t, tt, "Refresh").Bounds
	if refresh.X+refresh.W > 640 {
		t.Errorf("the action was pushed out of a 640 px window: %v", refresh)
	}
	header, _ := tt.AccessByRole(ui.RoleHeading, "Inbox")
	if header.Bounds.H > paneHeaderHeight {
		t.Errorf("title wrapped to %v px", header.Bounds.H)
	}
}

func TestPaneHeaderIsOneRowHighAndSeparatedByAHairline(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		app := &paneApp{}
		tt := newTester(t, app.view, 1000, 400, ui.TesterOptions{Dark: dark})
		assertColor(t, "hairline", pixelAt(tt, 500, paneHeaderHeight-1), p.Divider.Over(p.Content))
		assertColor(t, "pane surface", pixelAt(tt, 500, paneHeaderHeight-10), p.Content)
	}
}

func TestPaneActionLabeledAndIconOnly(t *testing.T) {
	tests := []struct {
		name     string
		iconOnly bool
		wantText bool
	}{
		{name: "labeled", iconOnly: false, wantText: true},
		{name: "icon only", iconOnly: true, wantText: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := &paneApp{iconOnly: tc.iconOnly}
			tt := newTester(t, app.view, 300, 400)
			info := mustAccess(t, tt, "New mail")
			if info.Role != ui.RoleButton {
				t.Errorf("role = %v", info.Role)
			}
			if tc.iconOnly && info.Description != "New mail" {
				t.Errorf("icon-only tooltip = %q, want the label", info.Description)
			}
			if !tc.iconOnly && info.Bounds.W < 300-2*theme.SpaceL-1 {
				t.Errorf("a labeled action fills the pane width inside its margin, got %v", info.Bounds.W)
			}
			if err := tt.Click("New mail"); err != nil {
				t.Fatal(err)
			}
			if app.composes != 1 {
				t.Errorf("composes = %d", app.composes)
			}
		})
	}
}

func TestPaneActionDisabledTakesNoInput(t *testing.T) {
	app := &paneApp{disabled: true}
	tt := newTester(t, app.view, 300, 400)
	if !mustAccess(t, tt, "New mail").Disabled {
		t.Error("the action should be disabled")
	}
	_ = tt.Click("New mail")
	if app.composes != 0 {
		t.Errorf("a disabled action ran %d times", app.composes)
	}
}

func TestGroupHeaderLabelsRowsWithoutBecomingAHeading(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		app := &paneApp{}
		tt := newTester(t, app.view, 600, 400, ui.TesterOptions{Dark: dark})
		band, ok := tt.Find("Today")
		if !ok {
			t.Fatalf("band missing, texts %q", tt.Texts())
		}
		if _, isHeading := tt.AccessByRole(ui.RoleHeading, "Today"); isHeading {
			t.Error("a group header band must have no heading role")
		}
		assertColor(t, "bare header, no band fill", pixelAt(tt, 500, band.Y+band.H/2), p.Content)
		row, _ := tt.Find("Row")
		// 4 px of padding under the 12 px text line box, and no fixed height.
		if got := row.Y - (band.Y + band.H); got < 0 || got > theme.SpaceXS+1 {
			t.Errorf("the row starts %v below the header text, want the 4 px bottom padding", got)
		}
		if above := band.Y; above < theme.SpaceM {
			t.Errorf("the header text starts %v from the top, want at least its 12 px top padding", above)
		}
	}
}
