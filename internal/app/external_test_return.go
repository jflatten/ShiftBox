package app

import (
	"context"
	"strings"
)

// receiveDraftReturn may complete an in-memory test. The admin's original
// session must confirm the result on the management origin before it is saved.
func (f externalLogin) receiveDraftReturn(ctx context.Context, attempt externalAttempt, code string) {
	s := f.drafts
	if s == nil {
		return
	}
	s.mu.Lock()
	p := s.pending
	if p == nil || p.id != attempt.testID || p.processing || p.finished || !f.now().Before(p.expires) ||
		p.connector.DexID == "" || p.connector.BrokerID() != attempt.connectorID ||
		loginBinding("issuer", p.connector.Issuer) != attempt.issuerBinding {
		s.mu.Unlock()
		return
	}
	p.processing = true
	connector := p.connector
	s.mu.Unlock()

	account := ""
	passed := false
	if code != "" {
		verified, err := f.login.Provider.ExchangeExternal(ctx, f.login.Config, code, attempt.verifier, attempt.nonce, connector, attempt.startedAt)
		if err == nil {
			passed = true
			account = strings.TrimSpace(verified.Name)
			if account == "" {
				account = strings.TrimSpace(verified.Email)
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Saving an edit or starting another test during the exchange replaces this attempt.
	if s.pending == p && f.now().Before(p.expires) {
		p.account, p.passed, p.finished, p.processing = account, passed, true, false
	}
}
