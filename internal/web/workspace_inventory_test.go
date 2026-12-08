package web_test

import (
	"fmt"
	"net/url"
	"slices"
	"testing"

	"github.com/jflatten/ShiftBox/internal/web"
)

// TestInventoryOrderingAcrossPages checks that ties spanning a page retain a
// stable order and that filtered members cannot see another owner's inventory.
func TestInventoryOrderingAcrossPages(t *testing.T) {
	db := keepAliveDatabase(t)
	const otherOwner = "00000000-0000-4000-8000-000000000094"
	executeLifecycleFixture(t, db, `UPDATE users SET display_name='Morgan' WHERE id='user';
		INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
		VALUES('00000000-0000-4000-8000-000000000094','another@example.test','member','active','local','setup','now','now',1)`)
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n+200) }
	for n := 0; n < 56; n++ {
		cpu := 4
		if n%10 == 0 {
			cpu = 16
		}
		owner := "user"
		if n == 55 {
			owner = otherOwner
		}
		executeLifecycleFixture(t, db, `INSERT INTO workspaces(id,name,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
			repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,desired_state,observed_state,
			generation,ownership_marker,created_at,updated_at,version,last_activity_at)
			SELECT $1,$2,installation_id,$3,template_id,template_revision,platform_artifact_id,repository_url,devcontainer_path,
			$4,8192,16384,network_policy_snapshot_json,desired_state,observed_state,generation,$1,created_at,updated_at,version,$5
			FROM workspaces WHERE id=$6`, id(n), fmt.Sprintf("Build_%%%02d", 55-n), owner, cpu,
			[]any{"2026-11-13T10:15:00Z", "2026-11-13T10:15:00.1Z", nil}[n%3], lifecycleWorkspaceID)
	}
	principal, request := lifecycleReads(t, db)
	page := func(q string) lifecyclePage {
		t.Helper()
		var p lifecyclePage
		decodeLifecycleRead(t, request("?"+q), &p)
		return p
	}
	ids := func(p lifecyclePage) []string {
		var found []string
		for _, w := range p.Items {
			found = append(found, w.ID)
		}
		return found
	}
	// Activity ties include mixed fractional precision and a page boundary
	// inside the missing-activity bucket, which sorts last both ways.
	defaultOrder := page("name=Build&sortBy=activity")
	for _, direction := range []string{"asc", "desc"} {
		q := "name=Build&sortBy=activity&direction=" + direction
		p := page(q)
		if direction == "asc" && !slices.Equal(ids(defaultOrder), ids(p)) {
			t.Error("omitting the inventory direction must return the same first page as ascending order")
		}
		if len(p.Items) != 50 || p.NextCursor == nil {
			t.Fatalf("activity inventory %s = %d rows, cursor %v, want 50 and cursor", direction, len(p.Items), p.NextCursor)
		}
		got := append(ids(p), ids(page(q+"&cursor="+url.QueryEscape(*p.NextCursor)))...)
		buckets := []int{0, 1, 2}
		if direction == "desc" {
			buckets = []int{1, 0, 2}
		}
		var want []string
		for _, bucket := range buckets {
			for n := 0; n < 55; n++ {
				if n%3 == bucket {
					want = append(want, id(n))
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("activity inventory %s = %v, want %v", direction, got, want)
		}
	}
	filter := "name=" + url.QueryEscape("BUILD_%") + "&ownerName=OWNER%40example&lifecycleMode=settled&minMemory=8192&maxDisk=16384&sortBy=cpu&direction=desc"
	first := page(filter)
	if len(first.Items) != 50 || first.NextCursor == nil {
		t.Fatalf("inventory page = %d rows, cursor %v, want 50 with continuation", len(first.Items), first.NextCursor)
	}
	// The marker workspace may go away while the user is on the next page.
	executeLifecycleFixture(t, db, "DELETE FROM workspaces WHERE id=$1", first.Items[49].ID)
	second := page(filter + "&cursor=" + url.QueryEscape(*first.NextCursor))
	got := append(ids(first), ids(second)...)
	var want []string
	for _, high := range []bool{true, false} {
		for n := 0; n < 55; n++ {
			if (n%10 == 0) == high {
				want = append(want, id(n))
			}
		}
	}
	if !slices.Equal(got, want) || second.NextCursor != nil {
		t.Fatalf("sorted inventory = %v, want %v", got, want)
	}
	principal.User.Role = "administrator"
	byOwner := page("ownerName=ANOTHER&sortBy=name&direction=asc")
	if !slices.Equal(ids(byOwner), []string{id(55)}) {
		t.Errorf("admin filtered owner inventory = %v, want %s", ids(byOwner), id(55))
	}
	// A literal percent must not act as a wildcard against the unnamed row.
	if p := page("name=%25&minCpu=16&maxCpu=16"); len(p.Items) != 6 {
		t.Errorf("literal name and CPU filter returned %d rows, want 6", len(p.Items))
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"owner=" + otherOwner + "&activityFrom=2026-11-13T10:15:00.1Z&activityBefore=2026-11-13T10:15:00.2Z", 1},
		{"owner=" + otherOwner + "&activityBefore=2026-11-13T10:15:00.1Z", 0},
		{"owner=" + otherOwner + "&activityMissing=true", 0},
		{"owner=" + otherOwner + "&nextState=ready", 0},
		{"owner=" + otherOwner + "&lifecycleMode=transitioning", 0},
		{"name=Unnamed+workspace", 1},
	} {
		if got := len(page(tc.query).Items); got != tc.want {
			t.Errorf("GET workspace inventory %q = %d rows, want %d", tc.query, got, tc.want)
		}
	}
	if p := page(""); p.NextCursor == nil || !web.ValidUUID(*p.NextCursor) {
		t.Errorf("legacy next cursor = %v, want workspace UUID", p.NextCursor)
	}
}

// TestInventoryFilterValidation rejects invalid bounds, cursors, and unknown
// sort keys before they can change the shape of the database query.
func TestInventoryFilterValidation(t *testing.T) {
	_, request := lifecycleReads(t, keepAliveDatabase(t))
	// The API accepts a direction only. The database's null ordering is fixed.
	if got := request("?sortBy=activity&direction=asc+nulls+first").Code; got != 400 {
		t.Errorf("GET inventory with a null-order modifier = %d, want 400", got)
	}
	for _, q := range []string{"sortBy=created", "sortBy=cpu&direction=random", "sortBy=cpu&cursor=bad", "minCpu=-1", "maxMemory=1.5", "minDisk=10&maxDisk=9", "activityFrom=yesterday", "activityBefore=2026-11-01T00:00:00Z&activityFrom=2026-11-02T00:00:00Z", "activityMissing=unknown", "nextState=bogus", "lifecycleMode=bogus"} {
		if got := request("?" + q).Code; got != 400 {
			t.Errorf("GET /workspaces?%s = %d, want 400", q, got)
		}
	}
}

// Candidates beyond the first SQL page can enter a service filter. Changing
// a stopped row's eligibility also removes its action from the sorted results.
func TestInventoryServiceFilterBeforePagination(t *testing.T) {
	db := keepAliveDatabase(t)
	executeLifecycleFixture(t, db, `WITH RECURSIVE offsets(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM offsets WHERE n<56)
		INSERT INTO workspaces(id,name,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
			repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,desired_state,observed_state,
			generation,ownership_marker,provider_instance_id,created_at,updated_at,version)
		SELECT printf('00000000-0000-4000-8000-%012d',n+200),printf('Workspace %02d',n),installation_id,owner_user_id,
			template_id,template_revision,platform_artifact_id,repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
			'stopped','stopped',generation,printf('fixture-%d',n),CASE WHEN n>=51 THEN printf('vm-%d',n) END,created_at,updated_at,version
			FROM workspaces CROSS JOIN offsets`)
	_, request := lifecycleReads(t, db)
	var p lifecyclePage
	decodeLifecycleRead(t, request("?service=ssh&sortBy=services"), &p)
	if len(p.Items) != 6 || p.NextCursor != nil || p.Items[0].ID != "00000000-0000-4000-8000-000000000251" {
		t.Fatalf("SSH-filtered inventory = %+v, want six eligible stopped rows beyond original first page", p)
	}
	executeLifecycleFixture(t, db, "UPDATE workspaces SET provider_instance_id=NULL WHERE id=$1", p.Items[0].ID)
	decodeLifecycleRead(t, request("?service=ssh&sortBy=services"), &p)
	if len(p.Items) != 5 {
		t.Fatalf("SSH filter after VM removal = %d, want five rows", len(p.Items))
	}
	decodeLifecycleRead(t, request("?sortBy=services&direction=desc"), &p)
	if len(p.Items) != 50 || p.NextCursor == nil || p.Items[0].ID != "00000000-0000-4000-8000-000000000252" {
		t.Fatalf("descending service page = %+v, want available first and a cursor", p)
	}
	var last lifecyclePage
	decodeLifecycleRead(t, request("?sortBy=services&direction=desc&cursor="+url.QueryEscape(*p.NextCursor)), &last)
	if len(last.Items) != 7 || last.NextCursor != nil {
		t.Fatalf("service continuation = %+v, want last seven rows", last)
	}
}
