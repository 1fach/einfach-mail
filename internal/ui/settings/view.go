package settings

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

// AccountsSection lets the host embed the Accounts page as a Settings section.
// Settings stays independent of the account feature: the host supplies the
// body builder.
type AccountsSection struct {
	BuildBody func()
}

// View renders the Settings dialog and its sections using persistent focus
// handles across builds.
type View struct {
	state        *State
	accounts     AccountsSection
	sectionFocus components.FocusGroup[Section]
	dialog       dialogFrame
	frame        rect
	top          float32
}

// NewView creates a Settings view backed by state.
func NewView(state *State) *View {
	if state == nil {
		state = NewState(nil)
	}
	return &View{state: state}
}

// State returns the underlying settings state.
func (v *View) State() *State { return v.state }

// SetAccountsSection mounts the Accounts section, which is hidden until a
// body builder is provided.
func (v *View) SetAccountsSection(sec AccountsSection) { v.accounts = sec }

func (v *View) sections() []Section {
	if v.accounts.BuildBody == nil {
		return []Section{SectionAppearance, SectionNotifications, SectionExperimental}
	}
	return []Section{SectionAccounts, SectionAppearance, SectionNotifications, SectionExperimental}
}

// buildSection builds the body of sec: the host's Accounts content, or one of
// the preference groups, with the save notice under the preferences.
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
	if notice := v.state.Notice(); notice != NoticeNone {
		components.InfoBar(components.InfoBarSpec{
			ID:              "settings-appearance-notice",
			Tone:            notice.Tone(),
			Message:         notice.Message(),
			Alert:           notice == NoticeSaveFailed,
			AccessibleLabel: notice.Message(),
		})
	}
}

// Thumbnail geometry of an appearance card, in device-independent pixels.
const (
	previewWidth  float32 = 132
	previewHeight float32 = 84
)

func (v *View) buildAppearance() {
	chosen := v.state.Settings().Theme
	ui.RadioGroup(func() {
		for _, opt := range themeOptions {
			buildAppearanceCard(&chosen, opt)
		}
	}).Key("appearance-preference").
		Style(style.Direction(style.Horizontal), style.Wrap(true), style.Gap(theme.SpaceM)).Label("Appearance")
	if chosen != v.state.Settings().Theme {
		v.state.ChangeTheme(chosen)
	}
}

// buildAppearanceCard builds one window-preview card: a radio button that
// shows how the workspace looks in opt above its name.
func buildAppearanceCard(chosen *ThemePreference, opt ThemePreference) {
	p := theme.Of()
	selected := *chosen == opt
	// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := ui.RadioBase(chosen, opt).Key(opt.String()).
		Label(opt.String()).
		Style(style.Direction(style.Vertical), style.Gap(theme.SpaceS), style.Padding(theme.SpaceS), style.Radius(theme.RadiusCard), style.BorderWidth(2), style.BorderColor(p.Divider))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case selected:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		card.BorderColor(p.Primary).Background(p.ListActive)
	case card.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		card.Background(p.ListHover)
	}
	card.Children(func() {
		buildWindowPreview(opt)
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(opt.String()).
			Style(style.FontSize(theme.Body()), style.TextColor(p.Text), style.SingleLine(true), style.AlignSelf(style.Center))
	})
}

// buildWindowPreview draws a small window in the look opt chooses: the title
// bar, the rail, the sidebar and a pane of lines. System shows the light look
// beside the dark one, because it follows the desktop.
func buildWindowPreview(opt ThemePreference) {
	w, h := theme.Scaled(previewWidth), theme.Scaled(previewHeight)
	ui.Row().Key("preview").
		Style(style.Width(w), style.Height(h), style.Radius(theme.RadiusXS), style.Overflow(style.Clip)).
		Children(func() {
			switch opt {
			case ThemeLight:
				miniWindow(theme.Light(), "preview-light")
			case ThemeDark:
				miniWindow(theme.Dark(), "preview-dark")
			default:
				miniWindow(theme.Light(), "preview-light")
				miniWindow(theme.Dark(), "preview-dark")
			}
		})
}

// miniWindow is one themed mini window. Two of them share the preview's width
// for System, each clipped to its half.
func miniWindow(pal theme.Palette, key string) {
	themed := ui.Themed(pal.UITheme()).Key(key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
	themed.Children(func() {
		// TODO(mygo 1.0): .Background(pal.Chrome) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(pal.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(theme.Scaled(10)), style.NoShrink(true), style.Background(pal.Chrome), style.BorderColor(pal.Divider), style.BorderWidth(0, 0, 1, 0))
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			// TODO(mygo 1.0): .Background(pal.Chrome) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(theme.Scaled(12)), style.NoShrink(true), style.Background(pal.Chrome))
			// TODO(mygo 1.0): .Background(pal.Navigation) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .BorderColor(pal.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(theme.Scaled(24)), style.NoShrink(true), style.Background(pal.Navigation), style.BorderColor(pal.Divider), style.BorderWidth(0, 1, 0, 0))
			// TODO(mygo 1.0): .Background(pal.Content) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Background(pal.Content), style.Padding(theme.SpaceS), style.Gap(theme.SpaceXS)).Children(func() {
				for i := range 4 {
					// TODO(mygo 1.0): .Background(pal.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					line := ui.Box().Key(i).Style(style.Height(theme.Scaled(4)), style.Radius(theme.RadiusPill), style.Background(pal.Divider))
					if i == 0 {
						// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						line.Background(pal.Primary).Width(theme.Scaled(28))
					}
				}
			})
		})
	})
}

func (v *View) buildNotifications() {
	chosen := v.state.NotificationPreference()
	ui.RadioGroup(func() {
		rows := make([]components.InsetRow, 0, len(notificationOptions))
		for _, opt := range notificationOptions {
			rows = append(rows, components.InsetRow{
				ID:    notificationRowID(opt),
				Build: func() { buildNotificationChoice(&chosen, opt) },
			})
		}
		components.InsetGroup(components.InsetGroupSpec{
			ID:    "settings-notifications-group",
			Label: "New mail notifications",
			Rows:  rows,
		})
	}).Key("notification-preference").
		Label("New mail notifications")
	if chosen != v.state.NotificationPreference() {
		v.state.ChangeNotifications(chosen)
	}
	if !v.state.NotificationsSupported() {
		const message = "Desktop notifications are unavailable in this session."
		components.InfoBar(components.InfoBarSpec{
			ID:              "settings-notifications-unavailable",
			Tone:            theme.ToneInfo,
			Message:         message,
			AccessibleLabel: message,
		})
	}
}

// buildNotificationChoice builds one notification row as a radio button, so
// the whole row chooses it.
func buildNotificationChoice(chosen *NotificationPreference, opt NotificationPreference) {
	p := theme.Of()
	row := ui.RadioBase(chosen, opt).Key("choice").Label(opt.String())
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.ListHover)
	}
	row.Children(func() {
		components.PreferenceRow(components.PreferenceRowSpec{
			ID:          "row",
			Title:       opt.String(),
			Description: notificationDescription(opt),
			Trailing: func() {
				if *chosen == opt {
					// TODO(mygo 1.0): .TextColor(p.TextAccent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Check).Style(style.FontSize(theme.Subtitle()), style.TextColor(p.TextAccent))
				}
			},
		})
	})
}

func notificationDescription(opt NotificationPreference) string {
	switch opt {
	case NotificationSenderAndSubject:
		return "Show who sent the message and its subject."
	case NotificationOff:
		return "Show no notification."
	default:
		return "Say only that new mail arrived."
	}
}

func notificationRowID(opt NotificationPreference) string {
	return strings.ReplaceAll(strings.ToLower(opt.String()), " ", "-")
}

func (v *View) buildExperimental() {
	translucent := v.state.Settings().TranslucentNav
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "settings-translucency-group",
		Label: "Experimental",
		Rows: []components.InsetRow{{
			ID: "translucent-navigation",
			Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:          "row",
					Title:       "Translucent navigation pane",
					Description: "Let the desktop show through the navigation pane and rail.",
					Trailing: func() {
						// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep translucent in a *ui.Signal and pass it
						// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
						ui.Switch(&translucent).Key("settings-translucent-navigation").
							Label("Translucent navigation pane")
					},
				})
			},
		}},
	})
	if translucent != v.state.Settings().TranslucentNav {
		v.state.ChangeTranslucentNav(translucent)
	}
}

func sectionNavID(s Section) string {
	switch s {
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

func sectionIcon(s Section) *ui.SVG {
	switch s {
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

// sectionHue is the folder hue a section reuses: Accounts blue, Appearance
// amber, Notifications coral and Experimental indigo.
func sectionHue(p theme.Palette, s Section) style.Color {
	switch s {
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

func sectionPageID(s Section) string {
	switch s {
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
