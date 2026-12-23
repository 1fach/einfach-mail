package mail

import (
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
)

const (
	folderDeleteMenuLabel    = "Delete folder…"
	folderDeleteTitle        = "Delete folder?"
	folderDeleteConfirmLabel = "Delete folder"
	folderDeletedMsg         = "Folder deleted. It and its subfolders are in Deleted Items, where you can recover them."
)

func (v *View) openFolderDeleteDialog(folder domainmail.Folder) {
	if !v.accountWriteAllowed(domainaccount.MailActionDeleteFolder) {
		return
	}
	v.folderDelete = folderDeleteDialogState{open: true, folder: folder.Reference(), name: folder.DisplayName()}
}

func folderDeleteText(name string) string {
	return "“" + name + "” and its subfolders move to Deleted Items, with their messages. " +
		"You can recover them from there until Deleted Items is emptied."
}

// buildFolderDeleteDialog asks for confirmation. MyGo focuses the last button
// that is not destructive, so Enter and Escape both keep the folder.
func (v *View) buildFolderDeleteDialog() {
	v.alert(
		func() bool { return v.folderDelete.open },
		func() { v.folderDelete.open = false },
		components.Fixed(folderDeleteTitle), func() string { return folderDeleteText(v.folderDelete.name) },
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: folderDeleteConfirmLabel, Destructive: true, OnClick: v.act(func() {
			v.folderDelete.open = false
			v.submitFolderDelete()
		})},
	)
}

func (v *View) submitFolderDelete() {
	folder := v.folderDelete.folder
	if v.workflow == nil || v.messageUpdateActive || !v.accountWriteAllowed(domainaccount.MailActionDeleteFolder) {
		return
	}
	v.messageUpdateActive = true
	v.clearFolderFeedback()

	workflow := v.workflow
	ctx := v.rootCtx
	preferred := v.currentSelectedFolder()
	go func() {
		outcome, err := workflow.DeleteFolder(ctx, appmail.FolderDeleteRequest{Folder: folder})
		var snapshot mailSnapshot
		var snapErr error
		if err == nil && outcome.Kind() == appmail.FolderConfirmedAndSynced {
			snapshot, snapErr = loadMailSnapshot(ctx, workflow, preferred)
		}
		v.postUI(func() {
			v.finishFolderDelete(outcome, snapshot, snapErr, err)
		})
	}()
}

// finishFolderDelete shows the outcome. A confirmed delete reloads the cache,
// and a selected folder that the cache no longer holds gives way to the Inbox
// instead of staying on screen. A folder below the deleted one stays selected
// when the synced cache still lists it, now under Deleted Items.
func (v *View) finishFolderDelete(outcome appmail.FolderMutationOutcome, snapshot mailSnapshot, snapErr, err error) {
	v.messageUpdateActive = false
	if err != nil {
		v.setFolderBannerFromErr(err)
		return
	}
	switch outcome.Kind() {
	case appmail.FolderConfirmedAndSynced:
		if snapErr != nil {
			v.writeRecovery = recoveryFolderDeleteNeedsSync
			return
		}
		if foldersEqual(v.selectedFolder, snapshot.selectedFolder) {
			v.folders = snapshot.folders
		} else {
			v.applySnapshot(snapshot)
		}
		v.confirmFolderChange(folderDeletedMsg)
	case appmail.FolderConfirmedNeedsSync:
		v.writeRecovery = recoveryFolderDeleteNeedsSync
	case appmail.FolderOutcomeUnknownNeedsSync:
		v.writeRecovery = recoveryFolderDeleteOutcomeUnknown
	}
}

func (v *View) clearFolderFeedback() {
	v.folderFeedbackMsg = ""
	v.folderFeedbackAlert = false
	v.folderFeedbackPerm = false
	v.folderFeedbackPersist = false
}
