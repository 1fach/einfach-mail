package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	maxRowCategoryChips = 2
	// categoryOverflowHeight is the height of the "+N" pill of a row, as tall as
	// a chip.
	categoryOverflowHeight float32 = 20

	categoriesDeniedNotice = "Category names and colors could not be read because mailbox settings access was not granted. " +
		"Messages still show their categories."
	categoriesFailedNotice = "Category names and colors could not be refreshed. Messages still show their categories."
)

type categoriesNoticeKind int

const (
	categoriesNoticeNone categoriesNoticeKind = iota
	categoriesNoticeDenied
	categoriesNoticeFailed
)

type categoryChoice struct {
	name    domainmail.CategoryName
	checked bool
	// was is the choice when the picker opened, so Apply can tell a change.
	was bool
}

type categoryPickerState struct {
	open      bool
	folder    domainmail.FolderReference
	messageID domainshared.MessageID
	choices   []categoryChoice
}

func (s categoryPickerState) changed() bool {
	for _, choice := range s.choices {
		if choice.checked != choice.was {
			return true
		}
	}
	return false
}

func (s categoryPickerState) selected() []domainmail.CategoryName {
	names := make([]domainmail.CategoryName, 0, len(s.choices))
	for _, choice := range s.choices {
		if choice.checked {
			names = append(names, choice.name)
		}
	}
	return names
}

// applyCategoriesReport keeps the last note when a sync failed before it
// reached the catalog, because that sync says nothing about it.
func (v *View) applyCategoriesReport(report appmail.SyncReport, syncErr error) {
	if syncErr != nil {
		return
	}
	switch {
	case report.MasterCategoriesAccessDenied:
		v.categoriesNotice = categoriesNoticeDenied
	case report.MasterCategoriesSyncFailed:
		v.categoriesNotice = categoriesNoticeFailed
	default:
		v.categoriesNotice = categoriesNoticeNone
	}
}

func (v *View) categoriesNoticeVisible() bool {
	return v.categoriesNotice != categoriesNoticeNone && v.mailCaps().Supports(domainaccount.MailActionSetCategories)
}

func (v *View) categoriesNoticeBar(id string) (components.InfoBarSpec, bool) {
	message := categoriesFailedNotice
	if v.categoriesNotice == categoriesNoticeDenied {
		message = categoriesDeniedNotice
	}
	spec := components.InfoBarSpec{
		ID:              id,
		Tone:            theme.ToneWarning,
		Message:         message,
		AccessibleLabel: message,
	}
	if v.categoriesNotice == categoriesNoticeDenied && v.canReviewMailWritePermission() {
		spec.Icon = icons.ShieldWarning
		spec.ActionLabel = "Review permissions…"
		spec.OnAction = func() { v.opts.RequestPermission(appaccount.PermissionCurrent) }
	}
	return spec, v.categoriesNoticeVisible()
}

// categoriesOf reports false when the categories are not known, as for a
// message cached before categories.
func categoriesOf(msg domainmail.Message) ([]domainmail.CategoryName, bool) {
	return msg.Metadata().Categories().Get()
}

func (v *View) cachedCategories(pane *readerPane, id domainshared.MessageID) ([]domainmail.CategoryName, bool) {
	for _, m := range v.messages {
		if m.ID() == id {
			return categoriesOf(m)
		}
	}
	if pane.detail.kind == detailOpened && pane.detail.opened.Message().ID() == id {
		return categoriesOf(pane.detail.opened.Message())
	}
	return nil, false
}

func (v *View) patchCachedCategories(id domainshared.MessageID, categories []domainmail.CategoryName) {
	var patch domainmail.MessageMetadataPatch
	patch.SetCategories(domainshared.Some(categories))
	v.patchCachedMessage(id, patch)
}

func (v *View) categoryColors(p theme.Palette, name domainmail.CategoryName) theme.CategoryColors {
	for _, master := range v.categories {
		if master.DisplayName().EqualFold(name) {
			if preset, ok := master.Color().PresetIndex(); ok {
				return p.CategoryColors(preset)
			}
			break
		}
	}
	return p.CategoryColors(-1)
}

func (v *View) categoryChipSpecs(p theme.Palette, names []domainmail.CategoryName) []components.CategoryChipSpec {
	specs := make([]components.CategoryChipSpec, 0, len(names))
	for _, name := range names {
		specs = append(specs, components.CategoryChipSpec{Label: name.Value(), Colors: v.categoryColors(p, name)})
	}
	return specs
}

func categoryNames(names []domainmail.CategoryName) string {
	values := make([]string, 0, len(names))
	for _, name := range names {
		values = append(values, name.Value())
	}
	return strings.Join(values, ", ")
}

type chipSet struct {
	chips []components.CategoryChipSpec
	more  int
}

func (c chipSet) equal(other chipSet) bool {
	return c.more == other.more && slices.Equal(c.chips, other.chips)
}

// readerChipHeight is the height of a category chip beside the open message's
// subject, 2 px above a row's.
const readerChipHeight = 22

// withHeight sets the height of every chip.
func (c chipSet) withHeight(height float32) chipSet {
	chips := slices.Clone(c.chips)
	for i := range chips {
		chips[i].Height = height
	}
	return chipSet{chips: chips, more: c.more}
}

// chips returns at most limit chips, or all of them for 0.
func (v *View) chips(names []domainmail.CategoryName, limit int) chipSet {
	shown := names
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	return chipSet{chips: v.categoryChipSpecs(theme.Of(), shown), more: len(names) - len(shown)}
}

func (v *View) buildCategoryChips(chips func() chipSet, row func() ui.Element) {
	shown := ui.NewMemoFunc(live(v, chips), chipSet.equal)
	ui.Show(func() bool { return len(shown.Get().chips) > 0 }, func() {
		row().Children(func() { buildChipSet(shown.Get) })
	})
}

// buildChipSet draws the chips of a set, and a borderless "+N" pill for the
// categories left out.
func buildChipSet(chips func() chipSet) {
	ui.Dynamic(func() {
		set := chips()
		for _, spec := range set.chips {
			components.CategoryChip(spec)
		}
		if set.more > 0 {
			p := theme.Of()
			ui.Row().Key("message-categories-more").
				Role(ui.RoleStatus).
				Label(fmt.Sprintf("%d more categories", set.more)).
				Style(
					s.Height(theme.Length(categoryOverflowHeight)), s.Align(s.Center), s.Padding(0, theme.SpaceS),
					s.Radius(theme.RadiusPill), s.Background(p.Muted),
				).
				Children(func() {
					ui.Text(fmt.Sprintf("+%d", set.more)).
						Style(s.FontSize(theme.Caption), s.FontWeight(s.Medium), s.TextColor(p.TextSubtle))
				})
		}
	})
}

func (v *View) buildRowCategories(names func() []domainmail.CategoryName) {
	v.buildCategoryChips(func() chipSet { return v.chips(names(), maxRowCategoryChips) }, func() ui.Element {
		return ui.Row().Style(s.Gap(theme.SpaceXS), s.Align(s.Center), s.Wrap(true), s.MinWidth(0))
	})
}

func (v *View) buildReaderCategories(pane *readerPane, id domainshared.MessageID) {
	names := func() []domainmail.CategoryName {
		known, _ := v.cachedCategories(pane, id)
		return known
	}
	v.buildCategoryChips(func() chipSet { return v.chips(names(), 0).withHeight(readerChipHeight) }, func() ui.Element {
		return ui.Row().Key("message-categories-chips").
			Role(ui.RoleGroup).
			Label(live(v, func() string { return "Categories: " + categoryNames(names()) })).
			Style(s.Gap(theme.SpaceXS), s.Align(s.Center), s.Wrap(true))
	})
}

// categoriesCommands disables the picker for a message whose categories are not
// known, because applying a list would then replace categories the app never
// saw.
func (v *View) categoriesCommands(pane *readerPane, msgID domainshared.MessageID) []components.Command {
	pending := v.categoryFeedback.kind == writePending && v.categoryFeedback.messageID == msgID
	_, known := v.cachedCategories(pane, msgID)
	disabled := pending || v.selectedFolder == nil || !known ||
		!v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetCategories)
	tooltip := ""
	if !known {
		tooltip = "Sync this folder to load this message's categories."
	}
	return []components.Command{{
		ID:        "message-categories",
		Label:     "Categories…",
		Icon:      icons.Tag,
		Tooltip:   tooltip,
		Secondary: true,
		Disabled:  disabled,
		OnClick:   func() { v.openCategoryPicker(pane, msgID) },
	}}
}

// openCategoryPicker also lists the message's categories that the catalog
// lacks, so none of them is dropped by accident.
func (v *View) openCategoryPicker(pane *readerPane, msgID domainshared.MessageID) {
	if v.messageDialogOpen() {
		return
	}
	if v.selectedFolder == nil || v.messageUpdateInProgress() ||
		!v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetCategories) {
		return
	}
	assigned, known := v.cachedCategories(pane, msgID)
	if !known || !v.selectedMessageIsCached(msgID) {
		return
	}
	has := func(name domainmail.CategoryName) bool {
		for _, a := range assigned {
			if a.EqualFold(name) {
				return true
			}
		}
		return false
	}
	var choices []categoryChoice
	for _, master := range v.categories {
		name := master.DisplayName()
		choices = append(choices, categoryChoice{name: name, checked: has(name), was: has(name)})
	}
	for _, name := range assigned {
		listed := false
		for _, choice := range choices {
			listed = listed || choice.name.EqualFold(name)
		}
		if !listed {
			choices = append(choices, categoryChoice{name: name, checked: true, was: true})
		}
	}
	v.categoryFeedback = messageWriteStatus{}
	v.categoryPicker = categoryPickerState{open: true, folder: *v.selectedFolder, messageID: msgID, choices: choices}
	v.dialogPane = pane
}

func (v *View) buildCategoryPickerModal(pane *readerPane) {
	picker := &v.categoryPicker
	closePicker := func() { picker.open = false }
	v.dialog("mail-category-picker-modal", func() bool { return picker.open && v.dialogPane == pane }, closePicker, func() {
		components.DialogHeading("Categories")
		// A denied catalog is why the list is short or empty, so say it here
		// rather than claim the mailbox has no categories.
		denied := func() (components.InfoBarSpec, bool) {
			spec, visible := v.categoriesNoticeBar("mail-category-picker-denied")
			return spec, visible && v.categoriesNotice == categoriesNoticeDenied
		}
		v.notice(denied)
		v.notice(func() (components.InfoBarSpec, bool) {
			_, isDenied := denied()
			return components.InfoBarSpec{
				ID:      "mail-category-picker-empty",
				Tone:    theme.ToneInfo,
				Message: "This mailbox has no categories yet.",
			}, len(picker.choices) == 0 && !isDenied
		})
		if len(picker.choices) > 0 {
			v.buildCategoryChoices(picker)
		}
		components.DialogButtons(func() {
			components.DialogCancelButton("Clear all").Key("mail-category-picker-clear").
				Disabled(live(v, func() bool { return len(picker.selected()) == 0 })).
				OnClick(v.act(func() {
					for i := range picker.choices {
						picker.choices[i].checked = false
					}
				}))
			components.DialogCancelButton("Cancel").Key("mail-category-picker-cancel").OnClick(v.act(closePicker))
			components.DialogPrimaryButton("Apply").Key("mail-category-picker-apply").
				Disabled(live(v, func() bool { return !picker.changed() })).
				OnClick(v.act(func() {
					if !picker.changed() {
						return
					}
					names, folder, id := picker.selected(), picker.folder, picker.messageID
					picker.open = false
					v.updateCategories(pane, folder, id, names)
				}))
		})
	})
}

// buildCategoryChoices relies on the choices being fixed while the picker is
// open.
func (v *View) buildCategoryChoices(picker *categoryPickerState) {
	p := theme.Of()
	ui.ScrollView().Key("mail-category-picker-scroll").Style(s.MaxHeight(280)).Children(func() {
		ui.Column().Key("mail-category-picker-list").Style(s.Gap(theme.SpaceXS)).Children(func() {
			for i, choice := range picker.choices {
				isChecked := func() bool { return i < len(picker.choices) && picker.choices[i].checked }
				checked := ui.NewSignal(choice.checked)
				ui.Watch(live(v, isChecked), func(on, _ bool) { checked.Set(on) })
				ui.Row().Key(fmt.Sprintf("mail-category-row-%d", i)).Style(s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
					// The dot repeats the color the chips use. The name is the checkbox label.
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(theme.RadiusPill), s.Background(v.categoryColors(p, choice.name).Dot), s.NoShrink(true))
					ui.Checkbox(checked, choice.name.Value()).Key(fmt.Sprintf("mail-category-choice-%d", i)).
						OnChange(v.act(func() {
							if i < len(picker.choices) {
								picker.choices[i].checked = checked.Peek()
							}
						}))
				})
			}
		})
	})
}

type categoryWriteResult struct {
	writeReq bool
	outcome  appmail.CategoriesUpdateOutcome
	err      error
}

// updateCategories sends the request once, after the folder's durable write
// marker is committed.
func (v *View) updateCategories(pane *readerPane, folder domainmail.FolderReference, msgID domainshared.MessageID, names []domainmail.CategoryName) {
	if v.workflow == nil || v.messageUpdateInProgress() || v.selectedFolder == nil || *v.selectedFolder != folder ||
		!v.canUpdateMessageIn(folder, domainaccount.MailActionSetCategories) || !v.selectedMessageIsCached(msgID) {
		return
	}
	v.messageUpdateActive = true
	v.categoryFeedback = messageWriteStatus{kind: writePending, messageID: msgID, message: "Updating categories…"}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.SetMessageCategories(ctx, folder, msgID, names)
		writeReq, reqErr := workflow.FolderWriteSyncRequired(ctx, folder)
		if reqErr != nil {
			writeReq = true
		}
		v.postUI(func() { v.finishCategories(pane, folder, msgID, categoryWriteResult{writeReq: writeReq, outcome: outcome, err: err}) })
	}()
}

func (v *View) finishCategories(
	pane *readerPane,
	folder domainmail.FolderReference,
	msgID domainshared.MessageID,
	r categoryWriteResult,
) {
	v.messageUpdateActive = false
	if v.selectedFolder == nil || *v.selectedFolder != folder {
		v.categoryFeedback = messageWriteStatus{}
		return
	}
	v.folderWriteSyncReq = r.writeReq
	if r.err != nil {
		v.categoryFeedback = messageWriteStatus{
			kind:      writeFailed,
			messageID: msgID,
			message:   categoriesFailureMessage(r.err),
			isAlert:   true,
			allowPerm: errors.Is(r.err, appshared.ErrAccessDenied),
			persist:   persistentFailure(r.err),
		}
		keepWriteInWindow(&v.categoryFeedback, pane)
		return
	}
	v.patchCachedCategories(msgID, r.outcome.Categories)
	status := messageWriteStatus{kind: writeConfirmed, messageID: msgID, message: "Categories updated."}
	if r.outcome.CacheErr != nil {
		status.kind = writeConfirmedNeedsSync
		status.message += " Sync this folder to update the list."
	}
	v.categoryFeedback = status
}

// categoriesFailureMessage never includes a category name.
func categoriesFailureMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The mail server denied the change. Review mail permissions or your organization's access policies."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and reconnect."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail server asked Einfach Mail to wait before retrying. Try again later."
	case errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown):
		return "The categories may have changed. Sync this folder before trying again."
	case errors.Is(err, domainmail.ErrTooManyCategories):
		return fmt.Sprintf("A message can have at most %d categories.", domainmail.MaxMessageCategories)
	case errors.Is(err, appmail.ErrFolderSyncRequired):
		return "Sync this folder before changing message state again."
	case errors.Is(err, appmail.ErrAccountSyncRequired):
		return accountSyncRequiredMessage
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "Couldn't update the categories. Check your connection and try again."
	default:
		return "Couldn't update the categories. Sync mail and try again."
	}
}
