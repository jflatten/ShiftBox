package guest

import (
	"context"
	"sync"
)

// Workers publish bounded results to the poll loop, which owns journal writes.
// A replacement dispatch joins all workers before admitting the new operation.
type postGateWork struct {
	ctx     context.Context
	cancel  context.CancelFunc
	group   sync.WaitGroup
	results chan postGateResult
	wake    chan struct{}
	pending int
}

type postGateResult struct {
	task string
	err  error
}

func (j *localJournal) runPostGate(ctx context.Context, task string, fn func(context.Context) error) {
	if j.setup == nil {
		ctx, cancel := context.WithCancel(ctx)
		j.setup = &postGateWork{ctx: ctx, cancel: cancel, results: make(chan postGateResult, 3), wake: make(chan struct{}, 1)}
	}
	work := j.setup
	work.pending++
	work.group.Go(func() {
		work.results <- postGateResult{task: task, err: fn(work.ctx)}
		select {
		case work.wake <- struct{}{}:
		default:
		}
	})
}

func (j *localJournal) startPostGateWork(ctx context.Context, runtime devContainer, op localOperation) {
	if runtime.ide {
		runtime.personalSettings = op.VSCodeSettings
		j.runPostGate(ctx, "browser", func(ctx context.Context) error { return runtime.startIDE(ctx, op.Connection.ID, op.EditorSettings) })
	}
	j.runPostGate(ctx, "hooks", func(ctx context.Context) error {
		runtime.setupLog("Running remaining project setup.")
		err := runtime.finishSetup(ctx, op.Connection)
		if err != nil {
			runtime.setupLog("Remaining project setup failed.")
		} else {
			runtime.setupLog("Remaining project setup finished.")
		}
		return err
	})
}

func (runtime devContainer) setupLog(line string) {
	if runtime.logOutput != nil {
		runtime.logOutput(line + "\n")
	}
}

// The controller verifies the normal workbench and WebSocket route before installation
// starts. Persist the claim first so duplicate polls and restarts cannot replay it.
func (j *localJournal) startVerifiedExtensions(ctx context.Context, runtime devContainer, ack string) error {
	current := j.state.Operation
	if !browserVerificationMatches(ack, current) || !current.IndependentStartup || !current.BrowserPrepared || current.ExtensionState != "" {
		return nil
	}
	requested := requestedExtensions(ctx, current.EditorSettings)
	if len(requested) == 0 {
		return nil
	}
	op := *current
	op.ExtensionState = "installing"
	if err := j.saveOperation(op); err != nil {
		return err
	}
	if runtime.logQueue != nil {
		runtime.logOutput = func(line string) { queueWorkspaceLog(runtime.logQueue, op.guestDispatch, line) }
	}
	j.runPostGate(ctx, "extensions", func(ctx context.Context) error {
		runtime.setupLog("Installing requested VS Code extensions.")
		err := runtime.installExtensions(ctx, op.Connection.ID, requested)
		if err != nil {
			runtime.setupLog("Could not install all requested VS Code extensions.")
		} else {
			runtime.setupLog("Requested VS Code extensions installed.")
		}
		return err
	})
	return nil
}

func (j *localJournal) postGateWake() <-chan struct{} {
	if j.setup == nil {
		return nil
	}
	return j.setup.wake
}

func (j *localJournal) stopPostGateWork() {
	if j.setup != nil {
		j.setup.cancel()
		j.setup.group.Wait()
		j.setup = nil
	}
}

func (j *localJournal) collectPostGateResults() error {
	for j.setup != nil {
		select {
		case result := <-j.setup.results:
			op := *j.state.Operation
			switch result.task {
			case "browser":
				op.BrowserPrepared = result.err == nil
				if result.err != nil {
					op.BrowserProblem = problemIDE
				}
			case "hooks":
				op.HooksFinished = true
				if result.err != nil {
					op.Phase, op.Problem = localFailed, problemRemaining
				}
			case "extensions":
				op.ExtensionState = "installed"
				if result.err != nil {
					op.ExtensionState = "failed"
					op.Phase, op.Problem = localFailed, problemRemaining
				}
			}
			waitingForExtensions := op.BrowserProblem == "" && op.ExtensionState != "installed" && len(requestedExtensions(j.setup.ctx, op.EditorSettings)) != 0
			if op.HooksFinished && op.Phase != localFailed && !waitingForExtensions && j.setup.pending == 1 {
				op.Phase = localSucceeded
			}
			if err := j.saveOperation(op); err != nil {
				return err
			}
			j.setup.pending--
			if j.setup.pending == 0 {
				j.stopPostGateWork()
			}
		default:
			return nil
		}
	}
	return nil
}
