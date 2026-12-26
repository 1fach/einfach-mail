package settings

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// Dialog metrics in device-independent pixels at the usual text size.
const (
	// The dialog opens at one size on every section, so it does not jump when the
	// section changes.
	DialogWidth        float32 = 840
	DialogHeight       float32 = 640
	dialogSidebarWidth float32 = 200
	dialogSplitWidth   float32 = 640
	dialogHeaderHeight float32 = 52
)

type DialogSpec struct {
	// CanClose is followed. While it is false the dialog cannot be closed, so a
	// user with no account is never left on a screen with nothing to use. Nil means
	// it cannot close.
	CanClose func() bool
	// OnClose runs only while CanClose is true.
	OnClose func()
	// Shortcuts are the window's shortcuts. A modal dialog keeps the keyboard, so
	// it passes them on while it shows.
	Shortcuts []components.ModalShortcut
	// TopInset is the height in pixels of the window's own title bar, and is
	// followed. Nil means no title bar.
	TopInset func() float32
	// TitleBar builds the window's title bar again in the TopInset. It is
	// required with a TopInset. See components.ModalSpec.
	TitleBar func()
}

func (v *View) Frame() (x, y, w, h float32) { return v.frame.Bounds() }

// BuildDialog must be called inside the ui.Show that says the dialog is open.
func (v *View) BuildDialog(spec DialogSpec) {
	canClose := spec.CanClose
	if canClose == nil {
		canClose = func() bool { return false }
	}
	components.Modal(&v.frame, components.ModalSpec{
		ID:        "settings",
		Label:     "Settings",
		Width:     DialogWidth,
		Height:    DialogHeight,
		CanClose:  canClose,
		OnClose:   spec.OnClose,
		Shortcuts: spec.Shortcuts,
		TopInset:  spec.TopInset,
		TitleBar:  spec.TitleBar,
		Content:   v.buildDialogBody,
	})
}

func (v *View) buildDialogBody(panel components.ModalPanel) {
	split := ui.NewMemo(func() bool { return panel.Width() >= dialogSplitWidth*theme.Scale() })
	ui.Row().Key("settings-body").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Show(split, func() { v.buildDialogSidebar(panel) })
		v.buildDialogPane(panel, split)
	})
}

func (v *View) buildDialogSidebar(panel components.ModalPanel) {
	p := theme.Of()
	ui.Column().Key("settings-sections").
		Style(
			s.Width(theme.Length(dialogSidebarWidth)), s.NoShrink(true),
			s.Background(p.Navigation), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0),
		).
		Role(ui.RoleGroup).
		Label("Settings sections").
		Children(func() {
			header := ui.Row().Key("settings-sidebar-header").
				Style(
					s.Height(theme.Length(dialogHeaderHeight)), s.NoShrink(true), s.Align(s.Center),
					s.Padding(0, theme.Space5), s.Cursor(s.CursorMove),
				)
			header.Children(func() {
				ui.Text("Settings").
					Style(s.FontWeight(s.Semibold), s.FontSize(theme.BodyLarge), s.TextColor(p.Text), s.SingleLine(true))
			})
			panel.DragFrom(header)
			ui.Column().Key("settings-section-list").
				Style(s.Padding(0, theme.SpaceS, theme.SpaceS), s.Gap(theme.SpaceXXS)).
				Children(func() {
					for _, sec := range v.sections() {
						v.buildSectionItem(sec)
					}
				})
		})
}

func (v *View) buildSectionItem(sec Section) {
	components.NavItem(components.NavItemSpec{
		ID:          sectionNavID(sec),
		Label:       components.Fixed(sec.Title()),
		Icon:        sectionIcon(sec),
		IconColor:   sectionHue(theme.Of(), sec),
		Destination: true,
		Selected:    func() bool { return v.state.Section() == sec },
		Focus:       v.sectionFocus.Target(sec),
		OnClick:     func() { v.state.SetSection(sec) },
	})
}

func (v *View) buildDialogPane(panel components.ModalPanel, split *ui.Memo[bool]) {
	ui.Column().Key("settings-pane").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		header := ui.Row().Key("settings-pane-header").
			Style(
				s.Height(theme.Length(dialogHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End),
				s.PaddingEnd(theme.SpaceM), s.Cursor(s.CursorMove),
			)
		header.Children(func() { buildCloseButton(panel) })
		panel.DragFrom(header)
		ui.Show(func() bool { return !split.Get() }, v.buildSectionStrip)
		// The design names no section over its content, so the name belongs to
		// the scroll region for assistive technology.
		ui.ScrollView().Key("settings-scroll").
			Role(ui.RoleGroup).
			Label(func() string { return v.currentSection().Title() }).
			Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).
			Children(func() {
				ui.DynamicOn(v.currentSection, v.buildSectionPage)
			})
	})
}

func (v *View) buildSectionPage(sec Section) {
	ui.Column().Key(sectionPageID(sec)).
		Style(s.Padding(0, theme.SpaceXL, theme.SpaceXL), s.Gap(theme.SpaceL)).
		Children(func() {
			if v.updates != nil {
				v.updates.BuildRollbackNotice()
			}
			v.buildSection(sec)
		})
}

func buildCloseButton(panel components.ModalPanel) {
	p := theme.Of()
	size := theme.Length(theme.ControlHeightSmall)
	ui.ButtonBase().Key("settings-close").
		Label("Close settings").
		Tooltip("Close settings").
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill),
			s.Background(p.ListHover), s.TextColor(p.TextMuted),
			s.Hover(s.TextColor(p.Text)),
			s.Pressed(s.Background(p.Active), s.TextColor(p.Text)),
			theme.QuickColors,
			s.Disabled(s.Background(s.Transparent), s.TextColor(p.TextDisabled)),
		).
		Disabled(func() bool { return !panel.CanClose() }).
		OnClick(panel.Close).
		Children(func() {
			ui.Icon(icons.Close).Style(s.FontSize(theme.Length(16)), s.Margin(0, s.AutoMargin))
		})
}

func (v *View) buildSectionStrip() {
	ui.Row().Key("settings-compact-sections").
		Role(ui.RoleTabList).
		Label("Settings sections").
		Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Padding(0, theme.SpaceXL, theme.SpaceS)).
		Children(func() {
			for _, sec := range v.sections() {
				v.buildSectionTab(sec)
			}
		})
}

func (v *View) buildSectionTab(sec Section) {
	p := theme.Of()
	selected := ui.NewMemo(func() bool { return v.state.Section() == sec })
	active := s.Background(p.ListActive)
	ui.ButtonBase().Key(sectionNavID(sec)+"-compact").
		Role(ui.RoleTab).
		Label(sec.Title()).
		AccessSelected(selected).
		Style(
			s.Padding(theme.SpaceXS, theme.SpaceM), s.Radius(theme.RadiusControl),
			s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Hover(s.Background(p.ListHover)),
			s.When(selected, s.BorderColor(p.Primary), active, s.Hover(active)),
			theme.QuickColors,
		).
		OnClick(func() { v.state.SetSection(sec) }).
		Children(func() {
			ui.Text(sec.Title()).Style(s.FontSize(theme.Body), s.When(selected, s.FontWeight(s.Semibold)))
		})
}

func (v *View) currentSection() Section {
	sec := v.state.Section()
	if (sec == SectionAccounts && v.accounts.BuildBody == nil) || (sec == SectionUpdates && v.updates == nil) {
		return SectionAppearance
	}
	return sec
}
