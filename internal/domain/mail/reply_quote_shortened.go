package mail

// Shortened says whether a reply that quotes q ends the quote with the cut
// marker, however little the person types. It is true for an original the
// application already cut, and for one that does not fit the quote's budget in
// the plain part or in the HTML part. A reply with a long typed part may be
// cut when this is false, because the typed text takes some of the budget.
func (q ReplyQuote) Shortened() bool {
	_, plainCut, err := q.composePlain("")
	if err != nil {
		return false
	}
	_, htmlCut, err := q.composeHTML("")
	return plainCut || (err == nil && htmlCut)
}
