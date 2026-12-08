package web

import (
	"context"
	"database/sql"
	"errors"
	"github.com/jflatten/ShiftBox/internal/database"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacessh"

	"golang.org/x/crypto/ssh"
)

var sshUnavailable = Problem{Status: http.StatusServiceUnavailable, Code: "ssh.not_ready", Title: "Workspace SSH is unavailable"}

// Readiness is a non-starting read of the controller's current SSH proof.
func (s workspaceSSH) readiness(w http.ResponseWriter, r *http.Request, token string) {
	id := r.PathValue("workspaceId")
	if !ValidUUID(id) {
		writeSSHProblem(w, r, sshDenied)
		return
	}
	ctx := r.Context()
	err := database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		actor, deadline, err := s.helperCaller(token)(ctx, tx)
		if err != nil {
			return err
		}
		click, _, _, err := s.resolveClick(ctx, tx, actor, id, workspace.ServiceSSH, deadline)
		if err != nil {
			return err
		}
		_, err = s.freshProof(ctx, tx, click)
		return err
	})
	if err != nil {
		writeSSHProblem(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var (
	errGuestHostKey          = errors.New("The workspace SSH host key could not be verified.")
	errClaudeProjectFolder   = errors.New("The workspace guest could not verify the Claude project folder.")
	errGuestProofUnavailable = errors.New("The workspace guest could not verify the developer container. Check the container and update the guest.")
)

// ProbePrimaryService checks one route over the same registration that supplied
// the final primary's binding. These checks do not request grants or start a client.
func ProbePrimaryService(ctx context.Context, tunnels *proxy.Tunnels, binding workspace.ServiceBinding, service, ideHost string, legacy bool) workspace.ServiceProof {
	if tunnels == nil || binding.PrimaryID == "" || binding.TunnelID == 0 {
		return workspace.ServiceProof{}
	}
	ctx = proxy.WithTunnelBinding(ctx, binding.TunnelID)
	if service == workspace.ProbeCodeServer {
		err := tunnels.ProbeIDE(ctx, binding.WorkspaceID, binding.Generation, ideHost)
		if err == nil {
			return workspace.ServiceProof{Available: true}
		}
		if errors.Is(err, proxy.ErrTunnelServiceUnavailable) || ctx.Err() != nil {
			return workspace.ServiceProof{}
		}
		return workspace.ServiceProof{Failure: "VS Code could not verify the workspace workbench."}
	}
	return ProbeSSHRoute(ctx, tunnels.OpenSSH, binding.WorkspaceID, binding.Generation, binding.PrimaryID, service, legacy)
}

// ProbeSSHRoute checks a single developer service using the pinned key from its opened tunnel.
func ProbeSSHRoute(ctx context.Context, open func(context.Context, string, int64, string) (net.Conn, string, error), id string, generation int64, primary, service string, legacy bool) workspace.ServiceProof {
	if service != workspace.ServiceSSH && service != workspace.ServiceClaude {
		return workspace.ServiceProof{Failure: "Unsupported workspace service."}
	}
	conn, key, err := open(ctx, id, generation, "service-readiness")
	if err != nil {
		return workspace.ServiceProof{}
	}
	defer conn.Close()
	subsystem := workspacessh.ClaudeTargetSubsystem
	if !legacy && service == workspace.ServiceSSH {
		subsystem = workspacessh.ReadinessSubsystem
	}
	if legacy {
		// The preceding guest supports the fixed target query and checks its
		// connection's primary before and after the developer command.
		primary = ""
	}
	target, err := readSSHServiceProof(ctx, conn, id, key, primary, subsystem)
	if err != nil {
		switch {
		case errors.Is(err, errGuestHostKey), errors.Is(err, errGuestProofUnavailable), errors.Is(err, errClaudeProjectFolder):
			return workspace.ServiceProof{Failure: err.Error()}
		default:
			return workspace.ServiceProof{}
		}
	}
	proof := workspace.ServiceProof{Available: true}
	if service == workspace.ServiceClaude {
		proof.ProjectFolder = target.ProjectFolder
	}
	return proof
}

// readSSHServiceProof binds the SSH handshake to the advertised key and waits
// for the fixed subsystem's bounded reply. It never opens a shell or runs exec.
func readSSHServiceProof(ctx context.Context, conn net.Conn, id, key, primary, subsystem string) (workspacessh.ClaudeTarget, error) {
	var empty workspacessh.ClaudeTarget
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return empty, errGuestHostKey
	}
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return empty, err
	}
	user := "shiftbox-claude-target"
	if primary != "" {
		user = workspacessh.ProbeUserPrefix + primary
	}
	pin := ssh.FixedHostKey(pub)
	var mismatch bool
	transport, channels, requests, err := ssh.NewClientConn(conn, id, &ssh.ClientConfig{
		User: user,
		HostKeyCallback: func(host string, addr net.Addr, got ssh.PublicKey) error {
			err := pin(host, addr, got)
			mismatch = err != nil
			return err
		},
	})
	if err != nil {
		if mismatch {
			return empty, errGuestHostKey
		}
		return empty, err
	}
	client := ssh.NewClient(transport, channels, requests)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return empty, errGuestProofUnavailable
	}
	defer session.Close()
	out, err := session.StdoutPipe()
	if err != nil {
		return empty, errGuestProofUnavailable
	}
	if err := session.RequestSubsystem(subsystem); err != nil {
		return empty, errGuestProofUnavailable
	}
	if subsystem == workspacessh.ReadinessSubsystem {
		reply, err := io.ReadAll(io.LimitReader(out, 7))
		if err != nil || string(reply) != "ready\n" {
			return empty, errGuestProofUnavailable
		}
		return empty, nil
	}
	target, err := workspacessh.ReadClaudeTarget(out)
	if err != nil {
		return empty, errClaudeProjectFolder
	}
	return target, nil
}
