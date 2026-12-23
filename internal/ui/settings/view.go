package settings

import (
	"strings"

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
	BuildBody func(c *ui.Context)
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
func (v *View) buildSection(c *ui.Context, sec Section) {
	switch sec {
	case SectionAccounts:
		v.accounts.BuildBody(c)
		return
	case SectionAppearance:
		v.buildAppearance(c)
	case SectionNotifications:
		v.buildNotifications(c)
	case SectionExperimental:
		v.buildExperimental(c)
	}
	if notice := v.state.Notice(); notice != NoticeNone {
		components.InfoBar(c, components.InfoBarSpec{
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

func (v *View) buildAppearance(c *ui.Context) {
	chosen := v.state.Settings().Theme
	ui.RadioGroup(c.Key("appearance-preference"), func() {
		for _, opt := range themeOptions {
			buildAppearanceCard(c, &chosen, opt)
		}
	}).Row().Wrap().Gap(theme.SpaceM).Label("Appearance")
	if chosen != v.state.Settings().Theme {
		v.state.ChangeTheme(chosen)
	}
}

// buildAppearanceCard builds one window-preview card: a radio button that
// shows how the workspace looks in opt above its name.
func buildAppearanceCard(c *ui.Context, chosen *ThemePreference, opt ThemePreference) {
	p := theme.Of(c)
	selected := *chosen == opt
	card := ui.RadioBase(c.Key(opt.String()), chosen, opt).
		Label(opt.String()).
		Column().
		Gap(theme.SpaceS).
		Padding(theme.SpaceS).
		Radius(theme.RadiusCard).
		Border(2, p.Divider)
	switch {
	case selected:
		card.BorderColor(p.Primary).Background(p.ListActive)
	case card.Hovered():
		card.Background(p.ListHover)
	}
	card.Children(func() {
		buildWindowPreview(c, opt)
		ui.Text(c, opt.String()).
			FontSize(theme.Body(c)).
			TextColor(p.Text).
			SingleLine().
			AlignSelf(ui.Center)
	})
}

// buildWindowPreview draws a small window in the look opt chooses: the title
// bar, the rail, the sidebar and a pane of lines. System shows the light look
// beside the dark one, because it follows the desktop.
func buildWindowPreview(c *ui.Context, opt ThemePreference) {
	w, h := theme.Scaled(c, previewWidth), theme.Scaled(c, previewHeight)
	ui.Row(c.Key("preview")).
		Size(w, h).
		Radius(theme.RadiusXS).
		Clip().
		Children(func() {
			switch opt {
			case ThemeLight:
				miniWindow(c, theme.Light(), "preview-light")
			case ThemeDark:
				miniWindow(c, theme.Dark(), "preview-dark")
			default:
				miniWindow(c, theme.Light(), "preview-light")
				miniWindow(c, theme.Dark(), "preview-dark")
			}
		})
}

// miniWindow is one themed mini window. Two of them share the preview's width
// for System, each clipped to its half.
func miniWindow(c *ui.Context, pal theme.Palette, key string) {
	themed := ui.Themed(c.Key(key), pal.UITheme()).Grow(1).Basis(0).MinWidth(0)
	themed.Children(func() {
		ui.Box(c).Height(theme.Scaled(c, 10)).Shrink(0).Background(pal.Chrome).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.Divider)
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			ui.Box(c).Width(theme.Scaled(c, 12)).Shrink(0).Background(pal.Chrome)
			ui.Box(c).Width(theme.Scaled(c, 24)).Shrink(0).Background(pal.Navigation).
				BorderWidth(0, 1, 0, 0).BorderColor(pal.Divider)
			ui.Column(c).Grow(1).MinWidth(0).Background(pal.Content).Padding(theme.SpaceS).Gap(theme.SpaceXS).Children(func() {
				for i := range 4 {
					line := ui.Box(c.Key(i)).Height(theme.Scaled(c, 4)).Radius(theme.RadiusPill).Background(pal.Divider)
					if i == 0 {
						line.Background(pal.Primary).Width(theme.Scaled(c, 28))
					}
				}
			})
		})
	})
}

func (v *View) buildNotifications(c *ui.Context) {
	chosen := v.state.NotificationPreference()
	ui.RadioGroup(c.Key("notification-preference"), func() {
		rows := make([]components.InsetRow, 0, len(notificationOptions))
		for _, opt := range notificationOptions {
			rows = append(rows, components.InsetRow{
				ID:    notificationRowID(opt),
				Build: func() { buildNotificationChoice(c, &chosen, opt) },
			})
		}
		components.InsetGroup(c, components.InsetGroupSpec{
			ID:    "settings-notifications-group",
			Label: "New mail notifications",
			Rows:  rows,
		})
	}).Label("New mail notifications")
	if chosen != v.state.NotificationPreference() {
		v.state.ChangeNotifications(chosen)
	}
	if !v.state.NotificationsSupported() {
		const message = "Desktop notifications are unavailable in this session."
		components.InfoBar(c, components.InfoBarSpec{
			ID:              "settings-notifications-unavailable",
			Tone:            theme.ToneInfo,
			Message:         message,
			AccessibleLabel: message,
		})
	}
}

// buildNotificationChoice builds one notification row as a radio button, so
// the whole row chooses it.
func buildNotificationChoice(c *ui.Context, chosen *NotificationPreference, opt NotificationPreference) {
	p := theme.Of(c)
	row := ui.RadioBase(c.Key("choice"), chosen, opt).Label(opt.String())
	if row.Hovered() {
		row.Background(p.ListHover)
	}
	row.Children(func() {
		components.PreferenceRow(c, components.PreferenceRowSpec{
			ID:          "row",
			Title:       opt.String(),
			Description: notificationDescription(opt),
			Trailing: func() {
				if *chosen == opt {
					ui.Icon(c, icons.Check).FontSize(theme.Subtitle(c)).TextColor(p.TextAccent)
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

func (v *View) buildExperimental(c *ui.Context) {
	translucent := v.state.Settings().TranslucentNav
	components.InsetGroup(c, components.InsetGroupSpec{
		ID:    "settings-translucency-group",
		Label: "Experimental",
		Rows: []components.InsetRow{{
			ID: "translucent-navigation",
			Build: func() {
				components.PreferenceRow(c, components.PreferenceRowSpec{
					ID:          "row",
					Title:       "Translucent navigation pane",
					Description: "Let the desktop show through the navigation pane and rail.",
					Trailing: func() {
						ui.Switch(c.Key("settings-translucent-navigation"), &translucent).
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
func sectionHue(p theme.Palette, s Section) ui.Color {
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
