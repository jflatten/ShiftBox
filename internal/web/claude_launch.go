package web

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
	"golang.org/x/crypto/ssh"
)

var (
	claudeDisabled          = Problem{Status: http.StatusForbidden, Code: "claude.disabled", Title: "Claude Code is disabled for this organization"}
	claudeGuestIncompatible = Problem{Status: http.StatusServiceUnavailable, Code: "claude.guest_incompatible", Title: "Update the workspace guest and verify its developer container before opening Claude Code"}
)

func (s workspaceSSH) prepareClaudeLaunch(w http.ResponseWriter, r *http.Request, token string) {
	id := r.PathValue("workspaceId")
	if !ValidUUID(id) {
		writeSSHProblem(w, r, sshDenied)
		return
	}
	if data, err := io.ReadAll(io.LimitReader(r.Body, 1)); err != nil || len(data) != 0 {
		WriteProblem(w, RequestID(r.Context()), Problem{Status: http.StatusBadRequest, Code: "request.invalid_body", Title: "Send an empty Claude launch request"})
		return
	}
	// Only this request applies the launch toggle. Desktop's later SSH
	// connection authorizes independently through the regular helper route.
	s.claudeLaunch = true
	target, err := s.prepareClaudeTarget(r.Context(), id, token)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			err = Problem{Status: http.StatusGatewayTimeout, Code: "claude.timeout", Title: "Workspace preparation timed out. Check startup in Workspaces and retry."}
		case errors.Is(err, context.Canceled):
			err = sshDenied
		case errors.Is(err, errSSHNotReady), errors.Is(err, proxy.ErrTunnelServiceUnavailable):
			err = sshUnavailable
		}
		writeSSHProblem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = workspacessh.WriteClaudeTarget(w, target.ProjectFolder)
}

func (s workspaceSSH) prepareClaudeTarget(ctx context.Context, id, token string) (workspacessh.ClaudeTarget, error) {
	var empty workspacessh.ClaudeTarget
	admission, err := s.admit(ctx, id, token, nil, sshAuthorize)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, admission.deadline.Sub(s.now()))
	defer cancel()
	unregister, err := s.registry.Register(admission.scope, func() error {
		_, err := s.admit(ctx, id, token, &admission, sshAuthorize)
		return err
	}, func() error { cancel(); return nil })
	if err != nil {
		return empty, err
	}
	defer unregister()
	if s.open == nil {
		return empty, sshUnavailable
	}
	if !admission.ready {
		admission, err = s.admit(ctx, id, token, &admission, sshStart)
		if err != nil {
			return empty, err
		}
	}
	conn, key, err := s.awaitSSHGuest(ctx, nil, token, admission)
	if err != nil {
		return empty, err
	}
	defer conn.Close()
	if _, err := s.admit(ctx, id, token, &admission, sshForward); err != nil {
		return empty, err
	}
	target, err := readClaudeGuestFolder(ctx, conn, id, key)
	if err != nil {
		return empty, err
	}
	if _, err := s.admit(ctx, id, token, &admission, sshCheckReady); err != nil {
		return empty, err
	}
	return target, nil
}

func readClaudeGuestFolder(ctx context.Context, conn net.Conn, id, key string) (workspacessh.ClaudeTarget, error) {
	var empty workspacessh.ClaudeTarget
	// Closing the connection interrupts both SSH negotiation and the remote
	// command, even if the guest ignores a channel close during revocation.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil || conn.SetDeadline(time.Now().Add(10*time.Second)) != nil {
		return empty, sshUnavailable
	}
	transport, channels, requests, err := ssh.NewClientConn(conn, id, &ssh.ClientConfig{User: "shiftbox-claude-target", HostKeyCallback: ssh.FixedHostKey(pub)})
	if err != nil {
		return empty, sshUnavailable
	}
	client := ssh.NewClient(transport, channels, requests)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return empty, claudeGuestIncompatible
	}
	defer session.Close()
	out, err := session.StdoutPipe()
	if err != nil {
		return empty, claudeGuestIncompatible
	}
	if err := session.RequestSubsystem(workspacessh.ClaudeTargetSubsystem); err != nil {
		return empty, claudeGuestIncompatible
	}
	target, err := workspacessh.ReadClaudeTarget(out)
	// The fixed subsystem completes its reply at EOF. RequestSubsystem does
	// not start an exec command for Session.Wait.
	if err != nil {
		return empty, claudeGuestIncompatible
	}
	return target, nil
}
