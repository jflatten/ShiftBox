package contract_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"encoding/json"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestIDEHumanActivity requires current IDE authority and a same-origin input
// notification. Script loads, idle connections, previews and revoked cookies cannot renew inactivity.
func TestIDEHumanActivity(t *testing.T) {
	f := newServiceAPIFixture(t)
	f.prepare(t)
	db, now, id := f.db, f.now, f.id
	exec := func(query string, args ...any) { t.Helper(); f.exec(t, query, args...) }
	exec("UPDATE workspaces SET preview_ports_json='[8080]' WHERE id=$1", id)
	hosts, err := config.NewServiceHosts("https://management.test", "{workspace}.ide.test", "{service}--{workspace}.preview.test")
	if err != nil {
		t.Fatal(err)
	}
	forwarded := 0
	service := web.ServiceProxyHandler(db, hosts, &proxy.Registry{}, func() time.Time { return now }, func(w http.ResponseWriter, _ *http.Request, _ string, _ int64, _, _ string) {
		forwarded++
		w.WriteHeader(204)
	}, f.monitor)
	entry := web.WorkspaceEntryGrantHandler(db, f.origin, func() time.Time { return now }, hosts, f.monitor)
	issue := func(name string) (string, *http.Cookie) {
		t.Helper()
		origin := "https://" + id + ".ide.test"
		if name != "ide" {
			origin = "https://" + name + "--" + id + ".preview.test"
		}
		req := httptest.NewRequest(http.MethodPost, f.origin+"/api/v1/workspaces/"+id+"/entry-grants", strings.NewReader(`{"service":"`+name+`"}`))
		req.SetPathValue("workspaceId", id)
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: f.token})
		req.Header.Set("Origin", f.origin)
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(f.token))
		w := httptest.NewRecorder()
		entry.ServeHTTP(w, req)
		var grant struct{ ExchangeURL string }
		if err := json.Unmarshal(w.Body.Bytes(), &grant); err != nil || w.Code != 201 {
			t.Fatalf("entry grant = %d %s %v", w.Code, w.Body, err)
		}
		response := httptest.NewRecorder()
		service.ServeHTTP(response, httptest.NewRequest("GET", grant.ExchangeURL, nil))
		cookies := response.Result().Cookies()
		if response.Code != 200 || len(cookies) != 1 {
			t.Fatalf("entry=%d, cookies=%d, want 200 and one cookie", response.Code, len(cookies))
		}
		return origin, cookies[0]
	}
	origin, cookie := issue("ide")
	request := func(method, path, from, header string, cookie *http.Cookie, want int) {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader("{}"))
		if from != "" {
			req.Header.Set("Origin", from)
		}
		if header != "" {
			req.Header.Set("X-ShiftBox-Activity", header)
		}
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		service.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("%s %s =%d %s, want %d", method, path, response.Code, response.Body, want)
		}
	}
	request("GET", proxy.HumanActivityScriptPath, "", "", cookie, 200)
	request("POST", proxy.HumanActivityPath, origin, "", cookie, 403)
	request("POST", proxy.HumanActivityPath, "https://other.test", "input", cookie, 403)
	request("POST", proxy.HumanActivityPath, origin, "input", nil, 403)
	var activity sql.NullString
	if err := db.QueryRow("SELECT last_activity_at FROM workspaces WHERE id=$1", id).Scan(&activity); err != nil || activity.Valid {
		t.Fatalf("noninput activity=%v (%v), want unset", activity, err)
	}
	request("POST", proxy.HumanActivityPath, origin, "input", cookie, 204)
	if err := db.QueryRow("SELECT last_activity_at FROM workspaces WHERE id=$1", id).Scan(&activity); err != nil || activity.String != now.Format(time.RFC3339Nano) {
		t.Fatalf("human activity=%v (%v), want controller receipt", activity, err)
	}
	if forwarded != 0 {
		t.Errorf("activity forwarded=%d, want zero", forwarded)
	}
	previewOrigin, previewCookie := issue("preview-8080")
	savedOrigin := origin
	origin = previewOrigin
	request("POST", proxy.HumanActivityPath, origin, "input", previewCookie, 404)
	origin = savedOrigin
	exec("UPDATE sessions SET revoked_at=$1 WHERE id='launch-session'", now.Format(time.RFC3339Nano))
	request("POST", proxy.HumanActivityPath, origin, "input", cookie, 403)
}
