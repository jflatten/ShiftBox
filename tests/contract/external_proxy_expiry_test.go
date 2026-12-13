package contract_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestExternalDeadlineClosesIDEAndPreview follows both real origin exchanges and keeps
// their streams open through session expiry while a concurrent local session retains entry.
func TestExternalDeadlineClosesIDEAndPreview(t *testing.T) {
	f := newServiceAPIFixture(t)
	f.prepare(t)
	ctx := t.Context()
	f.exec(t, "UPDATE workspaces SET preview_ports_json='[8080]' WHERE id=$1", f.id)
	session, token, err := auth.NewSession(uuid.NewString(), "member", "normal", f.now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	expiry := f.now.Add(150 * time.Millisecond)
	session.ExpiresAt = expiry
	upstream := f.now
	session.AuthMethod, session.BindingID, session.ExternalAuthorizedAt = "external", uuid.NewString(), &upstream
	if err := database.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		store := auth.NewStore(f.db)
		if err := store.BindIdentity(ctx, tx, auth.IdentityBinding{ID: session.BindingID, UserID: "member", Issuer: "https://issuer.test", Subject: "stable", ConnectorID: "company", LinkedBy: "owner", LinkedAt: f.now}); err != nil {
			return err
		}
		return store.SaveSession(ctx, tx, session)
	}); err != nil {
		t.Fatal(err)
	}
	hosts, err := config.NewServiceHosts(f.origin, "{workspace}.ide.test", "{service}--{workspace}.preview.test")
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return f.now }
	entry := web.WorkspaceEntryGrantHandler(f.db, f.origin, clock, hosts, f.monitor)
	forwarded := make(chan string, 2)
	proxyHandler := web.ServiceProxyHandler(f.db, hosts, &proxy.Registry{}, clock, func(w http.ResponseWriter, r *http.Request, _ string, _ int64, service, _ string) {
		forwarded <- service
		<-r.Context().Done()
	}, f.monitor)
	grant := func(service, token string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", f.origin+"/api/v1/workspaces/"+f.id+"/entry-grants", strings.NewReader(`{"service":"`+service+`"}`))
		r.SetPathValue("workspaceId", f.id)
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Origin", f.origin)
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		entry.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s grant status=%d, want %d: %s", service, w.Code, want, w.Body)
		}
		var result struct{ ExchangeURL string }
		if want == 201 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result.ExchangeURL
	}
	ended := make(chan string, 2)
	type serviceCookie struct {
		host   string
		cookie *http.Cookie
	}
	var issued []serviceCookie
	for _, service := range []string{"ide", "preview-8080"} {
		exchange := httptest.NewRecorder()
		proxyHandler.ServeHTTP(exchange, httptest.NewRequest("GET", grant(service, token, 201), nil))
		cookies := exchange.Result().Cookies()
		if exchange.Code != 200 || len(cookies) != 1 {
			t.Fatalf("%s exchange=%d/%d cookies, want 200/1", service, exchange.Code, len(cookies))
		}
		host, err := hosts.ServiceAuthority(f.id, service)
		if err != nil {
			t.Fatal(err)
		}
		issued = append(issued, serviceCookie{host, cookies[0]})
		r := httptest.NewRequestWithContext(ctx, "GET", "https://"+host+"/stream", nil)
		r.AddCookie(cookies[0])
		go func() { proxyHandler.ServeHTTP(httptest.NewRecorder(), r); ended <- service }()
	}
	for range issued {
		select {
		case <-forwarded:
		case <-time.After(3 * time.Second):
			t.Fatal("authorized service did not forward")
		}
		select {
		case <-ended:
		case <-time.After(3 * time.Second):
			t.Fatal("session expiry left an established service connection open")
		}
	}
	f.now = expiry
	for _, s := range issued {
		r := httptest.NewRequest("GET", "https://"+s.host+"/", nil)
		r.AddCookie(s.cookie)
		w := httptest.NewRecorder()
		proxyHandler.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("existing %s cookie after expiry = %d, want 403", s.host, w.Code)
		}
	}
	for _, service := range []string{"ide", "preview-8080"} {
		grant(service, token, 401)
		grant(service, f.token, 201)
	}
}
