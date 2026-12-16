package guest

import (
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
)

// Commit notifications only shorten the wait. Data always comes from a
// fresh transaction, including when another controller issued the change.
type watchKey struct {
	db        *sql.DB
	workspace string
}

var watches = struct {
	sync.Mutex
	signals map[*sql.DB]chan struct{}
	counts  map[watchKey]int
}{signals: make(map[*sql.DB]chan struct{}), counts: make(map[watchKey]int)}

func NotifySecurity(db *sql.DB) {
	watches.Lock()
	defer watches.Unlock()
	if ch := watches.signals[db]; ch != nil {
		close(ch)
		delete(watches.signals, db)
	}
}

func subscribe(k watchKey) (<-chan struct{}, error) {
	watches.Lock()
	defer watches.Unlock()
	if watches.counts[k] >= 2 {
		return nil, security.ErrConflict
	}
	watches.counts[k]++
	if watches.signals[k.db] == nil {
		watches.signals[k.db] = make(chan struct{})
	}
	return watches.signals[k.db], nil
}

func unsubscribe(k watchKey) {
	watches.Lock()
	defer watches.Unlock()
	watches.counts[k]--
	if watches.counts[k] == 0 {
		delete(watches.counts, k)
	}
	for other := range watches.counts {
		if other.db == k.db {
			return
		}
	}
	delete(watches.signals, k.db)
}

func desiredOffer(ctx context.Context, tx *sql.Tx, c Contact, full bool) (*RuntimeOffer, error) {
	o := RuntimeOffer{Generation: c.Generation}
	var runtime, agent string
	err := tx.QueryRowContext(ctx, `SELECT d.revision,d.mode,COALESCE(s.repository,''),COALESCE(s.commit_id,''),COALESCE(s.label,''),COALESCE(s.digest,''),
 CASE WHEN $3 THEN COALESCE(s.runtime_json,'[]') ELSE '[]' END, CASE WHEN $3 THEN COALESCE(s.agent_json,'[]') ELSE '[]' END
 FROM security_deployments d LEFT JOIN security_snapshots s ON s.id=d.snapshot_id
 WHERE d.workspace_id=$1 AND d.generation=$2 AND (SELECT rollout_held FROM security_settings WHERE singleton=1)=0
 ORDER BY d.revision DESC LIMIT 1`, c.WorkspaceID, c.Generation, full).Scan(&o.Revision, &o.Mode, &o.Repository, &o.Commit, &o.Label, &o.Digest, &runtime, &agent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if full && o.Commit != "" {
		if json.Unmarshal([]byte(runtime), &o.Rules) != nil || json.Unmarshal([]byte(agent), &o.Agent) != nil {
			return nil, security.ErrConflict
		}
	}
	return &o, nil
}

func (e *Enrollment) InitialSecurity(ctx context.Context, c Contact, now time.Time) (offer *RuntimeOffer, err error) {
	err = database.Transaction(ctx, e.db, func(tx *sql.Tx) error {
		if err := security.EnsureDeployment(ctx, tx, c.WorkspaceID, c.Generation, now); err != nil {
			return err
		}
		// This release advertises the same catalog on initial poll and watch.
		_, err := tx.ExecContext(ctx, `INSERT INTO security_coverage(workspace_id,generation,source,status,engine_version,catalog_version,tools_json,actions_json)
 VALUES($1,$2,'falco','unverified','0.45.2','1','["Edit","Write"]','["deny","ask"]')
 ON CONFLICT(workspace_id,generation,source) DO UPDATE SET engine_version=excluded.engine_version,catalog_version=excluded.catalog_version,tools_json=excluded.tools_json,actions_json=excluded.actions_json
 WHERE COALESCE(security_coverage.engine_version,'')<>'0.45.2' OR COALESCE(security_coverage.catalog_version,'')<>'1'`, c.WorkspaceID, c.Generation)
		if err != nil {
			return err
		}
		var readErr error
		offer, readErr = desiredOffer(ctx, tx, c, true)
		return readErr
	})
	return
}

func (e *Enrollment) WatchAssignment(ctx context.Context, leaf *x509.Certificate, now func() time.Time, generation, active, revision int64) (*RuntimeOffer, error) {
	ref, err := e.verifiedGuestRef(leaf, now())
	if err != nil {
		return nil, err
	}
	if generation != ref.Generation {
		return nil, security.ErrConflict
	}
	k := watchKey{e.db, ref.WorkspaceID}
	ch, err := subscribe(k)
	if err != nil {
		return nil, err
	}
	defer unsubscribe(k)
	for attempt := 0; ; attempt++ {
		var offer *RuntimeOffer
		err = database.Transaction(ctx, e.db, func(tx *sql.Tx) error {
			c, err := e.authenticate(ctx, tx, leaf, now(), false)
			if err != nil {
				return err
			}
			if c.Generation != generation || c.DesiredState != "running" {
				return security.ErrConflict
			}
			offer, err = desiredOffer(ctx, tx, c, revision > 0)
			return err
		})
		if err != nil {
			return nil, err
		}
		if revision > 0 {
			if offer == nil || offer.Revision != revision {
				return nil, security.ErrConflict
			}
			return offer, nil
		}
		if offer != nil && offer.Revision > active {
			return offer, nil
		}
		if attempt > 0 {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ch:
		case <-time.After(20 * time.Second):
		}
	}
}

// WatchSecurity runs independently of lifecycle polling. Reconnecting sends
// the locally committed revision so a missed signal cannot strand the guest.
func WatchSecurity(ctx context.Context, client *http.Client, endpoint, protocol, release string, generation int64, active func() int64, apply func(context.Context, RuntimeOffer) error) error {
	base := guestDiagnosticEndpoint(endpoint, SecurityPath+"watch")
	if base == "" || client == nil {
		return errSecurityReport
	}
	transport := *client
	transport.Timeout = 25 * time.Second
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	fetch := func(method, target string, body []byte, limit int64) (*RuntimeOffer, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		if err != nil {
			return nil, errSecurityReport
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := transport.Do(req)
		if err != nil {
			return nil, errSecurityReport
		}
		defer res.Body.Close()
		if res.StatusCode == 204 && method == "POST" {
			return nil, nil
		}
		if res.StatusCode != 200 {
			return nil, errSecurityReport
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		var o RuntimeOffer
		if err != nil || int64(len(raw)) > limit || json.Unmarshal(raw, &o, json.RejectUnknownMembers(true)) != nil || o.Generation != generation || o.Revision < 1 {
			return nil, errSecurityReport
		}
		return &o, nil
	}
	query := url.Values{"protocolVersion": {protocol}, "guestRelease": {release}, "generation": {strconv.FormatInt(generation, 10)}}.Encode()
	delay := time.Second
	for ctx.Err() == nil {
		current := active()
		body, _ := json.Marshal(map[string]any{"protocolVersion": protocol, "guestRelease": release, "generation": generation, "activeRevision": current, "engineVersion": "0.45.2", "catalogVersion": "1", "tools": []string{"Edit", "Write"}, "actions": []string{"deny", "ask"}})
		h, err := fetch("POST", base, body, 8192)
		if err == nil && h == nil {
			delay = time.Second
			continue
		}
		if err == nil && h.Revision > current {
			target := guestDiagnosticEndpoint(endpoint, SecurityPath+"bundle/"+strconv.FormatInt(h.Revision, 10)) + "?" + query
			b, err := fetch("GET", target, nil, 2<<20)
			if err == nil && b.Revision == h.Revision && b.Mode == h.Mode && b.Commit == h.Commit && b.Repository == h.Repository && b.Label == h.Label && b.Digest == h.Digest && apply(ctx, *b) == nil {
				delay = time.Second
				continue
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(15*time.Second, 2*delay)
	}
	return ctx.Err()
}
