package web

import (
	"crypto/tls"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/security"
)

type securityEnvelope struct {
	Protocol   string `json:"protocolVersion"`
	Release    string `json:"guestRelease"`
	Generation int64  `json:"generation"`
}

func GuestSecurityHandler(compat GuestCompatibility, enrollment *guest.Enrollment, now func() time.Time) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		fail := func(status int, index int) {
			w.WriteHeader(status)
			_ = json.MarshalWrite(w, map[string]any{"code": "security.report_rejected", "index": index})
		}
		if r.Method != http.MethodPost && !strings.HasPrefix(r.URL.Path, guest.SecurityPath+"bundle/") {
			fail(405, 0)
			return
		}
		if r.TLS == nil || r.TLS.Version < tls.VersionTLS13 || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
			fail(403, 0)
			return
		}
		if r.URL.Path == guest.SecurityPath+"watch" || strings.HasPrefix(r.URL.Path, guest.SecurityPath+"bundle/") {
			handleSecurityAssignment(w, r, compat, enrollment, now, fail)
			return
		}
		const limit = 256 << 10
		data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if len(data) > limit {
			fail(413, 0)
			return
		}
		if err != nil {
			fail(400, 0)
			return
		}
		var header securityEnvelope
		var health *security.HealthReport
		var events []security.Event
		switch r.URL.Path {
		case guest.SecurityPath + "status":
			var input struct {
				securityEnvelope
				security.HealthReport
			}
			if json.Unmarshal(data, &input, json.RejectUnknownMembers(true)) != nil {
				fail(400, 0)
				return
			}
			header, health = input.securityEnvelope, &input.HealthReport
		case guest.SecurityPath + "events":
			var input struct {
				securityEnvelope
				Events []jsontext.Value `json:"events"`
			}
			if json.Unmarshal(data, &input, json.RejectUnknownMembers(true)) != nil || len(input.Events) == 0 {
				fail(400, 0)
				return
			}
			if len(input.Events) > 100 {
				fail(413, 100)
				return
			}
			header = input.securityEnvelope
			for i, raw := range input.Events {
				event, err := security.ParseEvent(raw)
				if err != nil {
					fail(400, i)
					return
				}
				events = append(events, event)
			}
		default:
			fail(404, 0)
			return
		}
		if !compat.accepts(header.Protocol, header.Release) {
			fail(409, 0)
			return
		}
		ids, err := enrollment.ReceiveSecurity(r.Context(), r.TLS.VerifiedChains[0][0], now(), header.Generation, health, events)
		switch {
		case errors.Is(err, guest.ErrGuestUnauthorized):
			fail(403, 0)
		case errors.Is(err, security.ErrConflict):
			fail(409, 0)
		case err != nil:
			fail(500, 0)
		case health != nil:
			w.WriteHeader(204)
		default:
			_ = json.MarshalWrite(w, map[string]any{"acknowledged": ids})
		}
	})
}

func handleSecurityAssignment(w http.ResponseWriter, r *http.Request, compat GuestCompatibility, e *guest.Enrollment, now func() time.Time, fail func(int, int)) {
	var header securityEnvelope
	var active, revision int64
	if r.URL.Path == guest.SecurityPath+"watch" {
		if r.Method != "POST" {
			fail(405, 0)
			return
		}
		var input struct {
			securityEnvelope
			Active  int64    `json:"activeRevision"`
			Engine  string   `json:"engineVersion"`
			Catalog string   `json:"catalogVersion"`
			Tools   []string `json:"tools"`
			Actions []string `json:"actions"`
		}
		if json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 4096), &input, json.RejectUnknownMembers(true)) != nil || input.Active < 0 {
			fail(400, 0)
			return
		}
		if input.Engine != "0.45.2" || input.Catalog != "1" || !slices.Contains(input.Tools, "Edit") || !slices.Contains(input.Tools, "Write") || !slices.Contains(input.Actions, "deny") || !slices.Contains(input.Actions, "ask") {
			fail(409, 0)
			return
		}
		header, active = input.securityEnvelope, input.Active
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(25 * time.Second))
	} else {
		if r.Method != "GET" {
			fail(405, 0)
			return
		}
		query := r.URL.Query()
		header.Protocol, header.Release = query.Get("protocolVersion"), query.Get("guestRelease")
		var err error
		header.Generation, err = strconv.ParseInt(query.Get("generation"), 10, 64)
		if err != nil {
			fail(400, 0)
			return
		}
		revision, err = strconv.ParseInt(strings.TrimPrefix(r.URL.Path, guest.SecurityPath+"bundle/"), 10, 64)
		if err != nil || revision < 1 {
			fail(400, 0)
			return
		}
	}
	if !compat.accepts(header.Protocol, header.Release) {
		fail(409, 0)
		return
	}
	offer, err := e.WatchAssignment(r.Context(), r.TLS.VerifiedChains[0][0], now, header.Generation, active, revision)
	switch {
	case errors.Is(err, guest.ErrGuestUnauthorized):
		fail(403, 0)
	case errors.Is(err, security.ErrConflict):
		fail(409, 0)
	case err != nil:
		fail(500, 0)
	case offer == nil:
		w.WriteHeader(204)
	default:
		_ = json.MarshalWrite(w, offer)
	}
}
