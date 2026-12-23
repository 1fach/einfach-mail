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

// AccountsSection lets the host embed the Accounts page as a Settings section.
// Settings stays independent of the account feature: the host supplies the
// body builder, which runs each time the section is shown and then binds to
// its own state.
type AccountsSection struct {
	BuildBody func()
}

// View renders the Settings dialog and its sections. It keeps what outlasts
// one showing of the dialog: focus targets and the placement the user chose.
type View struct {
	state        *State
	accounts     AccountsSection
	sectionFocus components.FocusGroup[Section]
	dialog       dialogFrame
	// placed tells the dialog's bindings that the user moved or resized it.
	placed components.Revision
	frame  rect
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
// body builder is provided. Call it before the dialog is built.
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

// mirror returns a signal holding what read gives of the settings, for a
// control to edit. It follows read; the user's edits are reported by the
// control's OnChange.
func mirror[T comparable](read func() T) *ui.Signal[T] {
	value := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(now, _ T) { value.Set(now) })
	return value
}

// Thumbnail geometry of an appearance card, in device-independent pixels.
const (
	previewWidth  float32 = 132
	previewHeight float32 = 84
)

func (v *View) buildAppearance() {
	chosen := mirror(func() ThemePreference { return v.state.tracked().Theme })
	ui.RadioGroup(func() {
		for _, opt := range themeOptions {
			buildAppearanceCard(chosen, opt).OnChange(func() { v.state.ChangeTheme(chosen.Peek()) })
		}
	}).Key("appearance-preference").
		Style(s.Direction(s.Horizontal), s.Wrap(true), s.Gap(theme.SpaceM)).
		Label("Appearance")
}

// buildAppearanceCard builds one window-preview card: a radio button that
// shows how the workspace looks in opt above its name.
func buildAppearanceCard(chosen *ui.Signal[ThemePreference], opt ThemePreference) ui.Element {
	p := theme.Of()
	return ui.RadioBase(chosen, opt).Key(opt.String()).
		Label(opt.String()).
		Style(
			s.Direction(s.Vertical), s.Gap(theme.SpaceS), s.Padding(theme.SpaceS),
			s.Radius(theme.RadiusCard), s.BorderWidth(2), s.BorderColor(p.Divider),
			s.Hover(s.Background(p.ListHover)),
			s.Checked(s.BorderColor(p.Primary), s.Background(p.ListActive)),
		).
		Children(func() {
			buildWindowPreview(opt)
			ui.Text(opt.String()).
				Style(s.FontSize(theme.Body), s.TextColor(p.Text), s.SingleLine(true), s.AlignSelf(s.Center))
		})
}

// buildWindowPreview draws a small window in the look opt chooses: the title
// bar, the rail, the sidebar and a pane of lines. System shows the light look
// beside the dark one, because it follows the desktop.
func buildWindowPreview(opt ThemePreference) {
	ui.Row().Key("preview").
		Style(
			s.Width(theme.Length(previewWidth)), s.Height(theme.Length(previewHeight)),
			s.Radius(theme.RadiusXS), s.Overflow(s.Clip),
		).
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
	ui.Themed(pal.UITheme()).Key(key).Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
		ui.Box().Style(
			s.Height(theme.Length(10)), s.NoShrink(true), s.Background(pal.Chrome),
			s.BorderColor(pal.Divider), s.BorderWidth(0, 0, 1, 0),
		)
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.Box().Style(s.Width(theme.Length(12)), s.NoShrink(true), s.Background(pal.Chrome))
			ui.Box().Style(
				s.Width(theme.Length(24)), s.NoShrink(true), s.Background(pal.Navigation),
				s.BorderColor(pal.Divider), s.BorderWidth(0, 1, 0, 0),
			)
			miniContent(pal)
		})
	})
}

// miniContent is the pane of lines of a mini window, the first one in the
// accent color.
func miniContent(pal theme.Palette) {
	ui.Column().
		Style(s.Grow(1), s.MinWidth(0), s.Background(pal.Content), s.Padding(theme.SpaceS), s.Gap(theme.SpaceXS)).
		Children(func() {
			for i := range 4 {
				line := ui.Box().Key(i).
					Style(s.Height(theme.Length(4)), s.Radius(theme.RadiusPill), s.Background(pal.Divider))
				if i == 0 {
					line.Style(s.Background(pal.Primary), s.Width(theme.Length(28)))
				}
			}
		})
}

func (v *View) buildNotifications() {
	chosen := mirror(func() NotificationPreference { return v.state.tracked().Notifications })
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
	return ui.RadioBase(chosen, opt).Key("choice").Label(opt.String()).
		Style(s.Hover(s.Background(p.ListHover))).
		Children(func() {
			components.PreferenceRow(components.PreferenceRowSpec{
				ID:          "row",
				Title:       opt.String(),
				Description: components.Fixed(notificationDescription(opt)),
				Trailing: func() {
					ui.Show(func() bool { return chosen.Get() == opt }, func() {
						ui.Icon(icons.Check).Style(s.FontSize(theme.Subtitle), s.TextColor(p.TextAccent))
					})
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
	translucent := mirror(v.state.TranslucentNav)
	toggle := func() {
		ui.Switch(translucent, "").Key("settings-translucent-navigation").
			Label("Translucent navigation pane").
			OnChange(func() { v.state.ChangeTranslucentNav(translucent.Peek()) })
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID:    "settings-translucency-group",
		Label: "Experimental",
		Rows: components.Fixed([]components.InsetRow{{
			ID: "translucent-navigation",
			Build: func() {
				components.PreferenceRow(components.PreferenceRowSpec{
					ID:          "row",
					Title:       "Translucent navigation pane",
					Description: components.Fixed("Let the desktop show through the navigation pane and rail."),
					Trailing:    toggle,
				})
			},
		}}),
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

// sectionHue is the folder hue a section reuses: Accounts blue, Appearance
// amber, Notifications coral and Experimental indigo.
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
