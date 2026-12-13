package guest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

// The first-launch claim remains on the workspace disk when a later start,
// stop or rebuild replaces the ordinary lifecycle journal. The provision
// worker is joined before recovery can inspect or update its outcome.
type dotfilesClaim struct {
	Operation  string    `json:"operation"`
	Version    int64     `json:"version"`
	Generation int64     `json:"generation"`
	Primary    string    `json:"primary"`
	Deadline   time.Time `json:"deadline"`
	Outcome    string    `json:"outcome,omitempty"`
}

type dotfilesWorker struct {
	cancel context.CancelFunc
	done   chan error
}

func (j *localJournal) readPersonalClaim() (dotfilesClaim, error) {
	var claim dotfilesClaim
	f, err := os.Open(j.path + ".dotfiles")
	if err != nil {
		return claim, err
	}
	defer f.Close()
	if err := decodeAgentJSON(f, &claim); err != nil || claim.Operation == "" || claim.Version < 1 || claim.Generation < 1 ||
		!dockerContainerID.MatchString(claim.Primary) || claim.Deadline.IsZero() ||
		claim.Outcome != "" && !validDotfilesOutcome(claim.Outcome) {
		return claim, errors.New("invalid workspace dotfiles claim")
	}
	return claim, nil
}

func (j *localJournal) savePersonalClaim(claim dotfilesClaim) error {
	data, err := json.Marshal(claim)
	if err != nil {
		return err
	}
	return writePrivateState(j.path+".dotfiles", data)
}

func (j *localJournal) startPersonalSetup(ctx context.Context, runtime devContainer, dispatch guestDispatch, primary string) (*dotfilesWorker, error) {
	claim, err := j.readPersonalClaim()
	if err == nil {
		return nil, errors.New("workspace already claimed its automatic dotfiles attempt")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	claim = dotfilesClaim{Operation: dispatch.ID, Version: dispatch.Version, Generation: dispatch.Generation,
		Primary: primary, Deadline: time.Now().Add(5 * time.Minute)}
	if err := j.savePersonalClaim(claim); err != nil {
		return nil, err
	}
	workCtx, cancel := context.WithDeadline(ctx, claim.Deadline)
	worker := &dotfilesWorker{cancel: cancel, done: make(chan error, 1)}
	go func() {
		install := runtime.installDotfiles
		if install == nil {
			install = runtime.runDotfiles
		}
		claim.Outcome = install(workCtx, primary, dispatch.DotfilesRepository, claim.Deadline)
		worker.done <- j.savePersonalClaim(claim)
	}()
	return worker, nil
}

func (j *localJournal) finishPersonalSetup(ctx context.Context, runtime devContainer, op *localOperation) error {
	claim, err := j.readPersonalClaim()
	if errors.Is(err, os.ErrNotExist) && op.Phase == localRequired {
		// Required setup may have stopped before the final primary existed.
		return nil
	}
	if err != nil {
		return err
	}
	if claim.Operation != op.ID || claim.Version > op.Version || claim.Generation != op.Generation ||
		op.Connection.ID != "" && claim.Primary != op.Connection.ID {
		return errGuestDispatchConflict
	}
	if err := j.reconcilePersonalClaim(ctx, runtime, &claim); err != nil {
		return err
	}
	runtime.setupLog("[dotfiles] " + strings.ReplaceAll(claim.Outcome, "_", " "))
	op.DotfilesOutcome, op.DotfilesContainerID = claim.Outcome, claim.Primary
	return nil
}

// A lost exec may leave children running in Docker. Verify they stopped before
// releasing entry or replacing the operation that owned the retained home.
func (j *localJournal) reconcilePersonalClaim(ctx context.Context, runtime devContainer, claim *dotfilesClaim) error {
	if claim.Outcome != "" {
		return nil
	}
	stop := runtime.reconcileDotfiles
	if stop == nil {
		stop = runtime.stopDotfiles
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := stop(cleanup, claim.Primary, claim.Deadline); err != nil {
		return err
	}
	claim.Outcome = "interrupted"
	if !time.Now().Before(claim.Deadline) {
		claim.Outcome = "timed_out"
	}
	return j.savePersonalClaim(*claim)
}

func (j *localJournal) advanceWithDotfiles(ctx context.Context, runtime devContainer, generation int64) error {
	if generation > j.state.Generation {
		claim, err := j.readPersonalClaim()
		if err == nil {
			if err := j.reconcilePersonalClaim(ctx, runtime, &claim); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return j.advanceGeneration(generation)
}
