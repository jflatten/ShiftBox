package guest

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"time"
)

const ensureDevelopmentCommand = "ensure-development-container"

type localEvidence struct {
	ContainerID    string `json:"containerId,omitempty"`
	WaitForReached bool   `json:"waitForReached"`
	UpdateDigest   string `json:"updateDigest,omitempty"`
}

// OperationReport contains bounded evidence for an approved guest command.
type OperationReport struct {
	DotfilesOutcome     string        `json:"-"`
	DotfilesContainerID string        `json:"-"`
	ID                  string        `json:"operationId"`
	Generation          int64         `json:"workspaceGeneration"`
	Status              string        `json:"status"`
	Step                string        `json:"step"`
	Attempt             int           `json:"attempt"`
	Evidence            localEvidence `json:"evidence"`
	Problem             string        `json:"problem,omitempty"`
}

func (j *localJournal) report() OperationReport {
	op := j.state.Operation
	if op == nil {
		return OperationReport{}
	}
	report := OperationReport{
		DotfilesOutcome: op.DotfilesOutcome, DotfilesContainerID: op.DotfilesContainerID,
		ID: op.ID, Generation: op.Generation, Status: "running", Attempt: op.Attempt, Problem: op.Problem,
		Step: "devcontainer.wait_for",
		Evidence: localEvidence{
			ContainerID: op.Connection.ID, WaitForReached: op.Connection.ID != "",
		},
	}
	if op.Phase == localDotfilesWait {
		report.Evidence = localEvidence{}
	}
	if op.Phase == localRemaining && !op.IndependentStartup || op.Phase == localSucceeded || op.Phase == localFailed && report.Evidence.WaitForReached {
		report.Step = "devcontainer.lifecycle"
	}
	if op.Phase == localSucceeded || op.Phase == localFailed {
		report.Status = string(op.Phase)
	}
	switch op.Command {
	case stageGuestUpdateCommand:
		report.Step = "update.stage"
		report.Evidence.UpdateDigest = op.UpdateDigest
	case activateGuestUpdateCommand:
		report.Step = "update.activate"
		report.Evidence.UpdateDigest = op.UpdateDigest
	case "shutdown-for-stop":
		report.Step = "workload.shutdown"
	case enterRepairCommand:
		report.Step = "repair.enter"
		report.Evidence.WaitForReached = false
	case exitRepairCommand:
		report.Step = "repair.exit"
	}
	return report
}

// ensureDevelopment advances one lifecycle stage per dispatch. This lets the
// next poll carry the waitFor milestone even if later hooks are slow or fail.
func (j *localJournal) ensureDevelopment(ctx context.Context, dispatch guestDispatch, runtime devContainer) (OperationReport, error) {
	if err := ctx.Err(); err != nil {
		return OperationReport{}, err
	}
	if err := j.accept(dispatch); err != nil {
		return OperationReport{}, err
	}
	next := *j.state.Operation
	if runtime.logQueue != nil {
		runtime.logOutput = func(text string) {
			queueWorkspaceLog(runtime.logQueue, dispatch, text)
		}
	}
	if runtime.timing == nil {
		runtime.timing = func(phase string, elapsed time.Duration, outcome string) {
			slog.InfoContext(ctx, "Dev Container phase timing", "operation_id", dispatch.ID,
				"phase", phase, "duration_ms", elapsed.Milliseconds(), "outcome", outcome)
			if runtime.launchTiming != nil {
				runtime.uploadLaunchTiming(ctx, dispatch, phase, elapsed, outcome)
			}
		}
	}
	var effectErr error
	switch next.Phase {
	case localPending:
		runtime.setupLog("=== Workspace setup started ===")
		rebuild := dispatch.Command == rebuildDevelopmentCommand
		repairRetry := dispatch.Command == retryAfterRepairCommand
		var injectedConfig bool
		if runtime.repository != nil {
			runtime.setupLog("Preparing the project repository.")
			repo := *runtime.repository
			repo.record = runtime.logOutput
			source := repositorySource{URL: dispatch.Repository, Ref: dispatch.Ref, Config: dispatch.Config}
			started := time.Now()
			var err error
			if rebuild || repairRetry {
				_, err = repo.prepared(source)
			} else {
				_, err = repo.prepare(ctx, source)
			}
			runtime.measurePhase("repository_preparation", started, err)
			if err != nil {
				if ctx.Err() != nil {
					return OperationReport{}, ctx.Err()
				}
				next.Phase, next.Problem = localFailed, problemRepository
				break
			}
			runtime.setupLog("Resolving the Dev Container configuration.")
			injectedConfig, err = runtime.prepareWorkspaceConfig(dispatch.Config)
			if err != nil {
				runtime.setupLog("Could not resolve the workspace Dev Container configuration.")
				next.Phase, next.Problem = localFailed, problemRequired
				break
			}
		}
		if injectedConfig {
			runtime.setupLog("Using the ShiftBox default Dev Container configuration.")
		}
		next.IndependentStartup = runtime.earlyReceipt && dispatch.Command == ensureDevelopmentCommand
		runtime.earlyReceipt = next.IndependentStartup
		runtime.personalSettings = next.VSCodeSettings
		if next.IndependentStartup {
			runtime.captureEditorSettings = func(settings []vsCodeCustomization) {
				next.EditorSettings = settings
			}
		}
		next.Phase = localRequired
		if err := j.saveOperation(next); err != nil {
			return OperationReport{}, err
		}
		if runtime.builtTransport != nil && !injectedConfig {
			// Shared images are authorized against the repository file at the
			// captured path. Auto-discovered and managed configs use normal pulls.
			if config, err := runtime.configPath(); err == nil && config == filepath.Join(runtime.workspace, dispatch.Config) {
				runtime.builtImage = runtime.builtTransport.forDispatch(dispatch, runtime.logOutput)
			}
		}
		var personal *dotfilesWorker
		if dispatch.DotfilesRepository != "" {
			runtime.startDotfiles = func(primary string) error {
				var err error
				personal, err = j.startPersonalSetup(ctx, runtime, dispatch, primary)
				return err
			}
		}
		if repairRetry {
			next.Connection, effectErr = runtime.retryAfterRepair(ctx)
		} else if rebuild {
			next.Connection, effectErr = runtime.rebuild(ctx)
		} else {
			next.Connection, effectErr = runtime.ensure(ctx)
		}
		if personal != nil {
			if effectErr == nil {
				// Preserve the project's own milestone across an agent restart, but
				// withhold its public receipt until the personal attempt has ended.
				next.Phase = localDotfilesWait
				if err := j.saveOperation(next); err != nil {
					personal.cancel()
					<-personal.done
					return OperationReport{}, err
				}
			} else {
				personal.cancel()
			}
			err := <-personal.done
			personal.cancel()
			if err != nil {
				return OperationReport{}, err
			}
			if err := j.finishPersonalSetup(ctx, runtime, &next); err != nil {
				return OperationReport{}, err
			}
		}
		next.Phase = localWaitReached
		if effectErr != nil {
			next.Phase, next.Problem = localFailed, problemRequired
			if errors.Is(effectErr, errBrowserIDE) {
				next.Problem = problemIDE
			}
		}
	case localDotfilesWait:
		if err := j.finishPersonalSetup(ctx, runtime, &next); err != nil {
			return OperationReport{}, err
		}
		next.Phase = localWaitReached
	case localWaitReached:
		next.Phase = localRemaining
		if err := j.saveOperation(next); err != nil {
			return OperationReport{}, err
		}
		if next.IndependentStartup {
			runtime.earlyReceipt = true
			j.startPostGateWork(ctx, runtime, next)
			return j.report(), nil
		}
		effectErr = runtime.finishSetup(ctx, next.Connection)
		next.Phase = localSucceeded
		if effectErr != nil {
			next.Phase, next.Problem = localFailed, problemRemaining
		}
	case localRequired, localRemaining:
		if next.Phase == localRemaining && j.setup != nil {
			if err := j.collectPostGateResults(); err != nil {
				return OperationReport{}, err
			}
			return j.report(), nil
		}
		if next.Phase == localRemaining && next.HooksFinished && next.BrowserPrepared && next.ExtensionState == "" {
			// A controller verification may arrive after all local workers finish.
			return j.report(), nil
		}
		// The CLI records hook markers before executing hooks. Replaying after
		// interruption could skip a partial hook and certify incorrect readiness.
		if next.DotfilesRepository != "" && next.Phase == localRequired {
			if err := j.finishPersonalSetup(ctx, runtime, &next); err != nil {
				return OperationReport{}, err
			}
		}
		next.Phase, next.Problem = localFailed, problemInterrupted
	case localSucceeded, localFailed:
		return j.report(), nil
	}
	switch next.Phase {
	case localFailed:
		runtime.setupLog("Workspace setup failed: " + next.Problem)
	case localWaitReached:
		runtime.setupLog("Required workspace setup finished.")
	case localSucceeded:
		runtime.setupLog("Workspace setup finished.")
	}
	if effectErr != nil && ctx.Err() != nil {
		return OperationReport{}, ctx.Err()
	}
	if err := j.saveOperation(next); err != nil {
		return OperationReport{}, err
	}
	return j.report(), nil
}
