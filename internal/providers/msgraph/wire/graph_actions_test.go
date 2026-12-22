package wire_test

import (
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/providers/msgraph/wire"
)

func TestGraphMailActionsAdvertiseEveryFolderAction(t *testing.T) {
	t.Parallel()
	capabilities := account.NewMailCapabilities(wire.GraphMailActions()...)
	for _, action := range []account.MailAction{
		account.MailActionCreateFolder,
		account.MailActionRenameFolder,
		account.MailActionMoveFolder,
		account.MailActionDeleteFolder,
		account.MailActionEmptyFolder,
		account.MailActionEmptyDeletedItems,
	} {
		if !capabilities.Supports(action) {
			t.Errorf("Graph accounts do not advertise %v", action)
		}
	}
	seen := map[account.MailAction]bool{}
	for _, action := range wire.GraphMailActions() {
		if seen[action] {
			t.Errorf("GraphMailActions lists %v twice", action)
		}
		seen[action] = true
	}
}
