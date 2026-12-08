package guest

import (
	"strings"
	"testing"
)

// A delayed acknowledgement from a previous dispatch or retained primary must
// never schedule extensions against the container of a later startup.
func TestBrowserVerificationMatchesLocalReceipt(t *testing.T) {
	const opID = "abababab-0000-4000-8000-000000000001"
	id := strings.Repeat("c", 64)
	op := &localOperation{guestDispatch: guestDispatch{ID: opID, Generation: 2, Version: 3, Command: ensureDevelopmentCommand},
		Phase: localWaitReached, Connection: containerConnection{ID: id}}
	ack := BrowserVerification(opID, 3, 2, id)
	if !browserVerificationMatches(ack, op) {
		t.Fatal("browserVerificationMatches(current receipt) = false, want true")
	}
	for _, other := range []string{"", BrowserVerification(opID, 2, 2, id), BrowserVerification(opID, 3, 1, id),
		BrowserVerification(opID, 3, 2, strings.Repeat("d", 64)), BrowserVerification("abababab-0000-4000-8000-000000000002", 3, 2, id)} {
		if browserVerificationMatches(other, op) {
			t.Fatalf("browserVerificationMatches(%q) = true, want obsolete proof rejected", other)
		}
	}
}
