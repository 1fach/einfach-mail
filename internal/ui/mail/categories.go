package mail

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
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
	// maxRowCategoryChips is how many category chips a list row shows before
	// the rest fold into a +N badge.
	maxRowCategoryChips = 2

	categoriesDeniedNotice = "Category names and colors could not be read because mailbox settings access was not granted. " +
		"Messages still show their categories."
	categoriesFailedNotice = "Category names and colors could not be refreshed. Messages still show their categories."
)

// categoriesNoticeKind is what the last sync said about the category catalog.
type categoriesNoticeKind int

const (
	categoriesNoticeNone categoriesNoticeKind = iota
	categoriesNoticeDenied
	categoriesNoticeFailed
)

// categoryChoice is one line of the category picker.
type categoryChoice struct {
	name    domainmail.CategoryName
	checked bool
	// was is the choice when the picker opened, so Apply can tell a change.
	was bool
}

// categoryPickerState is the Categories dialog of one message.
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

// applyCategoriesReport records what a finished sync said about the catalog.
// A sync that failed before it reached the catalog says nothing, so the last
// note stays.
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

// buildCategoriesNotice says, without blocking anything, that category names
// and colors could not be read.
func (v *View) buildCategoriesNotice() {
	if !v.categoriesNoticeVisible() {
		return
	}
	v.buildCategoriesNoticeBar("mail-categories-notice")
}

func (v *View) buildCategoriesNoticeBar(id string) {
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
		spec.ActionLabel = "Review permissions…"
		spec.OnAction = func() { v.opts.RequestPermission(appaccount.PermissionCurrent) }
	}
	components.InfoBar(spec)
}

// categoriesOf returns the categories a message is known to have. It reports
// false when they are not known, as for a message cached before categories.
func categoriesOf(msg domainmail.Message) ([]domainmail.CategoryName, bool) {
	return msg.Metadata().Categories().Get()
}

func (v *View) cachedCategories(id domainshared.MessageID) ([]domainmail.CategoryName, bool) {
	for _, m := range v.messages {
		if m.ID() == id {
			return categoriesOf(m)
		}
	}
	if v.detail.kind == detailOpened && v.detail.opened.Message().ID() == id {
		return categoriesOf(v.detail.opened.Message())
	}
	return nil, false
}

func (v *View) patchCachedCategories(id domainshared.MessageID, categories []domainmail.CategoryName) {
	var patch domainmail.MessageMetadataPatch
	patch.SetCategories(domainshared.Some(categories))
	v.patchCachedMessage(id, patch)
}

// categoryColors returns the chip colors of a category: its catalog color, or
// neutral colors when the catalog lacks it or gives it none.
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

// buildRowCategories shows up to two chips and a +N badge for the rest.
func (v *View) buildRowCategories(p theme.Palette, names []domainmail.CategoryName) {
	if len(names) == 0 {
		return
	}
	shown := names
	if len(shown) > maxRowCategoryChips {
		shown = shown[:maxRowCategoryChips]
	}
	ui.Row().Style(style.Gap(theme.SpaceXS), style.Align(style.Center), style.Wrap(true), style.MinWidth(0)).Children(func() {
		for _, spec := range v.categoryChipSpecs(p, shown) {
			components.CategoryChip(spec)
		}
		if rest := len(names) - len(shown); rest > 0 {
			// TODO(mygo 1.0): .Background(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Badge(fmt.Sprintf("+%d", rest)).
				Label(fmt.Sprintf("%d more categories", rest)).
				Style(style.Background(p.Muted), style.TextColor(p.Text))
		}
	})
}

// buildReaderCategories shows every category of the opened message.
func (v *View) buildReaderCategories(p theme.Palette, id domainshared.MessageID) {
	names, _ := v.cachedCategories(id)
	if len(names) == 0 {
		return
	}
	ui.Row().Key("message-categories-chips").
		Role(ui.RoleGroup).
		Label("Categories: "+categoryNames(names)).
		Style(style.Gap(theme.SpaceXS), style.Align(style.Center), style.Wrap(true)).
		Children(func() {
			for _, spec := range v.categoryChipSpecs(p, names) {
				components.CategoryChip(spec)
			}
		})
}

// categoriesCommands is the command that opens the category picker. The
// command is disabled for a message whose categories are not known, because
// applying a list would then replace categories the app never saw.
func (v *View) categoriesCommands(msgID domainshared.MessageID) []components.Command {
	pending := v.categoryFeedback.kind == writePending && v.categoryFeedback.messageID == msgID
	_, known := v.cachedCategories(msgID)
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
		OnClick:   func() { v.openCategoryPicker(msgID) },
	}}
}

// openCategoryPicker lists the catalog, then the categories the message has
// that the catalog lacks, so none of them is dropped by accident.
func (v *View) openCategoryPicker(msgID domainshared.MessageID) {
	if v.selectedFolder == nil || v.messageUpdateInProgress() ||
		!v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetCategories) {
		return
	}
	assigned, known := v.cachedCategories(msgID)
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
}

func (v *View) buildCategoryPickerModal() {
	if !v.categoryPicker.open {
		return
	}
	picker := &v.categoryPicker
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep picker.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&picker.open, func() {
		ui.Text("Categories").Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).Role(ui.RoleHeading).Level(2)
		// A denied catalog is why the list is short or empty, so say it here
		// rather than claim the mailbox has no categories.
		denied := v.categoriesNoticeVisible() && v.categoriesNotice == categoriesNoticeDenied
		if denied {
			v.buildCategoriesNoticeBar("mail-category-picker-denied")
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(picker.choices) == 0 {
			if !denied {
				components.InfoBar(components.InfoBarSpec{
					ID:      "mail-category-picker-empty",
					Tone:    theme.ToneInfo,
					Message: "This mailbox has no categories yet.",
				})
			}
		} else {
			p := theme.Of()
			ui.ScrollView().Key("mail-category-picker-scroll").Style(style.MaxHeight(280)).Children(func() {
				ui.Column().Key("mail-category-picker-list").Style(style.Gap(theme.SpaceXS)).Children(func() {
					for i := range picker.choices {
						choice := &picker.choices[i]
						ui.Row().Key(fmt.Sprintf("mail-category-row-%d", i)).Style(style.Align(style.Center), style.Gap(theme.SpaceXS)).Children(func() {
							// The dot repeats the color the chips use. The name is the checkbox label.
							// TODO(mygo 1.0): .Background(v.categoryColors(p, choice.name).Dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Box().Style(style.Width(8), style.Height(8), style.Radius(theme.RadiusPill), style.Background(v.categoryColors(p, choice.name).Dot), style.NoShrink(true))
							// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep choice.checked in a *ui.Signal and pass it
							ui.Checkbox(&choice.checked, choice.name.Value()).Key(fmt.Sprintf("mail-category-choice-%d", i))
						})
					}
				})
			})
		}
		ui.Row().Style(style.Gap(theme.SpaceS), style.Justify(style.End)).Children(func() {
			ui.Button("Clear all").Key("mail-category-picker-clear").
				Disabled(len(picker.selected()) == 0).
				OnClick(func() {
					for i := range picker.choices {
						picker.choices[i].checked = false
					}
				})
			ui.Button("Cancel").Key("mail-category-picker-cancel").OnClick(func() { picker.open = false })
			ui.PrimaryButton("Apply").Key("mail-category-picker-apply").
				Disabled(!picker.changed()).
				OnClick(func() {
					if !picker.changed() {
						return
					}
					names, folder, id := picker.selected(), picker.folder, picker.messageID
					picker.open = false
					v.updateCategories(folder, id, names)
				})
		})
	}).Key("mail-category-picker-modal")

}

// updateCategories replaces the categories of one cached message. The request
// is sent once, and the folder's durable write marker is committed first.
func (v *View) updateCategories(folder domainmail.FolderReference, msgID domainshared.MessageID, names []domainmail.CategoryName) {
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
		v.postUI(func() { v.finishCategories(folder, msgID, writeReq, outcome, err) })
	}()
}

func (v *View) finishCategories(
	folder domainmail.FolderReference,
	msgID domainshared.MessageID,
	writeReq bool,
	outcome appmail.CategoriesUpdateOutcome,
	err error,
) {
	v.messageUpdateActive = false
	if v.selectedFolder == nil || *v.selectedFolder != folder {
		v.categoryFeedback = messageWriteStatus{}
		return
	}
	v.folderWriteSyncReq = writeReq
	if err != nil {
		v.categoryFeedback = messageWriteStatus{
			kind:      writeFailed,
			messageID: msgID,
			message:   categoriesFailureMessage(err),
			isAlert:   true,
			allowPerm: errors.Is(err, appshared.ErrAccessDenied),
			persist:   persistentFailure(err),
		}
		return
	}
	v.patchCachedCategories(msgID, outcome.Categories)
	status := messageWriteStatus{kind: writeConfirmed, messageID: msgID, message: "Categories updated."}
	if outcome.CacheErr != nil {
		status.kind = writeConfirmedNeedsSync
		status.message += " Sync this folder to update the encrypted cache."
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
		return "The mail server may have changed the categories, but Einfach Mail could not confirm it. Sync this folder before trying again."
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
