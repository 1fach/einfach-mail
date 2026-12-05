package provider

// RememberedChangeKey returns the ChangeKey the active session remembers for
// an item, or "" when it remembers none.
func (p *Provider) RememberedChangeKey(itemID string) string {
	p.mu.RLock()
	session := p.active
	p.mu.RUnlock()
	if session == nil {
		return ""
	}
	return session.itemChangeKey(itemID)
}
