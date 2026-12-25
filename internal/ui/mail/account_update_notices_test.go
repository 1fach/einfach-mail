package mail

import (
	"sync/atomic"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// A real Graph review ends with the same capabilities as before, review offer
// included, so these tests hand the view the account it already has.

func TestAReviewClearsTheFolderNoticeThatOfferedIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	var granted atomic.Bool
	h.provider.FolderWriteFn = func(_ domainshared.AccountID) (domainmail.FolderReference, error) {
		if granted.Load() {
			return h.customRef, nil
		}
		return domainmail.FolderReference{}, appshared.ErrAccessDenied
	}
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	chooseFolderMenuItem(t, tt, "Folders", newFolderLabel)
	tt.Type("Blocked")
	click(t, tt, "Create")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Review permissions…") }, "the review offer")

	granted.Store(true)
	h.view.SetAccount(h.account)
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive }, "the sync after the review")

	if tt.HasText("Review permissions…") || h.view.folderFeedbackMsg != "" {
		t.Errorf("the denied folder notice is still there; texts=%q", tt.Texts())
	}
}

func TestAReviewClearsTheReaderNoticeThatOfferedIt(t *testing.T) {
	h := newCategoriesHarness(t, reviewCaps(), func(h *mailTestHarness) {
		h.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
			return nil, appshared.ErrAccessDenied
		}
	})
	h.openPicker(t, categorizedRow, "message-a1")
	h.toggle(t, "Work")
	h.press(t, "Apply")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Review mail permissions…") }, "the review offer")

	h.view.SetAccount(h.account)
	h.tt.Frame()

	if h.tt.HasText("Review mail permissions…") || h.tt.HasText("The mail server denied the change.") {
		t.Errorf("the denied write notice is still there; texts=%q", h.tt.Texts())
	}
}

func TestAReviewClearsTheCategoriesNoticeThatOfferedIt(t *testing.T) {
	var granted atomic.Bool
	h := newCategoriesHarness(t, reviewCaps(), func(h *mailTestHarness) {
		h.provider.MasterCategoriesFn = func() ([]domainmail.MasterCategory, error) {
			if granted.Load() {
				return h.provider.MasterCategories, nil
			}
			return nil, appshared.ErrAccessDenied
		}
	})
	if !h.tt.HasText(categoriesDenied) {
		t.Fatalf("the denied catalog note is missing; texts=%q", h.tt.Texts())
	}

	granted.Store(true)
	h.view.SetAccount(h.account)
	waitMailUntil(t, h.tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive }, "the sync after the review")

	if h.tt.HasText(categoriesDenied) || h.tt.HasText("Review permissions…") {
		t.Errorf("the denied catalog note is still there; texts=%q", h.tt.Texts())
	}
}

// A hidden view does not sync, so nothing but the update itself ends the notice
// before the view is shown again.
func TestAReviewClearsTheCategoriesNoticeOfAHiddenView(t *testing.T) {
	h := newCategoriesHarness(t, reviewCaps(), func(h *mailTestHarness) {
		h.provider.MasterCategoriesFn = func() ([]domainmail.MasterCategory, error) {
			return nil, appshared.ErrAccessDenied
		}
	})
	if h.view.categoriesNotice != categoriesNoticeDenied {
		t.Fatalf("categories notice = %v, want the denied one", h.view.categoriesNotice)
	}
	h.view.Hide()

	h.view.SetAccount(h.account)

	if h.view.categoriesNotice != categoriesNoticeNone {
		t.Errorf("categories notice = %v, want none", h.view.categoriesNotice)
	}
}

func TestAReviewClearsTheMarkAllAsReadNoticeThatOfferedIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.MarkFolderFn = func() (appmail.MarkFolderReadReport, error) {
		return appmail.MarkFolderReadReport{}, appshared.ErrAccessDenied
	}
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	h.view.commit(func() { h.view.startMarkFolderRead(h.inboxRef) })
	waitMailUntil(t, tt, func() bool { return tt.HasText("Review permissions…") }, "the review offer")

	h.view.SetAccount(h.account)
	tt.Frame()

	if tt.HasText("Review permissions…") || h.view.folderRead != (folderReadState{}) {
		t.Errorf("the denied mark all as read notice is still there; texts=%q", tt.Texts())
	}
}

func TestAReviewClearsEveryWriteNoticeThatOfferedIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	denied := messageWriteStatus{kind: writeFailed, message: "The mail server denied the change.", isAlert: true, allowPerm: true, persist: true}
	h.view.commit(func() {
		for _, status := range h.view.writeStatuses() {
			*status = denied
		}
	})

	h.view.SetAccount(h.account)

	for i, status := range h.view.writeStatuses() {
		if *status != (messageWriteStatus{}) {
			t.Errorf("write status %d still offers the review: %+v", i, *status)
		}
	}
}

func TestAReviewKeepsAWriteNoticeThatOffersNoReview(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	failed := messageWriteStatus{kind: writeFailed, message: "The message could not be moved.", isAlert: true, persist: true}
	h.view.commit(func() { h.view.moveFeedback = failed })

	h.view.SetAccount(h.account)

	if h.view.moveFeedback != failed {
		t.Errorf("a failure that had nothing to do with permissions went: %+v", h.view.moveFeedback)
	}
}

func TestAReviewClearsTheEmptyFolderNoticeThatOfferedIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	h.view.commit(func() {
		h.view.emptyFolder.notice = emptyDeletedNotice{kind: writeFailed, folder: h.inboxRef, message: "denied", alert: true, canReview: true}
	})

	h.view.SetAccount(h.account)

	if h.view.emptyFolder.notice != (emptyDeletedNotice{}) {
		t.Errorf("the empty folder notice is still there: %+v", h.view.emptyFolder.notice)
	}
}

func TestAReviewClearsTheMoveCardThatOfferedIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	h.view.commit(func() {
		h.view.mainReader.reset(messageDetailState{kind: detailClassificationCompleted, completionText: "denied", completionPerm: true})
	})

	h.view.SetAccount(h.account)

	if h.view.mainReader.detail.kind != detailEmpty {
		t.Errorf("the move card that offered the review is still there: %v", h.view.mainReader.detail.kind)
	}
}
