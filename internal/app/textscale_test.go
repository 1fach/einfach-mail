package app

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
	"einfach-mail/internal/ui/workspace"
)

// The desktop's text size setting reaches the app as ui.Preferences.TextScale
// (GNOME's text-scaling-factor, Windows's Text size).

var textScales = []float32{1.25, 1.5}

type windowSize struct {
	name          string
	width, height float32
}

var textScaleWindows = []windowSize{
	{"1280x800", 1280, 800},
	{"compact", 640, 720},
}

// rightClickPrefix makes a click of a textScreen a right-click, which opens the
// context menu of the control.
const rightClickPrefix = "right-click "

type textScreen struct {
	name     string
	scenario workspace.PreviewScenario
	dest     workspace.Destination
	clicks   []string
	ready    string
	// layer marks a screen whose last click opens a dialog or popover. It overlaps
	// the text under it by design, so only its own text is checked for overlap.
	layer bool
	// dialog marks a screen the Settings dialog covers from the start. Only the
	// dialog's texts are checked for overlap.
	dialog bool
	// pageReady is the text that shows once the screen under a layer has loaded,
	// when it is not the destination's usual text.
	pageReady string
	// loaded replaces the destination's usual loaded text.
	loaded string
	// footer is a button under the layer's scrolling form. The form's edge cuts a
	// text just above it, and scrolling shows the text whole.
	footer string
	// focused is the field focused once the screen is ready. It opens out of the
	// compact navigation drawer, which must have closed.
	focused string
}

var textScreens = []textScreen{
	{name: "mail-list", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		ready: "Q4 release checklist"},
	{name: "mail-reader", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{"Q4 release checklist"}, ready: "Load HTML"},
	{name: "mail-composer-inline", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{"New mail"}, ready: "New message", layer: true, focused: "To"},
	{name: "calendar-grid", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		ready: "Weekly Team Standup"},
	{name: "calendar-all-day-overflow", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"+3 more"}, ready: "Partner Offsite", layer: true},
	{name: "calendar-agenda", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Agenda"}, ready: "Design Review"},
	{name: "calendar-day", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Day", "Previous day", "Previous day"}, ready: "Design Review"},
	{name: "calendar-work-week", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Work week"}, ready: "Weekly Team Standup"},
	{name: "calendar-month", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Month"}, ready: "Architecture Sync"},
	{name: "calendar-month-overflow", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Month", "+4 more"}, ready: "Quarterly Planning", layer: true, pageReady: "Architecture Sync"},
	{name: "calendar-composer", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"New event"}, ready: "New event", layer: true, footer: "Cancel"},
	{name: "calendar-meeting-details", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Agenda", "Project Kickoff"}, ready: "Casey Lane"},
	{name: "calendar-invitation-details", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Agenda", "Budget Review"}, ready: "Morgan Ellis"},
	{name: "calendar-response-dialog", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationCalendar,
		clicks: []string{"Agenda", "Budget Review", "Accept"}, ready: "Tell organizer", layer: true,
		pageReady: "Budget Review", footer: "Cancel"},
	{name: "accounts", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationSettings,
		ready: "Einfach Mail Preview", dialog: true},
	{name: "account-setup", scenario: workspace.PreviewExchangeForm, dest: workspace.DestinationSettings,
		ready: "Mail server (optional)", dialog: true},
	{name: "account-setup-advanced", scenario: workspace.PreviewExchangeForm, dest: workspace.DestinationSettings,
		clicks: []string{"Advanced"}, ready: "Server URL (optional)", loaded: "Mail server (optional)", dialog: true},
	{name: "appearance", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationSettings,
		clicks: []string{"Appearance"}, ready: "Dark", dialog: true},
	{name: "experimental", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationSettings,
		clicks: []string{"Experimental"}, ready: "Translucent navigation pane", dialog: true},
	{name: "mail-inbox-other", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{"Other"}, ready: "Monthly product newsletter"},
	{name: "mail-reader-more-menu", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{"Q4 release checklist", "More"}, ready: "Mark all as read", layer: true,
		pageReady: "Load HTML"},
	{name: "mail-folder-menu", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{rightClickPrefix + "Inbox"}, ready: "Mark all as read", layer: true,
		pageReady: "Q4 release checklist"},
	{name: "mail-reader-other", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{"Other", "Monthly product newsletter"}, ready: "updates@example.test"},
	{name: "mail-mark-read-confirm", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationMail,
		clicks: []string{rightClickPrefix + "Inbox", "Mark all as read"}, layer: true, pageReady: "Q4 release checklist",
		ready: "All currently unread messages in this folder will be marked as read."},
	{name: "address-book", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationAddressBook,
		ready: "Elena Example"},
	{name: "address-book-detail", scenario: workspace.PreviewFullAccess, dest: workspace.DestinationAddressBook,
		clicks: []string{"Elena Example"}, ready: "elena.alt@example.test"},
	{name: "address-book-unsupported", scenario: workspace.PreviewStandard, dest: workspace.DestinationAddressBook,
		ready: "Contacts aren't available for this account"},
}

var destinationLoaded = map[workspace.Destination]string{
	workspace.DestinationMail:        "Q4 release checklist",
	workspace.DestinationCalendar:    "Weekly Team Standup",
	workspace.DestinationAddressBook: "Elena Example",
	workspace.DestinationSettings:    "Einfach Mail Preview",
}

type textScreenView struct {
	*ui.Tester
	// under are the texts drawn before the dialog or popover opened.
	under  map[string]bool
	rules  map[string]bool
	footer string
	dialog bool
	// nodes is the access tree of a frozen view.
	nodes []ui.AccessInfo
}

// freeze keeps the access tree of a view that the checks only read. Building it
// takes a whole layout pass, and a check reads it once for each text.
func (v *textScreenView) freeze() *textScreenView {
	v.nodes = v.Tester.AccessAll()
	return v
}

func (v *textScreenView) AccessAll() []ui.AccessInfo {
	if v.nodes != nil {
		return v.nodes
	}
	return v.Tester.AccessAll()
}

func openTextScreen(t *testing.T, s textScreen, size windowSize, scale float32) *textScreenView {
	t.Helper()
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           s.scenario,
		InitialDestination: s.dest,
		Now:                testNow,
	}, nil, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)
	tt := newTester(t, ws.Build, size.width, size.height, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: scale},
		Now:         testNow,
	})
	return &textScreenView{Tester: tt, under: driveTextScreen(t, tt, s), rules: ruleLabels(t, s), footer: s.footer, dialog: s.dialog}
}

// ruleLabels returns the labels of the screen's separators, as the calendar's
// current-time line. The tester lists them with the texts, but they are only
// read aloud. A dialog or the compact drawer hides the page from assistive
// technology, so they are read before the layer opens, in a window with no
// drawer.
func ruleLabels(t *testing.T, s textScreen) map[string]bool {
	t.Helper()
	if cached, ok := ruleLabelsByScreen.Load(s.name); ok {
		return cached.(map[string]bool)
	}
	page := s
	if s.layer {
		page.clicks = s.clicks[:len(s.clicks)-1]
		page.ready = cmp.Or(s.pageReady, destinationLoaded[s.dest])
		page.focused = ""
	}
	size := textScaleWindows[0]
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           page.scenario,
		InitialDestination: page.dest,
		Now:                testNow,
	}, nil, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)
	tt := newTester(t, ws.Build, size.width, size.height, ui.TesterOptions{Now: testNow})
	driveTextScreen(t, tt, page)

	rules := map[string]bool{}
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleSeparator {
			rules[a.Name] = true
		}
	}
	cached, _ := ruleLabelsByScreen.LoadOrStore(s.name, rules)
	return cached.(map[string]bool)
}

// ruleLabelsByScreen holds the labels ruleLabels found for each screen. They
// do not depend on the window size or the text scale, and finding them takes a
// workspace of its own. Nothing writes to a stored map.
var ruleLabelsByScreen sync.Map

// driveTextScreen returns, for a screen with a layer, the texts drawn before the
// last click.
func driveTextScreen(t *testing.T, tt *ui.Tester, s textScreen) map[string]bool {
	t.Helper()
	var under map[string]bool
	for i, step := range s.clicks {
		click, secondary := strings.CutPrefix(step, rightClickPrefix)
		// Until the destination has loaded, "not found" means still loading, not
		// that the control is in the drawer. A later click follows one that already
		// changed the page.
		if loaded := cmp.Or(s.loaded, destinationLoaded[s.dest]); i == 0 {
			waitUntil(t, tt, func() bool { return tt.HasText(loaded) }, s.name+" destination loaded: "+loaded)
		}
		// A layer screen's last click acts on a page still loading after the click
		// before it. Wait rather than open the drawer, whose controls would cover
		// the target. ruleLabels stops before the last click, so it does not wait.
		if s.layer && s.pageReady != "" && i > 0 && i == len(s.clicks)-1 {
			waitUntil(t, tt, func() bool { return tt.HasText(s.pageReady) }, s.name+" page ready: "+s.pageReady)
		}
		// The compact layout keeps the navigation actions in the drawer.
		if _, ok := tt.Find(click); !ok && tt.HasText("Open navigation") {
			clickWhenReady(t, tt, "Open navigation")
		}
		waitUntil(t, tt, func() bool { _, ok := tt.Find(click); return ok }, "control "+click)
		if s.layer && i == len(s.clicks)-1 {
			under = map[string]bool{}
			for _, text := range tt.Texts() {
				under[text] = true
			}
		}
		clickRevealing(t, tt, click, secondary)
	}
	waitUntil(t, tt, func() bool { return tt.HasText(s.ready) }, s.name+" ready: "+s.ready)
	if s.focused != "" {
		if _, drawer := tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); drawer {
			t.Errorf("%s: the drawer is still open over the screen", s.name)
		}
		if !tt.Focused(s.focused) {
			t.Errorf("%s: %q does not have the focus", s.name, s.focused)
		}
	}
	return under
}

// clickRevealing scrolls when a large text size pushed the control below the
// window.
func clickRevealing(t *testing.T, tt *ui.Tester, text string, secondary bool) {
	t.Helper()
	for range 8 {
		tt.Frame()
		r, ok := tt.Find(text)
		if !ok {
			break
		}
		click := tt.Click
		if secondary {
			click = tt.RightClick
		}
		err := click(text)
		if err == nil {
			return
		}
		if msg := err.Error(); !strings.Contains(msg, "outside the window") &&
			!strings.Contains(msg, "no visible area") && !strings.Contains(msg, "not the input target") {
			break
		}
		tt.Scroll(ui.Point{X: max(r.X, 0), Y: 500}, 0, 300)
	}
	if secondary {
		if err := tt.RightClick(text); err != nil {
			t.Fatalf("right-click %q: %v", text, err)
		}
		return
	}
	clickWhenReady(t, tt, text)
}

func textHeight(tt *textScreenView, text string) (float32, bool) {
	r, ok := tt.Find(text)
	return r.H, ok && r.H > 0
}

func TestTextScaleEnlargesBodyAndCaptionText(t *testing.T) {
	mail := textScreens[0]
	// One body text and two caption texts.
	texts := []string{"Q4 release checklist", "Please review the pure-Go Linux build checklist before Friday.", "Today"}
	base := openTextScreen(t, mail, textScaleWindows[0], 1)
	for _, scale := range textScales {
		tt := openTextScreen(t, mail, textScaleWindows[0], scale)
		for _, text := range texts {
			want, ok := textHeight(base, text)
			if !ok {
				t.Fatalf("%q is not drawn at the usual size", text)
			}
			got, ok := textHeight(tt, text)
			if !ok {
				t.Fatalf("%q is not drawn at %vx", text, scale)
			}
			if got < want*scale*0.95 {
				t.Errorf("%q is %vpx tall at %vx text, want at least %vpx (%vpx at the usual size)",
					text, got, scale, want*scale*0.95, want)
			}
		}
	}
}

// The sidebar keeps its width so that the content beside it keeps its room.
// The app rail grows with its icons.
func TestTextScaleNavigationWidth(t *testing.T) {
	mail := textScreens[0]
	for _, scale := range append([]float32{1}, textScales...) {
		for _, size := range textScaleWindows {
			tt := openTextScreen(t, mail, size, scale)
			rail, ok := tt.AccessByRole(ui.RoleNavigation, "Destinations")
			if want := components.RailWidth * scale; !ok || rail.Bounds.W != want {
				t.Errorf("rail is %vpx wide in the %s window at %vx text, want %vpx", rail.Bounds.W, size.name, scale, want)
			}
			nav, hasNav := tt.AccessByRole(ui.RoleNavigation, "Navigation")
			if wide := size.width >= components.ExpandedMinWindowWidth; hasNav != wide || (wide && nav.Bounds.W != components.ExpandedPaneWidth) {
				t.Errorf("sidebar is %vpx wide (shown %v) in the %s window at %vx text, want %vpx when the window is wide",
					nav.Bounds.W, hasNav, size.name, scale, components.ExpandedPaneWidth)
			}
		}
	}
}

var monthTitleText = regexp.MustCompile(`^[A-Z][a-z]+ [0-9]{4}$`)

// textStyle is the look of a title in the tree, which the natural box has to
// share: a heavier or larger style is wider in every font.
type textStyle struct {
	semibold bool
	label    bool
}

func naturalBox(t *testing.T, text string, style textStyle, scale float32) ui.Rect {
	t.Helper()
	view := func() {
		installTheme()
		// A row sizes the text to its content, where a column stretches it.
		ui.Row().Children(func() {
			el := ui.Text(text)
			if style.semibold {
				el.Style(mygostyle.FontWeight(mygostyle.Semibold))
			}
			if style.label {
				el.Style(mygostyle.FontSize(theme.Label))
			}
		})
	}
	tt := newTester(t, view, 1000, 200, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
	r, ok := textBox(&textScreenView{Tester: tt}, text)
	if !ok {
		t.Fatalf("%q is not drawn on its own", text)
	}
	return r
}

// requireNotEllipsized treats a single line narrower than the text's natural
// width as cut off with an ellipsis.
func requireNotEllipsized(t *testing.T, tt *textScreenView, text string, style textStyle, scale float32) {
	t.Helper()
	got, ok := textBox(tt, text)
	if !ok {
		t.Fatalf("%q is not drawn", text)
	}
	whole := naturalBox(t, text, style, scale)
	if got.W < whole.W-0.5 && got.H < whole.H*1.5 {
		t.Errorf("%q is cut off at %vx text: one line %vpx wide and %vpx tall, want %vpx wide or wrapped",
			text, scale, got.W, got.H, whole.W)
	}
}

func TestTextScaleCalendarNavigationShowsTheMonthWhole(t *testing.T) {
	grid := textScreens[3]
	for _, scale := range append([]float32{1}, textScales...) {
		t.Run(fmt.Sprintf("%vx", scale), func(t *testing.T) {
			tt := openTextScreen(t, grid, textScaleWindows[0], scale)
			var month string
			for _, text := range tt.Texts() {
				if monthTitleText.MatchString(text) {
					month = text
				}
			}
			if month == "" {
				t.Fatalf("no month title in texts %q", tt.Texts())
			}
			requireNotEllipsized(t, tt, month, textStyle{semibold: true, label: true}, scale)

			for _, text := range tt.Texts() {
				if strings.HasPrefix(text, "Updated") {
					t.Errorf("the sidebar still shows a sync age: %q", text)
				}
			}
		})
	}
}

func TestTextScaleFollowsTheDesktopWhileTheAppRuns(t *testing.T) {
	mail := textScreens[0]
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           mail.scenario,
		InitialDestination: mail.dest,
		Now:                testNow,
	}, nil, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)
	tt := &textScreenView{Tester: newTester(t, ws.Build, 1280, 800, ui.TesterOptions{Now: testNow})}
	driveTextScreen(t, tt.Tester, mail)
	usual, _ := textHeight(tt, "Q4 release checklist")

	tt.SetPreferences(ui.Preferences{TextScale: 1.5})
	large, _ := textHeight(tt, "Q4 release checklist")
	if large < usual*1.5*0.95 {
		t.Errorf("subject is %vpx tall after the desktop moved to 1.5x, want at least %vpx", large, usual*1.5*0.95)
	}

	tt.SetPreferences(ui.Preferences{TextScale: 1})
	back, _ := textHeight(tt, "Q4 release checklist")
	if back != usual {
		t.Errorf("subject is %vpx tall after the desktop moved back to 1x, want %vpx", back, usual)
	}
}

func TestTextScaleKeepsEveryScreenReadable(t *testing.T) {
	for _, s := range textScreens {
		for _, size := range textScaleWindows {
			base := openTextScreen(t, s, size, 1).freeze()
			for _, scale := range textScales {
				t.Run(fmt.Sprintf("%s/%s/%vx", s.name, size.name, scale), func(t *testing.T) {
					tt := openTextScreen(t, s, size, scale).freeze()
					if s.layer && len(tt.layerTexts()) == 0 {
						t.Fatalf("%s drew no text over the screen", s.name)
					}
					checkTextGrew(t, base, tt, size, scale)
					checkNoTextOverlap(t, base, tt)
				})
			}
		}
	}
}

// lineTextMaxHeight is the tallest a single line is at the usual size, a
// subtitle with its line height. Taller boxes are controls, avatars, or groups
// that keep their own size.
const lineTextMaxHeight = 27

// minGrowth is the share of the text's growth a one-line box must show. A
// control's padding makes it grow a little less than the text. A fixed height
// does not grow, and clips.
const minGrowth = 0.6

// ownSize are controls MyGo draws at their own size, with an icon and no text.
var ownSize = map[string]bool{"More": true}

type problemReporter interface {
	Helper()
	Errorf(format string, args ...any)
}

func checkTextGrew(t problemReporter, base, tt *textScreenView, size windowSize, scale float32) {
	t.Helper()
	for _, text := range base.Texts() {
		usual, ok := textBox(base, text)
		if !ok || usual.H > lineTextMaxHeight || ownSize[text] {
			continue
		}
		got, ok := textBox(tt, text)
		// Scrolling, not its box, cuts a text at the window's edge. So it does
		// behind a modal dialog, where the page scrolls to its own choice.
		if !ok || touchesEdge(got, size) || cutAboveFooter(tt, got) || cutByNavigationScroll(tt, got) ||
			cutByDialogScroll(tt, got) || cutByAgendaScroll(tt, got) || cutByAttachmentScroll(tt, got) || behindModal(tt, text) {
			continue
		}
		want := usual.H * (1 + minGrowth*(scale-1))
		if got.H < want {
			t.Errorf("%q is %vpx tall at %vx text, want at least %vpx: %vpx at the usual size", text, got.H, scale, want, usual.H)
		}
	}
}

// checkNoTextOverlap ignores crossings present at the usual size, and boxes
// inside one another, which are labels around their content.
func checkNoTextOverlap(t *testing.T, base, tt *textScreenView) {
	t.Helper()
	crossing := func(tt *textScreenView) map[[2]string]bool {
		found := map[[2]string]bool{}
		texts := tt.layerTexts()
		boxes := map[string]ui.Rect{}
		for _, text := range texts {
			if box, ok := textBox(tt, text); ok {
				boxes[text] = box
			}
		}
		for i, a := range texts {
			ra, ok := boxes[a]
			if !ok {
				continue
			}
			for _, b := range texts[i+1:] {
				rb, ok := boxes[b]
				if !ok || a == b {
					continue
				}
				if overlapArea(ra, rb) > 2 && !contains(ra, rb) && !contains(rb, ra) {
					found[[2]string{a, b}] = true
				}
			}
		}
		return found
	}
	usual := crossing(base)
	for pair := range crossing(tt) {
		if !usual[pair] {
			t.Errorf("%q and %q overlap", pair[0], pair[1])
		}
	}
}

func (v *textScreenView) Texts() []string {
	var texts []string
	for _, text := range v.Tester.Texts() {
		if !v.rules[text] {
			texts = append(texts, text)
		}
	}
	return texts
}

// layerTexts returns the topmost layer's texts. A dialog opened from the compact
// drawer covers the drawer's text by design.
func (v *textScreenView) layerTexts() []string {
	if v.dialog {
		return v.dialogTexts()
	}
	var texts []string
	for _, text := range v.Texts() {
		if !v.under[text] {
			texts = append(texts, text)
		}
	}
	if v.under == nil {
		return v.Texts()
	}
	return texts
}

func (v *textScreenView) dialogTexts() []string {
	dialog, ok := v.AccessByRole(ui.RoleDialog, "Settings")
	if !ok {
		return nil
	}
	// Assistive technology reads only the dialog, so an unlisted text is behind
	// it, even where the dialog's box covers it.
	listed := map[string]bool{}
	for _, node := range v.AccessAll() {
		listed[node.Name] = true
		listed[node.Value] = true
	}
	var texts []string
	for _, text := range v.Texts() {
		if r, ok := textBox(v, text); ok && listed[text] && contains(dialog.Bounds, r) {
			texts = append(texts, text)
		}
	}
	return texts
}

// textBox returns the part of the box that shows, as a scroll container cuts it.
func textBox(tt *textScreenView, text string) (ui.Rect, bool) {
	r, ok := tt.Find(text)
	if !ok || r.W <= 0 || r.H <= 0 {
		return ui.Rect{}, false
	}
	r = visiblePart(tt.AccessAll(), text, r)
	return r, r.W > 0 && r.H > 0
}

// visiblePart cuts box to what assistive technology reads of the text or, for a
// text in a labeled control, of the smallest element around it.
func visiblePart(nodes []ui.AccessInfo, text string, box ui.Rect) ui.Rect {
	var around *ui.AccessInfo
	for i := range nodes {
		node := &nodes[i]
		if !contains(node.UnclippedBounds, box) {
			continue
		}
		if (node.Name == text || node.Value == text) && contains(box, node.UnclippedBounds) {
			return node.Bounds
		}
		if around == nil || area(node.UnclippedBounds) < area(around.UnclippedBounds) {
			around = node
		}
	}
	if around == nil {
		return box
	}
	x, y := max(box.X, around.Bounds.X), max(box.Y, around.Bounds.Y)
	return ui.Rect{
		X: x, Y: y,
		W: max(min(box.X+box.W, around.Bounds.X+around.Bounds.W)-x, 0),
		H: max(min(box.Y+box.H, around.Bounds.Y+around.Bounds.H)-y, 0),
	}
}

func area(r ui.Rect) float32 { return r.W * r.H }

func touchesEdge(r ui.Rect, size windowSize) bool {
	return r.X <= 0 || r.Y <= 0 || r.X+r.W >= size.width || r.Y+r.H >= size.height
}

// cutAboveFooter reports whether the form scrolling above the layer's footer
// cuts the box.
func cutAboveFooter(tt *textScreenView, r ui.Rect) bool {
	if tt.footer == "" {
		return false
	}
	footer, ok := textBox(tt, tt.footer)
	return ok && r.Y+r.H <= footer.Y && footer.Y-(r.Y+r.H) < 2*theme.SpaceL
}

// cutByNavigationScroll reports whether the calendar navigation pane's scroll
// cuts the box.
func cutByNavigationScroll(tt *textScreenView, r ui.Rect) bool {
	const slack = 0.5
	region, ok := textBox(tt, "Calendar navigation")
	return ok &&
		r.X >= region.X-slack && r.X+r.W <= region.X+region.W+slack &&
		r.Y < region.Y+region.H && r.Y+r.H >= region.Y+region.H-slack
}

// cutByAgendaScroll reports whether a calendar pane's scroll cuts the box: the
// agenda's top row, or the last detail lines above the pinned actions.
func cutByAgendaScroll(tt *textScreenView, r ui.Rect) bool {
	const slack = 0.5
	within := func(region ui.Rect) bool {
		return r.X >= region.X-slack && r.X+r.W <= region.X+region.W+slack
	}
	for _, node := range tt.AccessAll() {
		region := node.Bounds
		switch {
		case node.Role == ui.RoleList && strings.HasPrefix(node.Name, "Events this "):
			if within(region) && r.Y <= region.Y+slack && r.Y+r.H > region.Y {
				return true
			}
		case node.Role == ui.RoleRegion && node.Name == "Event details":
			if within(region) && r.Y < region.Y+region.H && r.Y+r.H >= region.Y+region.H-slack {
				return true
			}
		}
	}
	return false
}

// behindModal covers calendar dialogs only. The Settings dialog's screens still
// check the page behind them.
func behindModal(tt *textScreenView, text string) bool {
	if tt.dialog || !tt.under[text] {
		return false
	}
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleDialog {
			return true
		}
	}
	return false
}

// cutByDialogScroll reports whether the Settings dialog pane's scroll cuts the
// box.
func cutByDialogScroll(tt *textScreenView, r ui.Rect) bool {
	const slack = 2
	dialog, ok := tt.AccessByRole(ui.RoleDialog, "Settings")
	return ok && contains(dialog.Bounds, r) && r.Y+r.H >= dialog.Bounds.Y+dialog.Bounds.H-slack
}

// cutByAttachmentScroll reports whether the reader's attachment list, which
// scrolls past a few rows, cuts the box at its bottom edge.
func cutByAttachmentScroll(tt *textScreenView, r ui.Rect) bool {
	const slack = 0.5
	list, ok := tt.AccessByRole(ui.RoleRegion, "Attachments")
	region := list.Bounds
	return ok && r.X >= region.X-slack && r.X+r.W <= region.X+region.W+slack &&
		r.Y < region.Y+region.H && r.Y+r.H >= region.Y+region.H-slack
}

func overlapArea(a, b ui.Rect) float32 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

func contains(outer, inner ui.Rect) bool {
	const slack = 0.5
	return inner.X >= outer.X-slack && inner.Y >= outer.Y-slack &&
		inner.X+inner.W <= outer.X+outer.W+slack && inner.Y+inner.H <= outer.Y+outer.H+slack
}

type recorded struct{ problems []string }

func (r *recorded) Helper() {}
func (r *recorded) Errorf(format string, args ...any) {
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
}

// The check must report a real text that stays tiny, not mistake it for a rule.
func TestTextScaleCheckCatchesTinyText(t *testing.T) {
	view := func() {
		installTheme()
		ui.Column().Style(mygostyle.Padding(20)).Children(func() {
			ui.Text("Tiny label").Style(mygostyle.Height(4))
		})
	}
	open := func(scale float32) *textScreenView {
		return &textScreenView{Tester: newTester(t, view, 400, 200, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})}
	}
	var got recorded
	checkTextGrew(&got, open(1), open(1.5), windowSize{"test", 400, 200}, 1.5)
	if len(got.problems) == 0 {
		t.Error("a text that did not grow with the text size was not reported")
	}
}

// The navigation pane's scroll cut must not exempt a main-pane text that ends at
// the same height.
func TestTextScaleNavigationScrollCutIgnoresTextsOutsideThePane(t *testing.T) {
	view := func() {
		installTheme()
		ui.Row().Style(mygostyle.Padding(20)).Children(func() {
			ui.Text("Calendar navigation").Style(mygostyle.Height(4))
			ui.Text("Main pane label").Style(mygostyle.Height(4))
		})
	}
	open := func(scale float32) *textScreenView {
		return &textScreenView{Tester: newTester(t, view, 400, 200, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})}
	}
	base, scaled := open(1), open(1.5)
	region, ok := textBox(scaled, "Calendar navigation")
	if !ok {
		t.Fatal("the navigation region was not drawn")
	}
	bottom := region.Y + region.H
	inside := ui.Rect{X: region.X, Y: bottom - 2, W: region.W, H: 2}
	right := ui.Rect{X: region.X + region.W, Y: bottom - 2, W: 20, H: 2}
	if !cutByNavigationScroll(scaled, inside) {
		t.Error("a text ending at the pane's bottom edge was not treated as cut by its scroll")
	}
	if cutByNavigationScroll(scaled, right) {
		t.Error("a text to the right of the pane was treated as cut by its scroll")
	}

	var got recorded
	checkTextGrew(&got, base, scaled, windowSize{"test", 400, 200}, 1.5)
	var main, nav bool
	for _, problem := range got.problems {
		main = main || strings.Contains(problem, `"Main pane label"`)
		nav = nav || strings.Contains(problem, `"Calendar navigation"`)
	}
	if !main {
		t.Errorf("a clipped text right of the pane was not reported: %v", got.problems)
	}
	if nav {
		t.Errorf("a clipped text in the pane was reported: %v", got.problems)
	}
}
