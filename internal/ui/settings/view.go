package settings

import (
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
// dynamic description and the body builder.
type AccountsSection struct {
	Description func() string
	BuildBody   func(c *ui.Context)
}

// View renders the Settings page and section navigation using persistent focus
// handles across builds.
type View struct {
	state        *State
	accounts     AccountsSection
	sectionFocus components.FocusGroup[Section]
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

// BuildSidebar renders the Settings section list for the expanded navigation
// pane or navigation drawer.
func (v *View) BuildSidebar(c *ui.Context, onChoose func()) {
	p := theme.Of(c)
	ui.Column(c.Key("settings-sections")).
		Role(ui.RoleGroup).
		Label("Settings sections").
		Grow(1).
		Gap(theme.SpaceXXS).
		Padding(theme.SpaceS).
		Children(func() {
			ui.Text(c, "Settings").
				FontSize(theme.Caption(c)).
				Bold().
				TextColor(p.TextMuted).
				PaddingX(theme.SpaceS).
				PaddingY(theme.SpaceXS)
			for _, sec := range v.sections() {
				target := sec
				components.NavItem(c, components.NavItemSpec{
					ID:          sectionNavID(target),
					Label:       target.Title(),
					Icon:        sectionIcon(target),
					Destination: true,
					Selected:    v.state.Section() == target,
					Focus:       v.sectionFocus.Handle(target),
					OnClick: func() {
						v.state.SetSection(target)
						if onChoose != nil {
							onChoose()
						}
					},
				})
			}
		})
}

// Build renders the active Settings section page. In compact rail mode, an
// inline section switcher lets users reach every section without opening the
// navigation drawer.
func (v *View) Build(c *ui.Context, mode components.NavigationMode) {
	sec := v.state.Section()
	if sec == SectionAccounts && v.accounts.BuildBody == nil {
		sec = SectionAppearance
	}
	desc := sec.Description()
	if sec == SectionAccounts && v.accounts.Description != nil {
		desc = v.accounts.Description()
	}
	components.Page(c, components.PageSpec{
		ID:          sectionPageID(sec),
		Title:       sec.Title(),
		Description: desc,
	}, func() {
		if mode == components.NavRail {
			v.buildCompactSectionBar(c)
		}
		switch sec {
		case SectionAccounts:
			v.accounts.BuildBody(c)
		case SectionAppearance:
			v.buildAppearanceCard(c)
		case SectionNotifications:
			v.buildNotificationsCard(c)
		case SectionExperimental:
			v.buildExperimentalCard(c)
		}
		if sec == SectionAccounts {
			return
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
	})
}

func (v *View) buildCompactSectionBar(c *ui.Context) {
	p := theme.Of(c)
	ui.Row(c.Key("settings-compact-sections")).
		Role(ui.RoleTabList).
		Label("Settings sections").
		Wrap().
		Gap(theme.SpaceS).
		Children(func() {
			for _, sec := range v.sections() {
				target := sec
				selected := v.state.Section() == target
				btn := ui.ButtonBase(c.Key(sectionNavID(target)+"-compact")).
					Role(ui.RoleTab).
					Label(target.Title()).
					AccessSelected(selected).
					Padding(theme.SpaceXS, theme.SpaceM).
					Radius(theme.RadiusControl).
					Border(1, p.Divider)
				if selected {
					btn.Background(p.ListActive).BorderColor(p.Primary)
				} else if btn.Hovered() {
					btn.Background(p.ListHover)
				}
				btn.OnClick(func() { v.state.SetSection(target) })
				btn.Children(func() {
					label := ui.Text(c, target.Title()).FontSize(theme.Body(c))
					if selected {
						label.Bold()
					}
				})
			}
		})
}

func (v *View) buildAppearanceCard(c *ui.Context) {
	chosen := v.state.Settings().Theme
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:          "settings-appearance-group",
		Title:       "Appearance",
		Description: "Follow the desktop theme or choose light or dark.",
		Leading:     func() { ui.Icon(c, icons.Sun).FontSize(theme.Subtitle(c)) },
		Trailing: func() {
			ui.RadioGroup(c.Key("appearance-preference"), func() {
				for _, opt := range themeOptions {
					ui.Radio(c.Key(opt.String()), &chosen, opt, opt.String())
				}
			}).Row().Gap(theme.SpaceM).Label("Appearance")
		},
	})
	if chosen != v.state.Settings().Theme {
		v.state.ChangeTheme(chosen)
	}
}

func (v *View) buildNotificationsCard(c *ui.Context) {
	chosen := v.state.NotificationPreference()
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:          "settings-notifications-group",
		Title:       "New mail notifications",
		Description: "Message bodies are never shown. Private hides sender and subject from the lock screen.",
		Leading:     func() { ui.Icon(c, icons.Bell).FontSize(theme.Subtitle(c)) },
		Trailing: func() {
			ui.RadioGroup(c.Key("notification-preference"), func() {
				for _, opt := range notificationOptions {
					ui.Radio(c.Key(opt.String()), &chosen, opt, opt.String())
				}
			}).Row().Gap(theme.SpaceM).Label("New mail notifications")
		},
	})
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

func (v *View) buildExperimentalCard(c *ui.Context) {
	translucent := v.state.Settings().TranslucentNav
	components.SettingsCard(c, components.SettingsCardSpec{
		ID:    "settings-translucency-group",
		Title: "Translucent navigation pane",
		Description: "Lets the desktop show through the navigation pane and rail. " +
			"Mail, the reader and Calendar stay opaque. On X11 without a compositor, the pane may look dark.",
		Leading: func() { ui.Icon(c, icons.Flask).FontSize(theme.Subtitle(c)) },
		Trailing: func() {
			ui.Switch(c.Key("settings-translucent-navigation"), &translucent).
				Label("Translucent navigation pane")
		},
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
