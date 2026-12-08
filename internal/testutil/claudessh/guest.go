// Package claudessh provides the pinned SSH target used by controller and desktop helper integration tests.
package claudessh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
	"golang.org/x/crypto/ssh"
)

type Guest struct {
	Workspace, Folder string
	key               ssh.Signer
	Pinned            ssh.PublicKey
	Subsystem         bool
	Readiness         bool
	BeforeReply       func()
}

func Signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func New(t *testing.T, workspace, folder string) Guest {
	t.Helper()
	signer := Signer(t)
	return Guest{Workspace: workspace, Folder: folder, key: signer, Pinned: signer.PublicKey(), Subsystem: true}
}

func (g Guest) Open(ctx context.Context, id string, generation int64, _ string) (net.Conn, string, error) {
	if id != g.Workspace || generation != 1 {
		return nil, "", proxy.ErrTunnelServiceUnavailable
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	defer listener.Close()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", listener.Addr().String())
	if err != nil {
		return nil, "", err
	}
	guest, err := listener.Accept()
	if err != nil {
		conn.Close()
		return nil, "", err
	}
	go g.serve(guest)
	return conn, string(ssh.MarshalAuthorizedKey(g.Pinned)), nil
}

func (g Guest) serve(guest net.Conn) {
	defer guest.Close()
	_ = guest.SetDeadline(time.Now().Add(5 * time.Second))
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(g.key)
	server, channels, global, err := ssh.NewServerConn(guest, config)
	if err != nil {
		return
	}
	defer server.Close()
	go ssh.DiscardRequests(global)
	for c := range channels {
		if c.ChannelType() != "session" {
			_ = c.Reject(ssh.UnknownChannelType, "session required")
			continue
		}
		channel, requests, err := c.Accept()
		if err != nil {
			return
		}
		for req := range requests {
			var payload struct{ Name string }
			valid := req.Type == "subsystem" && ssh.Unmarshal(req.Payload, &payload) == nil
			ready := valid && g.Readiness && payload.Name == "shiftbox-readiness-v1"
			allowed := ready || valid && g.Subsystem && payload.Name == "shiftbox-claude-target-v1"
			_ = req.Reply(allowed, nil)
			if allowed {
				if g.BeforeReply != nil {
					g.BeforeReply()
				}
				if ready {
					_, _ = channel.Write([]byte("ready\n"))
				} else {
					_ = json.NewEncoder(channel).Encode(map[string]string{"projectFolder": g.Folder})
				}
				_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			}
			break
		}
		_ = channel.Close()
	}
}
