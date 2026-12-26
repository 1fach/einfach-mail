package mail

import (
	"errors"
	"slices"
)

var (
	// ErrDraftAttachmentUnsupported reports a file on a server draft that the
	// composer cannot show, keep and remove: an inline file, an attached item,
	// a link, a file of unknown or oversize length, or more files than a
	// message may carry. A draft that holds one is not editable, because a save
	// could lose it.
	ErrDraftAttachmentUnsupported = errors.New("the draft holds an attachment the composer cannot show")
	// ErrDraftAttachmentUnknown reports a removal of a file the draft does not hold.
	ErrDraftAttachmentUnknown = errors.New("the draft does not hold that attachment")
)

// supportedDraftAttachment reports whether the composer can show, keep and
// remove a file of a server draft: a regular file, not inline, with a known
// length within the per-file bound.
func supportedDraftAttachment(a Attachment) bool {
	if a.Kind() != AttachmentKindFile || a.IsInline() || a.ID().IsZero() {
		return false
	}
	size, known := a.Size().Get()
	return known && size > 0 && size <= MaxOutgoingAttachmentBytes
}

// CheckDraftAttachments returns a copy of the files of a server draft, or
// ErrDraftAttachmentUnsupported unless each one is supported, the IDs are
// distinct, and the files fit the outgoing count and size bounds together.
func CheckDraftAttachments(files []Attachment) ([]Attachment, error) {
	if len(files) > MaxOutgoingAttachments {
		return nil, ErrDraftAttachmentUnsupported
	}
	seen := make(map[AttachmentID]struct{}, len(files))
	var total int64
	for _, file := range files {
		if !supportedDraftAttachment(file) {
			return nil, ErrDraftAttachmentUnsupported
		}
		if _, duplicate := seen[file.ID()]; duplicate {
			return nil, ErrDraftAttachmentUnsupported
		}
		seen[file.ID()] = struct{}{}
		size, _ := file.Size().Get()
		if total > MaxOutgoingTotalAttachmentBytes-size {
			return nil, ErrDraftAttachmentUnsupported
		}
		total += size
	}
	return slices.Clone(files), nil
}

// ValidateDraftFiles applies the outgoing limits to the files a message would
// carry: those already on the server draft (kept) and those to upload. It
// returns the errors of ValidateOutgoingAttachments, judged over both lists.
func ValidateDraftFiles(kept []Attachment, additions []OutgoingAttachment) error {
	if err := ValidateOutgoingAttachments(additions); err != nil {
		return err
	}
	if len(kept)+len(additions) > MaxOutgoingAttachments {
		return ErrTooManyAttachments
	}
	total := attachmentBytes(additions)
	for _, file := range kept {
		size, _ := file.Size().Get()
		total += size
	}
	if total > MaxOutgoingTotalAttachmentBytes {
		return ErrAttachmentTooLarge
	}
	return nil
}

func attachmentBytes(list []OutgoingAttachment) int64 {
	var total int64
	for _, item := range list {
		total += item.Size()
	}
	return total
}

// keptAttachments returns the files that remain after the removals, or
// ErrDraftAttachmentUnknown for a removal that is not one of files, or is named twice.
func keptAttachments(files []Attachment, removals []AttachmentID) ([]Attachment, error) {
	removed := make(map[AttachmentID]struct{}, len(removals))
	for _, id := range removals {
		if _, duplicate := removed[id]; duplicate {
			return nil, ErrDraftAttachmentUnknown
		}
		removed[id] = struct{}{}
	}
	kept := make([]Attachment, 0, len(files))
	for _, file := range files {
		if _, drop := removed[file.ID()]; drop {
			delete(removed, file.ID())
			continue
		}
		kept = append(kept, file)
	}
	if len(removed) > 0 {
		return nil, ErrDraftAttachmentUnknown
	}
	return kept, nil
}

// fileKey identifies a file by what the user sees. Servers issue the IDs, and
// an ID is no proof that a file the app uploaded landed, so a read is checked by
// name and length.
type fileKey struct {
	name string
	size int64
}

func attachmentKey(a Attachment) fileKey {
	size, _ := a.Size().Get()
	return fileKey{name: a.Name(), size: size}
}

func outgoingKey(a OutgoingAttachment) fileKey {
	return fileKey{name: a.Name(), size: a.Size()}
}

// filesMatch reports whether got is exactly kept plus additions, as multisets of
// name and length.
func filesMatch(kept []Attachment, additions []OutgoingAttachment, got []Attachment) bool {
	if len(got) != len(kept)+len(additions) {
		return false
	}
	want := make(map[fileKey]int, len(got))
	for _, file := range kept {
		want[attachmentKey(file)]++
	}
	for _, file := range additions {
		want[outgoingKey(file)]++
	}
	for _, file := range got {
		key := attachmentKey(file)
		if want[key] == 0 {
			return false
		}
		want[key]--
	}
	return true
}

// FilesMatchAdditions reports whether files is exactly additions, for a draft
// that was created with them.
func FilesMatchAdditions(additions []OutgoingAttachment, files []Attachment) bool {
	return filesMatch(nil, additions, files)
}

// LandedAdditions reports, for each addition, whether the files after a save
// that stopped early hold a file that the files before it did not, so the
// composer uploads only the rest on the next save. Each new file accounts for
// at most one addition.
func LandedAdditions(before, after []Attachment, additions []OutgoingAttachment) []bool {
	extra := make(map[fileKey]int, len(after))
	for _, file := range after {
		extra[attachmentKey(file)]++
	}
	for _, file := range before {
		extra[attachmentKey(file)]--
	}
	landed := make([]bool, len(additions))
	for i, addition := range additions {
		key := outgoingKey(addition)
		if extra[key] > 0 {
			extra[key]--
			landed[i] = true
		}
	}
	return landed
}

// SameFiles reports whether two lists hold the same files by name and length.
func SameFiles(a, b []Attachment) bool { return filesMatch(a, nil, b) }
