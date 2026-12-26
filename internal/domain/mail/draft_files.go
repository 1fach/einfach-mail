package mail

import (
	"cmp"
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

// fileKey identifies a server file by name and length. Both sides of a match
// come from the server, so the lengths are the same kind of number.
type fileKey struct {
	name string
	size int64
}

func attachmentKey(a Attachment) fileKey {
	size, _ := a.Size().Get()
	return fileKey{name: a.Name(), size: size}
}

// subtractFiles returns the files of got that are not in drop, matching by
// name and length, and whether every file of drop was found in got. The rest
// is the same whether or not all of drop matched.
func subtractFiles(got, drop []Attachment) (rest []Attachment, allMatched bool) {
	pending := make(map[fileKey]int, len(drop))
	for _, file := range drop {
		pending[attachmentKey(file)]++
	}
	rest = make([]Attachment, 0, len(got))
	for _, file := range got {
		key := attachmentKey(file)
		if pending[key] > 0 {
			pending[key]--
			continue
		}
		rest = append(rest, file)
	}
	for _, left := range pending {
		if left > 0 {
			return rest, false
		}
	}
	return rest, true
}

// filesMatch reports whether got is kept plus additions. Kept files come from
// the server, so they match by name and length. An uploaded file is read back
// with the size the server keeps for it. Exchange and Graph report the MAPI
// attachment size, the sum of all properties of the attachment, so it is the
// uploaded length or more. A file matches an addition of the same name whose
// length is no larger than the size reported, and a shorter file never does.
func filesMatch(kept []Attachment, additions []OutgoingAttachment, got []Attachment) bool {
	if len(got) != len(kept)+len(additions) {
		return false
	}
	extra, ok := subtractFiles(got, kept)
	if !ok {
		return false
	}
	byName := make(map[string][]int64, len(extra))
	for _, file := range extra {
		size, known := file.Size().Get()
		if !known || size <= 0 {
			return false
		}
		byName[file.Name()] = append(byName[file.Name()], size)
	}
	wanted := make(map[string][]int64, len(additions))
	for _, file := range additions {
		wanted[file.Name()] = append(wanted[file.Name()], file.Size())
	}
	if len(byName) != len(wanted) {
		return false
	}
	for name, sizes := range byName {
		lengths := wanted[name]
		if len(lengths) != len(sizes) {
			return false
		}
		slices.Sort(sizes)
		slices.Sort(lengths)
		for i := range sizes {
			if sizes[i] < lengths[i] {
				return false
			}
		}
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
	return attributeNewFiles(newFilesSince(before, after), additions)
}

// newFilesSince returns the files of after that before did not hold. Files
// already there are taken off first by ID, name and length, then by name and
// length alone for a server that renumbers its IDs. A file of before that is
// gone from after, because the save removed it, takes nothing off.
func newFilesSince(before, after []Attachment) []Attachment {
	type idKey struct {
		id AttachmentID
		fileKey
	}
	keyOf := func(a Attachment) idKey { return idKey{id: a.ID(), fileKey: attachmentKey(a)} }
	known := make(map[idKey]int, len(before))
	for _, file := range before {
		known[keyOf(file)]++
	}
	var unmatched []Attachment
	for _, file := range after {
		if key := keyOf(file); known[key] > 0 {
			known[key]--
			continue
		}
		unmatched = append(unmatched, file)
	}
	var unseen []Attachment
	for _, file := range before {
		if key := keyOf(file); known[key] > 0 {
			known[key]--
			unseen = append(unseen, file)
		}
	}
	fresh, _ := subtractFiles(unmatched, unseen)
	return fresh
}

// attributeNewFiles credits each new file, smallest first, to the unmatched
// addition of its name with the largest length that its size can hold. The
// size is a lower bound, so a truncated large upload cannot be told from a
// smaller addition of the same name.
func attributeNewFiles(fresh []Attachment, additions []OutgoingAttachment) []bool {
	slices.SortStableFunc(fresh, func(a, b Attachment) int {
		x, _ := a.Size().Get()
		y, _ := b.Size().Get()
		return cmp.Compare(x, y)
	})
	landed := make([]bool, len(additions))
	for _, file := range fresh {
		size, _ := file.Size().Get()
		best := -1
		for i, addition := range additions {
			if landed[i] || addition.Name() != file.Name() || addition.Size() > size {
				continue
			}
			if best < 0 || addition.Size() > additions[best].Size() {
				best = i
			}
		}
		if best >= 0 {
			landed[best] = true
		}
	}
	return landed
}

// SameFiles reports whether two lists hold the same files by name and length.
func SameFiles(a, b []Attachment) bool { return filesMatch(a, nil, b) }
