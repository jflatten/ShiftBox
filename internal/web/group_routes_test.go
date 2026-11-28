package web_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestGroupAdministration proves the same versioned group survives reload, a
// rejected membership edit rolls back, and only administrators can change it.
func TestGroupAdministration(t *testing.T) {
	const first = "00000000-0000-4000-8000-000000000101"
	const second = "00000000-0000-4000-8000-000000000102"
	const absent = "00000000-0000-4000-8000-000000000103"

	db := keepAliveDatabase(t)
	session, principal, token := sessionHandlerFixture(t)
	store := auth.NewStore(db)
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		for _, id := range []string{first, second} {
			user := auth.User{ID: id, PrimaryEmail: id + "@example.test", MembershipState: "active", CredentialMode: "local", Role: "member"}
			if _, err := store.CreateUser(t.Context(), tx, user, "user", session.Now()); err != nil {
				return err
			}
		}
		return store.SaveSession(t.Context(), tx, principal.Session)
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for _, handler := range web.GroupHandlers(db, session.Origin, session.Now) {
		mux.Handle(handler.Route.Method+" /api/v1"+handler.Route.Path, &handler)
	}
	request := func(method, id, body, version string, want int) *httptest.ResponseRecorder {
		t.Helper()
		url := session.Origin + "/api/v1/admin/groups"
		if id != "" {
			url += "/" + id
		}
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		req.Header.Set("Origin", session.Origin)
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		if version != "" {
			req.Header.Set("If-Match", version)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s with %s = %d %s, want %d", method, url, body, res.Code, res.Body.String(), want)
		}
		return res
	}
	type group struct {
		ID        string
		Name      string
		MemberIDs []string
		Version   int64
	}
	read := func() []group {
		t.Helper()
		var data struct{ Items []group }
		if err := json.Unmarshal(request("GET", "", "", "", 200).Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Items
	}
	body := fmt.Sprintf(`{"name":"  Engineers  ","memberIds":[%q,%q]}`, first, second)
	request("GET", "", "", "", 403)
	request("POST", "", body, "", 403)
	request("PUT", absent, body, `"1"`, 403)
	request("DELETE", absent, "", `"1"`, 403)
	if _, err := db.Exec("UPDATE users SET role='administrator' WHERE id='user'"); err != nil {
		t.Fatal(err)
	}
	var created group
	if err := json.Unmarshal(request("POST", "", body, "", 201).Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !web.ValidUUID(created.ID) {
		t.Fatalf("createGroup ID = %q, want a UUID", created.ID)
	}
	request("POST", "", strings.Replace(body, "Engineers", "ENGINEERS", 1), "", 409)
	for _, invalid := range []string{
		`{"name":"Engineers","memberIds":[]}`,
		fmt.Sprintf(`{"name":" ","memberIds":[%q]}`, first),
		fmt.Sprintf(`{"name":%q,"memberIds":[%q]}`, strings.Repeat("x", 121), first),
		fmt.Sprintf(`{"name":"Other","memberIds":[%q,%q]}`, first, first),
		fmt.Sprintf(`{"name":"Other","memberIds":[%q,%q]}`, first, absent),
	} {
		request("PUT", created.ID, invalid, `"1"`, 400)
	}
	current := read()
	if len(current) != 1 || current[0].Name != "Engineers" || current[0].Version != 1 || !slices.Equal(current[0].MemberIDs, []string{first, second}) {
		t.Fatalf("listGroups after invalid edits = %+v, want Engineers with original members and version", current)
	}
	if _, err := db.Exec("UPDATE users SET membership_state='disabled' WHERE id=$1", second); err != nil {
		t.Fatal(err)
	}
	request("PUT", created.ID, strings.Replace(body, "Engineers", "Product", 1), `"1"`, 200)
	request("PUT", created.ID, fmt.Sprintf(`{"name":"Product","memberIds":[%q]}`, first), `"2"`, 200)
	request("PUT", created.ID, body, `"3"`, 400)
	request("PUT", created.ID, body, `"1"`, 412)
	request("DELETE", created.ID, "", "", 428)
	request("DELETE", created.ID, "", `"2"`, 412)
	current = read()
	if len(current) != 1 || current[0].Name != "Product" || current[0].Version != 3 || !slices.Equal(current[0].MemberIDs, []string{first}) {
		t.Fatalf("listGroups after stale edits = %+v, want Product with one member at version 3", current)
	}
	request("DELETE", created.ID, "", `"3"`, 204)
	if got := read(); len(got) != 0 {
		t.Errorf("listGroups after delete = %+v, want empty", got)
	}
	request("DELETE", created.ID, "", `"3"`, 404)
	var events, members int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM audit_events WHERE resource_type='group' AND resource_id=$1), (SELECT count(*) FROM user_group_members WHERE group_id=$1)", created.ID).Scan(&events, &members); err != nil || events != 4 || members != 0 {
		t.Errorf("audit and memberships after deletion = %d,%d,%v, want 4,0,nil", events, members, err)
	}
}
