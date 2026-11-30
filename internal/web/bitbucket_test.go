package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestBitbucketCallbackRejectsUnexpectedHost ensures a browser return on an IDE
// hostname cannot claim state or cause the controller to contact the provider.
func TestBitbucketCallbackRejectsUnexpectedHost(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://ide.test/api/v1/git/bitbucket/authorization/callback?state=s&code=c", nil)
	w := httptest.NewRecorder()
	BitbucketCallback("https://management.test", nil).ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("callback(wrong host) = %d, want 400", w.Code)
	}
}

// TestBitbucketBrowserBinding verifies that consent completes only in the
// initiating browser even when a valid provider redirect is opened elsewhere.
func TestBitbucketBrowserBinding(t *testing.T) {
	request := httptest.NewRequest("GET", "https://management.test"+"/api/v1/git/bitbucket/authorization/callback", nil)
	const state = "legitimate-one-use-state"
	if bitbucketBrowserMatches(request, state) {
		t.Fatal("missing consent cookie matched")
	}
	w := httptest.NewRecorder()
	bitbucketConsentCookie(w, state, 600)
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("unexpected consent cookie attributes")
	}
	request.AddCookie(cookie)
	if !bitbucketBrowserMatches(request, state) || bitbucketBrowserMatches(request, "different-state") {
		t.Fatal("consent cookie did not match its own attempt exclusively")
	}
}
