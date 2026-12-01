package guest

import (
	"context"
	"sync"
	"time"

	"github.com/jflatten/ShiftBox/internal/workspace"
)

// The poll loop owns negotiation; a single worker samples only the negotiated
// generation. Waking the poll loop transmits the observation's original time.
type claudePollObserver struct {
	mu         sync.Mutex
	endpoint   string
	generation int64
	epoch      uint64
	primary    string
	active     bool
	at         time.Time
	changed    chan struct{}
	wake       chan struct{}
}

func newClaudePollObserver() *claudePollObserver {
	return &claudePollObserver{changed: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
}

func (o *claudePollObserver) configure(endpoint string, generation int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if generation == 0 {
		endpoint = ""
	}
	if o.endpoint == endpoint && o.generation == generation {
		return
	}
	o.endpoint, o.generation = endpoint, generation
	o.epoch++
	o.primary, o.active, o.at = "", false, time.Time{}
	select {
	case o.changed <- struct{}{}:
	default:
	}
}

func (o *claudePollObserver) activityAt(endpoint string, generation int64, now time.Time) *time.Time {
	o.mu.Lock()
	defer o.mu.Unlock()
	if generation == 0 || generation != o.generation || endpoint != o.endpoint ||
		o.at.IsZero() || o.at.After(now) || now.Sub(o.at) > workspace.SSHActivityFreshness {
		return nil
	}
	at := o.at.UTC()
	return &at
}

func (o *claudePollObserver) run(ctx context.Context, sample func(context.Context) (claudeActivitySample, error)) {
	var next time.Time
	for ctx.Err() == nil {
		o.mu.Lock()
		enabled, epoch := o.generation > 0, o.epoch
		o.mu.Unlock()
		var timer <-chan time.Time
		if enabled {
			if !time.Now().Before(next) {
				next = time.Now().Add(30 * time.Second)
				sampleCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
				result, err := sample(sampleCtx)
				valid := err == nil && sampleCtx.Err() == nil
				cancel()
				if valid {
					o.observe(epoch, result)
				}
				continue
			}
			timer = time.After(time.Until(next))
		}
		select {
		case <-ctx.Done():
			return
		case <-o.changed:
		case <-timer:
		}
	}
}

func (o *claudePollObserver) observe(epoch uint64, sample claudeActivitySample) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if epoch != o.epoch || sample.Primary == "" || sample.SampledAt.IsZero() {
		return
	}
	if o.primary != sample.Primary {
		o.primary, o.active, o.at = sample.Primary, false, time.Time{}
	}
	// Working sessions renew every sample. The transition to a complete
	// quiescent sample contributes once, even when no desktop is connected.
	if (sample.Active || o.active) && sample.SampledAt.After(o.at) {
		o.at = sample.SampledAt.UTC()
		select {
		case o.wake <- struct{}{}:
		default:
		}
	}
	o.active = sample.Active
}
