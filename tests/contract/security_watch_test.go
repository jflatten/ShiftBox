package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/guest"
)

// A sleeping authenticated watch sees only the latest committed assignment.
// An earlier valid URL must stop working as soon as the desired revision changes.
func TestSecurityWatchAssignment(t *testing.T) {
	g := newSecurityGuest(t)
	const body = `{"generation":1,"protocolVersion":"1","guestRelease":"current","activeRevision":0,"engineVersion":"0.45.2","catalogVersion":"1","tools":["Edit","Write"],"actions":["deny","ask"]}`
	var header guest.RuntimeOffer
	if json.Unmarshal(g.post(t, "watch", body, 200), &header) != nil || header.Revision != 1 || len(header.Rules) > 0 || len(header.Agent) > 0 {
		t.Fatal("watch must return only the assigned identity")
	}
	g.post(t, "watch", strings.Replace(body, "0.45.2", "0.44.0", 1), 409)
	bundle := func(rev, gen string, want int) {
		t.Helper()
		res, err := g.client.Get(g.url + "bundle/" + rev + "?generation=" + gen + "&guestRelease=current&protocolVersion=1")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("bundle %s status %d, want %d", rev, res.StatusCode, want)
		}
		if want == 200 {
			var b guest.RuntimeOffer
			if json.NewDecoder(res.Body).Decode(&b) != nil || len(b.Rules) != 3 || len(b.Agent) != 2 || b.Generation != 1 || b.Digest != header.Digest {
				t.Fatal("wrong bundle")
			}
		}
	}
	bundle("1", "1", 200)
	bundle("1", "2", 409)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", g.url+"watch", strings.NewReader(strings.Replace(body, `"activeRevision":0`, `"activeRevision":1`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan int64, 1)
	go func() {
		var changed guest.RuntimeOffer
		if res, e := g.client.Do(req); e == nil {
			defer res.Body.Close()
			if res.StatusCode == 200 {
				_ = json.NewDecoder(res.Body).Decode(&changed)
			}
		}
		result <- changed.Revision
	}()
	select {
	case <-result:
		t.Fatal("watch returned without a change")
	case <-time.After(100 * time.Millisecond):
	}
	g.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at) SELECT workspace_id,generation,2,'enforce',snapshot_id,'updating',issued_at FROM security_deployments WHERE revision=1`)
	guest.NotifySecurity(g.db)
	if rev := <-result; rev != 2 {
		t.Fatalf("watch returned revision %d", rev)
	}
	bundle("1", "1", 409)
	bundle("2", "1", 200)
	// A delayed acknowledgement from before reconnect cannot confirm the new pair.
	g.post(t, "status", securityStatus, http.StatusConflict)
	g.count(t, "security_deployments WHERE revision=2 AND status='updating' AND confirmed_revision IS NULL", 1)
}
