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

// Command IDs the reader strip and the message menu pick from the opened
// message's commands. Each command keeps the ID it was built with, so the
// strip, the More menu and the row menu act through the same checks.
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

// readerGroup is one glass capsule of the reading pane's strip.
type readerGroup struct {
	id, label string
	ids       []string
}

// readerGroups are the capsules in order: reply, triage and dispose. A command
// the account lacks, or the message cannot take, is not in the opened
// message's list, so its button is not built.
var readerGroups = []readerGroup{
	{"reader-reply", "Reply actions", []string{cmdEditDraft, cmdReply, cmdReplyAll, cmdForward}},
	{"reader-triage", "Triage actions", []string{cmdArchive, cmdFlag, cmdFlagComplete, cmdReadState}},
	{"reader-dispose", "Dispose actions", []string{cmdJunk, cmdDelete, cmdMove}},
}

// rowMenuSections are the sections of a message row's menu, in order, as the
// design lists them. Delete comes last, in its own section.
var rowMenuSections = [][]string{
	{cmdEditDraft, cmdReply, cmdReplyAll, cmdForward},
	{cmdReadState, cmdFlag, cmdFlagComplete, cmdCategories, cmdMoveToOther, cmdMoveToFocus},
	{cmdArchive, cmdMove, cmdCopy, cmdJunk},
	{cmdDelete},
}

// dangerCommands are the commands that delete, shown in red.
var dangerCommands = []string{cmdDelete, cmdPermDelete}

// messageCommands lists every command of the opened message, or nil while no
// message is open or the account cannot write. A message the cache lacks gets
// every command disabled, with the reason.
func (v *View) messageCommands() []components.Command {
	if v.detail.kind != detailOpened {
		return nil
	}
	caps := v.mailCaps()
	if caps.IsReadOnly() {
		return nil
	}
	msgID := v.detail.opened.Message().ID()
	var cmds []components.Command
	cmds = append(cmds, v.replyCommands(caps)...)
	cmds = append(cmds, v.folderTransferCommands(msgID, caps)...)
	if caps.Supports(domainaccount.MailActionSetReadState) {
		cmds = append(cmds, v.readStateCommand(msgID))
	}
	if caps.Supports(domainaccount.MailActionSetFollowUpFlagStatus) {
		cmds = append(cmds, v.followUpFlagCommands(msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetInferenceClassification) {
		cmds = append(cmds, v.classificationCommands(msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetCategories) {
		cmds = append(cmds, v.categoriesCommands(msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetJunkStatus) {
		if status, ok := v.selectedJunkStatus(); ok {
			cmds = append(cmds, v.junkStatusCommand(msgID, status))
		}
	}
	if !v.selectedMessageIsCached(msgID) {
		cmds = disabledNotOnDevice(cmds)
	}
	return cmds
}

// commandsByID returns the commands with the given IDs, in the order of ids.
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

// glassActionOf returns the icon button of a command. The flag button toggles.
func (v *View) glassActionOf(cmd components.Command) components.GlassPillAction {
	action := components.GlassPillAction{
		ID:       cmd.ID,
		Label:    cmd.Label,
		Tooltip:  cmd.Tooltip,
		Icon:     cmd.Icon,
		Disabled: cmd.Disabled,
		OnClick:  v.commandAction(cmd.ID),
	}
	if cmd.ID == cmdFlag || cmd.ID == cmdFlagComplete {
		// A message waiting on follow-up shows the flag lit.
		action.Toggle = true
		action.Active = cmd.ID == cmdFlagComplete
	}
	return action
}

// addCommandItem adds cmd to a menu. It is shown disabled, with its reason,
// when the command cannot run now, and in red when it deletes.
func (v *View) addCommandItem(m *ui.Menu, cmd components.Command) {
	item := m.Item(cmd.Label).ID(cmd.ID).Disabled(cmd.Disabled).OnClick(v.commandAction(cmd.ID))
	if cmd.Tooltip != "" {
		item.Tooltip(cmd.Tooltip)
	}
	if slices.Contains(dangerCommands, cmd.ID) {
		item.Danger()
	}
}

// commandAction returns the handler of a command. It looks the command up as it
// is when the user acts, so one that was disabled meanwhile does not run.
func (v *View) commandAction(id string) func() {
	return v.act(func() {
		for _, cmd := range v.messageCommands() {
			if cmd.ID == id && !cmd.Disabled && cmd.OnClick != nil {
				cmd.OnClick()
				return
			}
		}
	})
}

// addCommandSections adds the commands of each section that exist, with a
// separator between sections that are not empty.
func (v *View) addCommandSections(m *ui.Menu, cmds []components.Command, sections [][]string) {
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
			v.addCommandItem(m, cmd)
		}
	}
}

// buildMessageRowMenu fills the menu of a message row. Only the message that is
// open has commands, because each command acts on the open message; a row that
// is still opening shows one disabled item, and the menu fills in when the
// message is open.
func (v *View) buildMessageRowMenu(m *ui.Menu, id string) {
	if v.detail.kind == detailFailed && v.detail.messageID.Value() == id {
		m.Item(openFailedLabel).Disabled(true).Tooltip(mailErrorMessage(v.detail.err))
		return
	}
	if v.detail.kind != detailOpened || v.detail.opened.Message().ID().Value() != id {
		m.Item("Opening…").Disabled(true).Tooltip(openingTooltip)
		return
	}
	v.addCommandSections(m, v.messageCommands(), rowMenuSections)
}

// buildMoreMenu fills the More menu: every command the capsules do not show,
// then the folder's Mark all as read, so no command is lost.
func (v *View) buildMoreMenu(m *ui.Menu) {
	cmds := v.messageCommands()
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
		v.addCommandItem(m, cmd)
	}
	// A pop-out reader shows one message, so it leaves the folder's command out.
	if v.surface == nil && v.selectedFolder != nil && v.mailCaps().Supports(domainaccount.MailActionMarkFolderRead) {
		if len(rest) > 0 {
			m.Separator()
		}
		v.addMarkAllReadItem(m, *v.selectedFolder, v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead) && !v.folderReadPending())
	}
}

// addMarkAllReadItem adds Mark all as read for folder, the one on screen, which
// asks first.
func (v *View) addMarkAllReadItem(m *ui.Menu, folder domainmail.FolderReference, allowed bool) {
	item := m.Item(markAllReadLabel).Disabled(!allowed).OnClick(v.act(func() {
		if v.selectedFolder != nil && *v.selectedFolder == folder &&
			v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead) && !v.folderReadPending() {
			v.confirmFolderRead = true
		}
	}))
	if !allowed {
		item.Tooltip(v.folderReadUnavailableReason())
	}
}

func (v *View) folderReadPending() bool {
	return v.selectedFolder != nil && v.folderRead.kind == writePending && v.folderRead.folder == *v.selectedFolder
}

// buildReaderStrip is the reading pane's 52 px strip: the glass capsules of the
// opened message's commands and the More menu. leading builds what stands
// before them, such as the compact window's Back button. The strip is not built
// when it would be empty.
func (v *View) buildReaderStrip(leading func()) {
	p := theme.Of()
	commands := func() []components.Command { return v.messageCommands() }
	v.show(func() bool { return leading != nil || len(commands()) > 0 || v.readerWindowAction() != nil }, func() {
		ui.Row().Key("mail-reader-strip").
			Style(s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.AlignContent(s.Center), s.Gap(theme.SpaceS), s.Padding(theme.SpaceS, theme.SpaceM), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				if leading != nil {
					leading()
				}
				for _, g := range readerGroups {
					components.GlassPillGroup(g.id, g.label, live(v, func() []components.GlassPillAction {
						var actions []components.GlassPillAction
						for _, cmd := range commandsByID(commands(), g.ids) {
							actions = append(actions, v.glassActionOf(cmd))
						}
						return actions
					}))
				}
				components.GlassPillGroup("reader-window", "Window actions", live(v, func() []components.GlassPillAction {
					if action := v.readerWindowAction(); action != nil {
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
						Menu:  v.surfaceMenu(v.buildMoreMenu),
					}}
				}))
			})
	})
}

// surfaceMenu makes build a menu that follows the view, on the surface that is
// building now.
func (v *View) surfaceMenu(build func(m *ui.Menu)) func(m *ui.Menu) {
	pr := v.surface
	return func(m *ui.Menu) {
		v.rev.Follow()
		v.at(pr, func() { build(m) })
	}
}
