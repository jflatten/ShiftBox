package guest

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// SecurityPair owns both sources for one immutable policy revision.
type SecurityPair struct {
	Probe   func(context.Context) error
	Stop    func()
	runtime *runtimeMonitor
	agent   *agentMonitor
}

type activeSecurity struct {
	offer RuntimeOffer
	pair  *SecurityPair
	since time.Time
}

// SecurityCoordinator serializes local swaps. Only the short commit section
// waits for outstanding hook decisions. Probes never replace live workers.
type SecurityCoordinator struct {
	StateDir string
	Stage    func(context.Context, RuntimeOffer, func(security.Event)) (*SecurityPair, error)
	Emit     func(security.Event)
	Report   func(context.Context, RuntimeOffer, string) error

	generation int64
	mu         sync.Mutex
	gate       sync.RWMutex
	active     atomic.Pointer[activeSecurity]
	onCommit   func(*SecurityPair)
	mode       func(security.Mode) error
}

func (c *SecurityCoordinator) Current() RuntimeOffer {
	if s := c.active.Load(); s != nil {
		return s.offer
	}
	return RuntimeOffer{}
}

func (c *SecurityCoordinator) path() string { return filepath.Join(c.StateDir, "security-active.json") }

func (c *SecurityCoordinator) Restore(ctx context.Context, generation int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation = generation
	f, err := os.Open(c.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	var o RuntimeOffer
	if err != nil || len(raw) > 2<<20 || json.Unmarshal(raw, &o, json.RejectUnknownMembers(true)) != nil {
		return security.ErrSnapshot
	}
	if o.Generation != generation {
		return nil
	}
	return c.apply(ctx, o, true)
}

func (c *SecurityCoordinator) Apply(ctx context.Context, o RuntimeOffer) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.apply(ctx, o, false)
}

func offerPaths(file *security.NativeFile) security.Paths {
	if file == nil {
		return nil
	}
	paths := security.Paths{file.Path}
	for _, next := range file.Additional {
		paths = append(paths, next.Path)
	}
	return paths
}

// The fallback marker preserves enforcement for native-only tools during recovery.
func (o RuntimeOffer) adapterMode() security.Mode {
	if o.Mode == security.Enforce && len(o.Agent) > 0 && o.Agent[0].Native != nil {
		return nativeEnforce
	}
	return o.Mode
}

func validOffer(o RuntimeOffer) bool {
	if o.Generation < 1 || o.Revision < 1 || o.Mode != security.Off && o.Mode != security.Monitor && o.Mode != security.Enforce {
		return false
	}
	if o.Mode == security.Off && o.Digest == "" {
		return o.Repository == "" && o.Commit == "" && o.Label == "" && len(o.Rules) == 0 && len(o.Agent) == 0
	}
	raw, err := json.Marshal(security.Manifest{Version: 1, Falco: o.Rules, Prempti: o.Agent})
	if err != nil {
		return false
	}
	// The pinned snapshot embeds the ordered paths in the indexed rules.
	// Reconstruct the selection before validating the complete document digest.
	selection := security.Selection{Commit: o.Commit, Label: o.Label}
	if len(o.Rules) > 0 && len(o.Agent) > 0 {
		selection.FalcoPaths = offerPaths(o.Rules[0].Native)
		selection.PremptiPaths = offerPaths(o.Agent[0].Native)
	}
	snapshot, err := security.ValidateSnapshot(o.Repository, selection, raw)
	return err == nil && snapshot.Digest == o.Digest && snapshot.Label == o.Label
}

func (c *SecurityCoordinator) apply(ctx context.Context, o RuntimeOffer, restore bool) error {
	fail := func(code string) error {
		if restore {
			code = "restore_failed"
		}
		_ = c.Report(ctx, o, code)
		return security.ErrSnapshot
	}
	old := c.active.Load()
	if c.generation != 0 && c.generation != o.Generation || !validOffer(o) {
		return fail("validation_failed")
	}
	if old != nil && o.Revision <= old.offer.Revision {
		prev := old.offer
		if prev.Revision != o.Revision || prev.Digest != o.Digest || prev.Commit != o.Commit || prev.Label != o.Label || prev.Repository != o.Repository || prev.Mode != o.Mode {
			return fail("validation_failed")
		}
		if old.pair != nil && old.pair.Probe(ctx) != nil {
			return fail("probe_failed")
		}
		return c.Report(ctx, o, "")
	}
	next := &activeSecurity{offer: o}
	if o.Mode != security.Off {
		pair, err := c.Stage(ctx, o, func(e security.Event) {
			// Falco can drain pre-commit kernel records after the swap.
			if c.active.Load() == next && e.Revision == o.Revision && !e.ObservedAt.Before(next.since) {
				c.Emit(e)
			}
		})
		if err != nil {
			return fail("staging_failed")
		}
		next.pair = pair
		if pair.Probe(ctx) != nil {
			pair.Stop()
			return fail("probe_failed")
		}
	}
	if err := c.commit(ctx, next, restore); err != nil {
		if next.pair != nil {
			next.pair.Stop()
		}
		return fail("commit_failed")
	}
	if old != nil && old.pair != nil {
		old.pair.Stop()
	}
	return c.Report(ctx, o, "")
}

func (c *SecurityCoordinator) commit(ctx context.Context, next *activeSecurity, restore bool) error {
	data, err := json.Marshal(next.offer)
	if err != nil || len(data) > 2<<20 {
		return security.ErrSnapshot
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.mode != nil {
		if err := c.mode(next.offer.adapterMode()); err != nil {
			return err
		}
	}
	if !restore {
		if err := writePrivateState(c.path(), data); err != nil {
			if c.mode != nil {
				_ = c.mode(c.Current().adapterMode())
			}
			return err
		}
	}
	c.generation = next.offer.Generation
	next.since = time.Now().UTC()
	c.active.Store(next)
	if c.onCommit != nil {
		c.onCommit(next.pair)
	}
	return nil
}
