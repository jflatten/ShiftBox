package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
)

// TestVSCodeSettings checks that invalid pastes and cross-origin requests cannot
// overwrite a developer's settings and that other accounts never receive them.
func TestVSCodeSettings(t *testing.T) {
	const origin = "https://management.test"
	db, now, owner, other := dotfilesFixture(t, origin)
	read, update := VSCodeSettingsHandlers(db, origin, func() time.Time { return now })
	request := func(h AuthorizedHandler, token, from, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(h.Route.Method, origin+"/api/v1/account/vscode-settings", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("Origin", from)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s settings = %d %s, want %d", h.Route.Method, w.Code, w.Body, want)
		}
		return strings.TrimSpace(w.Body.String())
	}
	const snippet = `{"[go]":{"editor.tabSize":4},"editor.minimap.enabled":false}`
	request(update, owner, origin, snippet, 200)
	for _, bad := range []string{"null", "[]", "42", `{"k":1,"k":2}`, `{"bad":}`, `{}{}`} {
		request(update, owner, origin, bad, 400)
	}
	request(update, owner, origin, `{"value":"`+strings.Repeat("x", 32768)+`"}`, 413)
	request(update, owner, "https://elsewhere.test", "{}", 403)
	for _, tc := range []struct{ token, want string }{{other, "{}"}, {owner, snippet}} {
		if got := request(read, tc.token, origin, "", 200); got != tc.want {
			t.Errorf("GET settings = %s, want %s", got, tc.want)
		}
	}
	request(update, owner, origin, "{}", 200)
	if got := request(read, owner, origin, "", 200); got != "{}" {
		t.Errorf("GET after clear = %s, want {}", got)
	}
}
