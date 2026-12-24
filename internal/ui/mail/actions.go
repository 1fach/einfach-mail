package mail

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	markAllReadLabel = "Mark all as read"
	openingTooltip   = "Opening this message…"
	openFailedLabel  = "Could not open message"
	moreLabel        = "More"
)

// These command IDs let the strip, the More menu and the row menu act through
// the same checks.
const (
	cmdEditDraft    = "message-edit-draft"
	cmdReply        = "message-reply"
	cmdReplyAll     = "message-reply-all"
	cmdForward      = "message-forward"
	cmdArchive      = "message-archive"
	cmdFlag         = "message-follow-up-flag"
	cmdFlagComplete = "message-follow-up-complete"
	cmdReadState    = "message-read-state"
	cmdJunk         = "message-junk-status"
	cmdDelete       = "message-delete"
	cmdMove         = "message-move"
	cmdCopy         = "message-copy"
	cmdCategories   = "message-categories"
	cmdMoveToOther  = "message-move-to-Other"
	cmdMoveToFocus  = "message-move-to-Focused"
	cmdPermDelete   = "message-permanent-delete"
)

type readerGroup struct {
	id, label string
	ids       []string
}

// readerGroups builds no button for a command the account lacks or the message
// cannot take.
var readerGroups = []readerGroup{
	{"reader-reply", "Reply actions", []string{cmdEditDraft, cmdReply, cmdReplyAll, cmdForward}},
	{"reader-triage", "Triage actions", []string{cmdArchive, cmdFlag, cmdFlagComplete, cmdReadState}},
	{"reader-dispose", "Dispose actions", []string{cmdJunk, cmdDelete, cmdMove}},
}

var rowMenuSections = [][]string{
	{cmdEditDraft, cmdReply, cmdReplyAll, cmdForward},
	{cmdReadState, cmdFlag, cmdFlagComplete, cmdCategories, cmdMoveToOther, cmdMoveToFocus},
	{cmdArchive, cmdMove, cmdCopy, cmdJunk},
	{cmdDelete},
}

var dangerCommands = []string{cmdDelete, cmdPermDelete}

// messageCommands is nil while no message is open or the account cannot write.
// For a message the cache lacks, every command is disabled with the reason.
func (v *View) messageCommands(pane *readerPane) []components.Command {
	if pane.detail.kind != detailOpened {
		return nil
	}
	caps := v.mailCaps()
	if caps.IsReadOnly() {
		return nil
	}
	msgID := pane.detail.opened.Message().ID()
	var cmds []components.Command
	cmds = append(cmds, v.replyCommands(pane, caps)...)
	cmds = append(cmds, v.folderTransferCommands(pane, msgID, caps)...)
	if caps.Supports(domainaccount.MailActionSetReadState) {
		cmds = append(cmds, v.readStateCommand(pane, msgID))
	}
	if caps.Supports(domainaccount.MailActionSetFollowUpFlagStatus) {
		cmds = append(cmds, v.followUpFlagCommands(pane, msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetInferenceClassification) {
		cmds = append(cmds, v.classificationCommands(pane, msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetCategories) {
		cmds = append(cmds, v.categoriesCommands(pane, msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetJunkStatus) {
		if status, ok := v.selectedJunkStatus(pane); ok {
			cmds = append(cmds, v.junkStatusCommand(pane, msgID, status))
		}
	}
	if !v.selectedMessageIsCached(msgID) {
		cmds = disabledNotOnDevice(cmds)
	}
	return cmds
}

func commandsByID(cmds []components.Command, ids []string) []components.Command {
	var out []components.Command
	for _, id := range ids {
		for _, cmd := range cmds {
			if cmd.ID == id {
				out = append(out, cmd)
			}
		}
	}
	return out
}

func (v *View) glassActionOf(pane *readerPane, cmd components.Command) components.GlassPillAction {
	action := components.GlassPillAction{
		ID:       cmd.ID,
		Label:    cmd.Label,
		Tooltip:  cmd.Tooltip,
		Icon:     cmd.Icon,
		Disabled: cmd.Disabled,
		OnClick:  v.commandAction(pane, cmd.ID),
	}
	if cmd.ID == cmdFlag || cmd.ID == cmdFlagComplete {
		// A message waiting on follow-up shows the flag lit.
		action.Toggle = true
		action.Active = cmd.ID == cmdFlagComplete
	}
	return action
}

func (v *View) addCommandItem(pane *readerPane, m *ui.Menu, cmd components.Command) {
	icon := cmd.Icon
	if cmd.ID == cmdMove {
		// The menus draw a plain folder where the toolbar draws the move glyph.
		icon = icons.Folder
	}
	item := components.MenuItem(m, components.MenuItemSpec{
		Label: cmd.Label, Icon: icon, Disabled: cmd.Disabled,
		Danger:  slices.Contains(dangerCommands, cmd.ID),
		OnClick: v.commandAction(pane, cmd.ID),
	}).ID(cmd.ID)
	if cmd.Tooltip != "" {
		item.Tooltip(cmd.Tooltip)
	}
}

// commandAction looks the command up when the user acts, so one that was
// disabled meanwhile does not run.
func (v *View) commandAction(pane *readerPane, id string) func() {
	return v.actIn(pane, func() {
		for _, cmd := range v.messageCommands(pane) {
			if cmd.ID == id && !cmd.Disabled && cmd.OnClick != nil {
				cmd.OnClick()
				return
			}
		}
	})
}

func (v *View) addCommandSections(pane *readerPane, m *ui.Menu, cmds []components.Command, sections [][]string) {
	first := true
	for _, ids := range sections {
		section := commandsByID(cmds, ids)
		if len(section) == 0 {
			continue
		}
		if !first {
			m.Separator()
		}
		first = false
		for _, cmd := range section {
			v.addCommandItem(pane, m, cmd)
		}
	}
}

// buildMessageRowMenu gives commands only to the open message, because each
// command acts on it. A row that is still opening shows one disabled item until
// the message is open.
func (v *View) buildMessageRowMenu(m *ui.Menu, id string) {
	if v.mainReader.detail.kind == detailFailed && v.mainReader.detail.messageID.Value() == id {
		components.MenuItem(m, components.MenuItemSpec{Label: openFailedLabel, Icon: icons.Warning, Disabled: true}).
			Tooltip(mailErrorMessage(v.mainReader.detail.err))
		return
	}
	if v.mainReader.detail.kind != detailOpened || v.mainReader.detail.opened.Message().ID().Value() != id {
		components.MenuItem(m, components.MenuItemSpec{Label: "Opening…", Icon: icons.Envelope, Disabled: true}).Tooltip(openingTooltip)
		return
	}
	v.addCommandSections(v.mainReader, m, v.messageCommands(v.mainReader), rowMenuSections)
}

// buildMoreMenu takes every command the capsules do not show, so no command is
// lost.
func (v *View) buildMoreMenu(pane *readerPane, m *ui.Menu) {
	cmds := v.messageCommands(pane)
	shown := make([]string, 0, len(cmds))
	for _, g := range readerGroups {
		shown = append(shown, g.ids...)
	}
	var rest []components.Command
	for _, cmd := range cmds {
		if !slices.Contains(shown, cmd.ID) {
			rest = append(rest, cmd)
		}
	}
	for _, cmd := range rest {
		v.addCommandItem(pane, m, cmd)
	}
	// A pop-out reader shows one message, so it leaves the folder's command out.
	if !pane.isPopout && v.selectedFolder != nil && v.mailCaps().Supports(domainaccount.MailActionMarkFolderRead) {
		if len(rest) > 0 {
			m.Separator()
		}
		v.addMarkAllReadItem(m, *v.selectedFolder, v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead) && !v.folderReadPending())
	}
}

// addMarkAllReadItem takes the folder on screen and asks before marking.
func (v *View) addMarkAllReadItem(m *ui.Menu, folder domainmail.FolderReference, allowed bool) {
	item := components.MenuItem(m, components.MenuItemSpec{
		Label: markAllReadLabel, Icon: icons.CheckCircle, Disabled: !allowed,
		OnClick: v.act(func() {
			if v.selectedFolder != nil && *v.selectedFolder == folder &&
				v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead) && !v.folderReadPending() {
				v.confirmFolderRead = true
			}
		}),
	})
	if !allowed {
		item.Tooltip(v.folderReadUnavailableReason())
	}
}

func (v *View) folderReadPending() bool {
	return v.selectedFolder != nil && v.folderRead.kind == writePending && v.folderRead.folder == *v.selectedFolder
}

// The reader strip's height and side padding, from the design.
const (
	readerStripHeight  = 52
	readerStripPadding = 16
)

// buildReaderStrip puts the commands that answer the message on the left and
// the ones that put it away on the right.
func (v *View) buildReaderStrip(pane *readerPane, leading func()) {
	commands := func() []components.Command { return v.messageCommands(pane) }
	group := func(g readerGroup) {
		components.GlassPillGroup(g.id, g.label, live(v, func() []components.GlassPillAction {
			var actions []components.GlassPillAction
			for _, cmd := range commandsByID(commands(), g.ids) {
				actions = append(actions, v.glassActionOf(pane, cmd))
			}
			return actions
		}))
	}
	side := func(children func()) {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceS), s.Wrap(true)).Children(children)
	}
	v.show(func() bool { return leading != nil || len(commands()) > 0 || v.readerWindowAction(pane) != nil }, func() {
		ui.Row().Key("mail-reader-strip").
			Style(
				s.MinHeight(theme.Length(readerStripHeight)), s.NoShrink(true), s.Wrap(true), s.Align(s.Center),
				s.AlignContent(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.SpaceS),
				s.Padding(theme.SpaceS, readerStripPadding),
			).
			Children(func() {
				side(func() {
					if leading != nil {
						leading()
					}
					group(readerGroups[0])
					group(readerGroups[1])
				})
				side(func() {
					group(readerGroups[2])
					components.GlassPillGroup("reader-window", "Window actions", live(v, func() []components.GlassPillAction {
						if action := v.readerWindowAction(pane); action != nil {
							return []components.GlassPillAction{*action}
						}
						return nil
					}))
					components.GlassPillGroup("reader-more", "More actions", live(v, func() []components.GlassPillAction {
						if len(commands()) == 0 {
							return nil
						}
						return []components.GlassPillAction{{
							ID:    "message-more",
							Label: moreLabel,
							Icon:  icons.More,
							Menu:  v.followMenu(func(m *ui.Menu) { v.buildMoreMenu(pane, m) }),
						}}
					}))
				})
			})
	})
}

// followMenu makes build follow the view each time the menu opens.
func (v *View) followMenu(build func(m *ui.Menu)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		v.rev.Follow()
		build(m)
	}
}
