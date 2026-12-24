package settings

import (
	"strings"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

var themeOptions = []ThemePreference{
	ThemeSystem,
	ThemeLight,
	ThemeDark,
}

var notificationOptions = []NotificationPreference{
	NotificationPrivate,
	NotificationSenderAndSubject,
	NotificationOff,
}

// AccountsSection embeds the host's Accounts page, so Settings stays
// independent of the account feature. BuildBody runs each time the section is
// shown and then binds to its own state.
type AccountsSection struct {
	BuildBody func()
}

// View keeps what outlasts one showing of the dialog: focus targets and the
// placement the user chose.
type View struct {
	state        *State
	accounts     AccountsSection
	sectionFocus components.FocusGroup[Section]
	frame        components.ModalFrame
}

func NewView(state *State) *View {
	if state == nil {
		state = NewState(nil)
	}
	return &View{state: state}
}

func (v *View) State() *State { return v.state }

// SetAccountsSection must be called before the dialog is built. The section is
// hidden without a body builder.
func (v *View) SetAccountsSection(sec AccountsSection) { v.accounts = sec }

func (v *View) sections() []Section {
	if v.accounts.BuildBody == nil {
		return []Section{SectionAppearance, SectionNotifications, SectionExperimental}
	}
	return []Section{SectionAccounts, SectionAppearance, SectionNotifications, SectionExperimental}
}

func (v *View) buildSection(sec Section) {
	switch sec {
	case SectionAccounts:
		v.accounts.BuildBody()
		return
	case SectionAppearance:
		v.buildAppearance()
	case SectionNotifications:
		v.buildNotifications()
	case SectionExperimental:
		v.buildExperimental()
	}
	v.buildNotice()
}

func (v *View) buildNotice() {
	ui.Show(func() bool { return v.state.Notice() != NoticeNone }, func() {
		components.InfoBar(func() components.InfoBarSpec {
			notice := v.state.Notice()
			return components.InfoBarSpec{
				ID:              "settings-appearance-notice",
				Tone:            notice.Tone(),
				Message:         notice.Message(),
				Alert:           notice == NoticeSaveFailed,
				AccessibleLabel: notice.Message(),
			}
		})
	})
}

// mirror returns a signal that follows read, for a control to edit. The
// control's OnChange reports the user's edits.
func mirror[T comparable](read func() T) *ui.Signal[T] {
	value := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(now, _ T) { value.Set(now) })
	return value
}

// The design's appearance tile, its ring and its thumbnail in device-independent
// pixels at the usual text size.
const (
	previewWidth  float32 = 184
	previewHeight float32 = 116
	previewRadius float32 = 10
	// thumbWidth is what shows of the thumbnail inside the tile's border.
	thumbWidth       float32 = previewWidth - 4
	previewRingWidth float32 = 5
	previewRingAlpha float32 = 0.12
	radioMarkSize    float32 = 18
	radioDotSize     float32 = 6
	switchWidth      float32 = 40
	switchHeight     float32 = 24
	switchKnob       float32 = 20
	toggleRowHeight  float32 = 52
	// tileOpacity is the strength of the violet wash behind a tile glyph.
	tileOpacity float32 = 0.14
)

func (v *View) buildAppearance() {
	chosen := mirror(func() ThemePreference { return v.state.tracked().Theme })
	ui.RadioGroup(func() {
		for _, opt := range themeOptions {
			buildAppearanceCard(chosen, opt).OnChange(func() { v.state.ChangeTheme(chosen.Peek()) })
		}
	}).Key("appearance-preference").
		Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Wrap(true), s.Justify(s.SpaceBetween), s.Gap(theme.SpaceM)).
		Label("Appearance")
}

func buildAppearanceCard(chosen *ui.Signal[ThemePreference], opt ThemePreference) ui.Element {
	p := theme.Of()
	selected := func() bool { return chosen.Get() == opt }
	return ui.RadioBase(chosen, opt).Key(opt.String()).
		Label(opt.String()).
		Style(s.Direction(s.Vertical), s.Align(s.Center), s.Gap(theme.SpaceS)).
		Children(func() {
			buildWindowPreview(opt, selected)
			ui.Text(opt.String()).
				Style(
					s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.TextMuted), s.SingleLine(true),
					s.When(selected, s.FontWeight(s.Semibold), s.TextColor(p.Text)),
				)
		})
}

// The thumbnails are pictures, so they keep their size when the text grows.
// buildWindowPreview shows System as the light look beside the dark one,
// because it follows the desktop. The chosen tile wears a ring.
func buildWindowPreview(opt ThemePreference, selected func() bool) {
	p := theme.Of()
	ui.Row().Key("preview").
		Style(
			s.Width(previewWidth), s.Height(previewHeight), s.NoShrink(true),
			s.Radius(previewRadius), s.Overflow(s.Clip),
			s.BorderWidth(1), s.BorderColor(p.HairlineStrong),
			s.When(selected,
				s.BorderWidth(2), s.BorderColor(p.Primary),
				s.Shadow(s.BoxShadow{Spread: previewRingWidth, Color: p.Primary.Alpha(previewRingAlpha)}),
			),
		).
		Children(func() {
			switch opt {
			case ThemeLight:
				miniWindow(theme.Light(), "preview-light", thumbWidth).Style(s.Width(s.Fill))
			case ThemeDark:
				miniWindow(theme.Dark(), "preview-dark", thumbWidth).Style(s.Width(s.Fill))
			default:
				// One window cut in two: the light left half and the dark right half.
				ui.Row().Key("preview-light-half").Style(s.Width(thumbWidth/2), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
					miniWindow(theme.Light(), "preview-light", thumbWidth)
				})
				ui.Row().Key("preview-dark-half").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
					miniWindow(theme.Dark(), "preview-dark", thumbWidth).Style(s.Margin(0, 0, 0, -thumbWidth/2))
				})
			}
		})
}

// miniWindow is a thumbnail of the mail window: its rail with the accent mark,
// the sidebar with the chosen folder, the list with the chosen message, and the
// reader.
func miniWindow(pal theme.Palette, key string, width float32) ui.Element {
	return ui.Themed(pal.UITheme()).Key(key).Style(s.Width(width), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(pal.Chrome), s.Padding(13, 0, 0, 0)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				miniRail(pal)
				miniSidebar(pal)
				miniList(pal)
				miniReader(pal)
			})
		})
	})
}

func miniRail(pal theme.Palette) {
	ui.Column().Style(s.Width(16), s.NoShrink(true), s.Padding(5, 0, 0, 5)).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(2), s.Background(pal.Primary))
	})
}

func miniLine(width s.Length, height float32, fill s.Color) {
	ui.Box().Style(s.Width(width), s.Height(height), s.Radius(2), s.Background(fill))
}

func miniSidebar(pal theme.Palette) {
	ui.Column().
		Style(s.Width(40), s.NoShrink(true), s.Background(pal.Navigation), s.Padding(8, 6), s.Gap(5)).
		Children(func() {
			miniLine(s.Fill, 6, pal.Primary.Alpha(0.25))
			miniLine(s.Percent(80), 4, pal.Divider)
			miniLine(s.Percent(64), 4, pal.Divider)
		})
}

func miniList(pal theme.Palette) {
	ui.Column().
		Style(
			s.Width(52), s.NoShrink(true), s.Background(pal.List), s.BorderWidth(1), s.BorderColor(pal.Divider),
			s.Padding(8, 6), s.Gap(6),
		).
		Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(14), s.Radius(3), s.Background(pal.Primary.Alpha(0.12)))
			miniLine(s.Fill, 4, pal.Divider)
			miniLine(s.Percent(76), 4, pal.Divider)
		})
}

func miniReader(pal theme.Palette) {
	ui.Column().
		Style(s.Grow(1), s.MinWidth(0), s.Background(pal.Content), s.Padding(10, 8), s.Gap(6)).
		Children(func() {
			miniLine(s.Percent(70), 6, pal.HairlineStrong)
			miniLine(s.Fill, 4, pal.Divider)
			miniLine(s.Fill, 4, pal.Divider)
			miniLine(s.Percent(56), 4, pal.Divider)
		})
}

func (v *View) buildNotifications() {
	p := theme.Of()
	chosen := mirror(func() NotificationPreference { return v.state.tracked().Notifications })
	ui.Text("New mail notifications").Style(s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(p.TextMuted))
	ui.RadioGroup(func() {
		rows := make([]components.InsetRow, 0, len(notificationOptions))
		for _, opt := range notificationOptions {
			rows = append(rows, components.InsetRow{
				ID: notificationRowID(opt),
				Build: func() {
					buildNotificationChoice(chosen, opt).
						OnChange(func() { v.state.ChangeNotifications(chosen.Peek()) })
				},
			})
		}
		components.InsetGroup(components.InsetGroupSpec{
			ID:    "settings-notifications-group",
			Label: "New mail notifications",
			Glass: true,
			Rows:  components.Fixed(rows),
		})
	}).Key("notification-preference").
		Label("New mail notifications")
	v.buildNotificationsUnavailable()
}

func (v *View) buildNotificationsUnavailable() {
	unsupported := func() bool {
		v.state.revision.Follow()
		return !v.state.NotificationsSupported()
	}
	ui.Show(unsupported, func() {
		const message = "Desktop notifications are unavailable in this session."
		components.InfoBar(components.Fixed(components.InfoBarSpec{
			ID:              "settings-notifications-unavailable",
			Tone:            theme.ToneInfo,
			Message:         message,
			AccessibleLabel: message,
		}))
	})
}

// buildNotificationChoice builds one notification row as a radio button, so
// the whole row chooses it.
func buildNotificationChoice(chosen *ui.Signal[NotificationPreference], opt NotificationPreference) ui.Element {
	p := theme.Of()
	on := func() bool { return chosen.Get() == opt }
	return ui.RadioBase(chosen, opt).Key("choice").Label(opt.String()).
		Style(
			s.MinHeight(theme.Length(toggleRowHeight)), s.Align(s.Center), s.Gap(theme.SpaceM),
			s.Padding(0, theme.SpaceL), s.Hover(s.Background(p.ListHover)),
		).
		Children(func() {
			buildRadioMark(on)
			ui.Text(opt.String()).Style(s.FontWeight(s.Medium), s.TextColor(p.Text))
		})
}

// buildRadioMark is the ring of a radio button, filled with a white dot while
// it is chosen.
func buildRadioMark(on func() bool) {
	p := theme.Of()
	size := theme.Length(radioMarkSize)
	ui.Row().Key("mark").
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusPill), s.Align(s.Center), s.Justify(s.Center),
			s.BorderWidth(1.5), s.BorderColor(p.ControlBorder),
			s.When(on, s.Background(p.Primary), s.BorderColor(p.Primary)),
		).
		Children(func() {
			ui.Show(on, func() {
				dot := theme.Length(radioDotSize)
				ui.Box().Style(s.Width(dot), s.Height(dot), s.Radius(theme.RadiusPill), s.Background(p.OnPrimary))
			})
		})
}

func notificationRowID(opt NotificationPreference) string {
	return strings.ReplaceAll(strings.ToLower(opt.String()), " ", "-")
}

func (v *View) buildExperimental() {
	p := theme.Of()
	translucent := mirror(v.state.TranslucentNav)
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "settings-translucency-group",
		Label: "Experimental",
		Glass: true,
		Rows: components.Fixed([]components.InsetRow{{
			ID: "translucent-navigation",
			Build: func() {
				ui.Row().Key("row").
					Style(s.MinHeight(theme.Length(toggleRowHeight)), s.Align(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceS+2, theme.SpaceL)).
					Children(func() {
						components.IconTile(icons.Flask, p.Folder.Archive.Alpha(tileOpacity), p.Folder.Archive)
						ui.Text("Translucent navigation pane").Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Medium), s.TextColor(p.Text))
						buildSwitch(translucent).Key("settings-translucent-navigation").
							Label("Translucent navigation pane").
							OnChange(func() { v.state.ChangeTranslucentNav(translucent.Peek()) })
					})
			},
		}}),
	})
}

// buildSwitch draws the design's switch: a 40 by 24 track with a 20 px knob,
// which leaves the knob at the start while off.
func buildSwitch(on *ui.Signal[bool]) ui.Element {
	p := theme.Of()
	isOn := func() bool { return on.Get() }
	return ui.SwitchBase(on).
		Style(
			s.Width(theme.Length(switchWidth)), s.Height(theme.Length(switchHeight)), s.NoShrink(true),
			s.Radius(theme.RadiusPill), s.Align(s.Center), s.Padding(theme.Length(2)),
			s.Background(p.Active), s.BorderWidth(1), s.BorderColor(p.HairlineStrong),
			s.When(isOn, s.Background(p.Primary), s.BorderColor(p.Primary), s.Justify(s.End)),
		).
		Children(func() {
			knob := theme.Length(switchKnob)
			ui.Box().Style(
				s.Width(knob), s.Height(knob), s.Radius(theme.RadiusPill), s.Background(p.ControlBorder),
				s.When(isOn, s.Background(p.OnPrimary)),
			)
		})
}

func sectionNavID(sec Section) string {
	switch sec {
	case SectionAccounts:
		return "settings-section-accounts"
	case SectionNotifications:
		return "settings-section-notifications"
	case SectionExperimental:
		return "settings-section-experimental"
	default:
		return "settings-section-appearance"
	}
}

func sectionIcon(sec Section) *ui.SVG {
	switch sec {
	case SectionAccounts:
		return icons.User
	case SectionNotifications:
		return icons.Bell
	case SectionExperimental:
		return icons.Flask
	default:
		return icons.Sun
	}
}

// sectionHue reuses the folder hues.
func sectionHue(p theme.Palette, sec Section) s.Color {
	switch sec {
	case SectionAccounts:
		return p.Folder.Inbox
	case SectionNotifications:
		return p.Folder.Deleted
	case SectionExperimental:
		return p.Folder.Archive
	default:
		return p.Folder.Junk
	}
}

func sectionPageID(sec Section) string {
	switch sec {
	case SectionAccounts:
		return "account-page"
	case SectionNotifications:
		return "settings-page-notifications"
	case SectionExperimental:
		return "settings-page-experimental"
	default:
		return "settings-page"
	}
}
