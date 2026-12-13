package app

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

// PrimaryServices connects committed workspace intent and authenticated guest
// changes to the controller's one shared set of route checks.
type PrimaryServices struct {
	Monitor       *workspace.ServiceMonitor
	db            *sql.DB
	tunnelBinding func(string, int64) uint64
	now           func() time.Time
	mu            sync.Mutex
	peers         map[string]startupPeer
}

type startupPeer struct {
	generation     int64
	negotiated     bool
	browserFailure string
}

func newPrimaryServices(db *sql.DB, tunnels *proxy.Tunnels, hosts *config.ServiceHosts, now func() time.Time, logs *workspacelog.Store) *PrimaryServices {
	p := &PrimaryServices{db: db, tunnelBinding: tunnels.Binding, now: now, peers: make(map[string]startupPeer)}
	p.Monitor = workspace.NewServiceMonitor(func(ctx context.Context, b workspace.ServiceBinding, service string) workspace.ServiceProof {
		host, err := hosts.ServiceAuthority(b.WorkspaceID, "ide")
		if err != nil {
			return workspace.ServiceProof{Failure: "The workspace IDE address is invalid."}
		}
		proof := web.ProbePrimaryService(ctx, tunnels, b, service, host, !b.EarlyReceipt)
		if !proof.Available && proof.Failure == "" {
			return proof
		}
		current, err := workspace.ReadServiceStartup(ctx, db, b.WorkspaceID, now())
		if err != nil || !current.Probeable || current.OperationID != b.OperationID || current.PrimaryID != b.PrimaryID ||
			current.Generation != b.Generation || current.DispatchVersion != b.DispatchVersion || current.ManualStopVersion != b.ManualStopVersion ||
			tunnels.Binding(b.WorkspaceID, b.Generation) != b.TunnelID || service == workspace.ServiceClaude && !current.ClaudeEnabled {
			return workspace.ServiceProof{}
		}
		logServiceProof(logs, b, service, proof)
		return proof
	})
	return p
}

// Refresh re-reads committed state even when events from concurrent writers
// arrive out of order. No monitor lock is acquired inside a DB transaction.
func (p *PrimaryServices) Refresh(ctx context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.refresh(ctx, id)
	return err
}

func (p *PrimaryServices) refresh(ctx context.Context, id string) (workspace.ServiceStartup, error) {
	s, err := workspace.ReadServiceStartup(ctx, p.db, id, p.now())
	if err != nil || s.WorkspaceID == "" {
		p.Monitor.Remove(id)
		delete(p.peers, id)
		return s, err
	}
	peer := p.peers[id]
	s.EarlyReceipt = peer.generation == s.Generation && peer.negotiated
	receipt := guest.BrowserVerification(s.OperationID, s.DispatchVersion, s.Generation, s.PrimaryID)
	if s.EarlyReceipt && receipt != "" && peer.browserFailure == receipt {
		s.BrowserFailure = "VS Code could not start. Review the workspace setup log."
	}
	s.TunnelID = p.tunnelBinding(id, s.Generation)
	// A retained tunnel may reconnect first on controller restart. Select the
	// previous guest's fallback only after an authenticated poll identifies it.
	s.Probeable = s.Probeable && s.TunnelID != 0 && peer.generation == s.Generation
	p.Monitor.Update(s)
	return s, nil
}

func (p *PrimaryServices) polled(ctx context.Context, c guest.Contact, report guest.PollReport) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.peers[c.WorkspaceID] = startupPeer{generation: c.Generation, negotiated: report.EarlyReceipt, browserFailure: report.BrowserFailure}
	s, err := p.refresh(ctx, c.WorkspaceID)
	if err != nil || !s.EarlyReceipt || !s.Probeable {
		return "", err
	}
	o := p.Monitor.Snapshot(c.WorkspaceID)[workspace.ProbeCodeServer]
	if o.State != workspace.ServiceAvailable || o.ServiceBinding != s.ServiceBinding {
		return "", nil
	}
	return guest.BrowserVerification(s.OperationID, s.DispatchVersion, s.Generation, s.PrimaryID), nil
}

func (p *PrimaryServices) restore(ctx context.Context) error {
	rows, err := p.db.QueryContext(ctx, "SELECT id FROM workspaces WHERE desired_state='running'")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		if err := p.Refresh(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// Announce only a checked route for the current primary, once per operation.
func logServiceProof(logs *workspacelog.Store, b workspace.ServiceBinding, service string, proof workspace.ServiceProof) {
	name := map[string]string{workspace.ProbeCodeServer: "VS Code", workspace.ServiceClaude: "Claude Code", workspace.ServiceSSH: "SSH"}[service]
	status := "ready"
	if !proof.Available {
		status = "verification failed"
	}
	logs.Append(b.WorkspaceID, b.OperationID+"/"+service+"/"+status, "[controller] "+name+" "+status+".\n")
}
