package guest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/release"
)

var errGuestDispatchConflict = errors.New("guest operation dispatch is stale or conflicts with local work")

const rebuildDevelopmentCommand = "rebuild-development-container"
const retryAfterRepairCommand = "retry-development-after-repair"

type guestDispatch struct {
	VSCodeSettings     string `json:"vscodeSettings,omitempty"`
	ID                 string `json:"id"`
	Generation         int64  `json:"generation"`
	Version            int64  `json:"version"`
	Command            string `json:"command"`
	Config             string `json:"config,omitempty"`
	Repository         string `json:"repository,omitempty"`
	DotfilesRepository string `json:"dotfilesRepository,omitempty"`
	Ref                string `json:"ref,omitempty"`
	ProductRelease     string `json:"productRelease,omitempty"`
}

func (d guestDispatch) valid() bool {
	id, err := uuid.Parse(d.ID)
	if err != nil || id == uuid.Nil || id.String() != d.ID || d.Generation < 1 || d.Version < 1 {
		return false
	}
	if d.DotfilesRepository != "" && (d.Command != ensureDevelopmentCommand || !ValidGitRepository(d.DotfilesRepository)) {
		return false
	}
	if d.Command == stageGuestUpdateCommand || d.Command == activateGuestUpdateCommand {
		return d.Config == "" && d.Repository == "" && d.Ref == "" && release.ValidMigrationReleaseID(d.ProductRelease)
	}
	if d.ProductRelease != "" {
		return false
	}
	switch d.Command {
	case ensureDevelopmentCommand, rebuildDevelopmentCommand, retryAfterRepairCommand:
		return d.Config == "" || validDevContainerPath(d.Config)
	case "shutdown-for-stop", enterRepairCommand, exitRepairCommand:
		return d.Config == "" && d.Repository == "" && d.Ref == ""
	default:
		return false
	}
}

type localPhase string

const (
	localPending       localPhase = "pending"
	localRequired      localPhase = "required-running"
	localDotfilesWait  localPhase = "waiting-for-dotfiles"
	localWaitReached   localPhase = "wait-for-reached"
	localRemaining     localPhase = "remaining-running"
	localSucceeded     localPhase = "succeeded"
	localFailed        localPhase = "failed"
	problemInterrupted            = "guest.lifecycle_interrupted"
	problemRepository             = "guest.repository_preparation_failed"
	problemRequired               = "guest.required_setup_failed"
	problemIDE                    = "guest.ide_start_failed"
	problemRemaining              = "guest.later_setup_failed"
)

type localOperation struct {
	guestDispatch
	Attempt             int                   `json:"attempt"`
	Phase               localPhase            `json:"phase"`
	Connection          containerConnection   `json:"connection"`
	Problem             string                `json:"problem,omitempty"`
	UpdateDigest        string                `json:"updateDigest,omitempty"`
	IndependentStartup  bool                  `json:"independentStartup,omitempty"`
	DotfilesOutcome     string                `json:"dotfilesOutcome,omitempty"`
	DotfilesContainerID string                `json:"dotfilesContainerId,omitempty"`
	BrowserPrepared     bool                  `json:"browserPrepared,omitempty"`
	HooksFinished       bool                  `json:"hooksFinished,omitempty"`
	ExtensionState      string                `json:"extensionState,omitempty"`
	BrowserProblem      string                `json:"browserProblem,omitempty"`
	EditorSettings      []vsCodeCustomization `json:"editorSettings,omitempty"`
}

type localJournalState struct {
	// Empty selects the historical socket for existing running guests. A blocked
	// startup and a prepared primary have distinct durable values.
	BrowserPrimary string          `json:"browserPrimary,omitempty"`
	Generation     int64           `json:"generation"`
	Operation      *localOperation `json:"operation"`
}

// localJournal belongs to the single agent operation loop. Write the durable
// state before replacing the in-memory view or acknowledging progress.
type localJournal struct {
	browserSocket  atomic.Pointer[string]
	startupPeer    string
	path           string
	state          localJournalState
	setup          *postGateWork
	downloadUpdate func(context.Context, string) ([sha256.Size]byte, error)
}

func loadLocalJournal(path string) (*localJournal, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("invalid guest operation journal path")
	}
	journal := &localJournal{path: path}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return journal, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	// The persisted merged editor settings originate in the bounded CLI result.
	if err := decodeAgentJSONLimit(file, &journal.state, devContainerOutputMax+agentPayloadLimit+2*MaxVSCodeSettings); err != nil || !journal.state.valid() {
		return nil, errors.New("invalid persisted guest operation")
	}
	journal.publishBrowserTarget()
	return journal, nil
}

func (j *localJournal) advanceGeneration(generation int64) error {
	if generation < 1 || generation < j.state.Generation {
		return errGuestDispatchConflict
	}
	if generation == j.state.Generation {
		return nil
	}
	j.stopPostGateWork()
	state := localJournalState{Generation: generation}
	if j.state.Generation != 0 {
		state.BrowserPrimary = "blocked"
	}
	return j.save(state)
}

func (j *localJournal) accept(dispatch guestDispatch) error {
	if !dispatch.valid() || dispatch.Generation < j.state.Generation {
		return errGuestDispatchConflict
	}
	current := j.state.Operation
	if current != nil && dispatch.Generation == j.state.Generation {
		if current.ID == dispatch.ID {
			bound := current.guestDispatch
			bound.Version = dispatch.Version
			if dispatch.Version < current.Version || dispatch != bound {
				return errGuestDispatchConflict
			}
			if dispatch.Version == current.Version {
				return nil
			}
			next := *current
			next.Version = dispatch.Version
			return j.saveOperation(next)
		}
		if current.Phase != localSucceeded && current.Phase != localFailed {
			// The controller may stop or replace a primary whose required
			// setup already finished, even with a later hook still running.
			postGate := current.IndependentStartup && (current.Phase == localWaitReached || current.Phase == localRemaining)
			replacing := dispatch.Command == "shutdown-for-stop" || dispatch.Command == rebuildDevelopmentCommand ||
				dispatch.Command == enterRepairCommand
			if !postGate || !replacing {
				return errGuestDispatchConflict
			}
		}
	}
	j.stopPostGateWork()
	return j.saveOperation(localOperation{guestDispatch: dispatch, Attempt: 1, Phase: localPending})
}

func (j *localJournal) saveOperation(op localOperation) error {
	primary := j.state.BrowserPrimary
	switch op.Command {
	case ensureDevelopmentCommand, rebuildDevelopmentCommand, retryAfterRepairCommand:
		primary = "blocked"
		if op.BrowserPrepared {
			primary = op.Connection.ID
		} else if op.Phase != localDotfilesWait && !op.IndependentStartup && op.Connection.ID != "" {
			primary = ""
		}
	case "shutdown-for-stop", enterRepairCommand:
		primary = "blocked"
	}
	return j.save(localJournalState{Generation: op.Generation, Operation: &op, BrowserPrimary: primary})
}

func (j *localJournal) save(state localJournalState) error {
	if !state.valid() {
		return errors.New("invalid guest operation journal transition")
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := writePrivateState(j.path, data); err != nil {
		return err
	}
	j.state = state
	j.publishBrowserTarget()
	return nil
}

func (s localJournalState) valid() bool {
	if s.Generation < 1 || s.BrowserPrimary != "" && s.BrowserPrimary != "blocked" && !dockerContainerID.MatchString(s.BrowserPrimary) {
		return false
	}
	op := s.Operation
	if op == nil {
		return true
	}
	if !op.guestDispatch.valid() || op.Generation != s.Generation || op.Attempt < 1 {
		return false
	}
	hasConnection := dockerContainerID.MatchString(op.Connection.ID) && validWaitFor(op.Connection.WaitFor)
	noConnection := op.Connection == (containerConnection{})
	if op.Command == activateGuestUpdateCommand {
		return noConnection && validStagedUpdateDigest(op.UpdateDigest) &&
			(op.Phase == localSucceeded && op.Problem == "" ||
				op.Phase == localFailed && op.Problem == problemGuestUpdateRollback)
	}
	if op.Command == stageGuestUpdateCommand {
		if !noConnection {
			return false
		}
		switch op.Phase {
		case localPending:
			return op.Problem == "" && op.UpdateDigest == ""
		case localSucceeded:
			return op.Problem == "" && validStagedUpdateDigest(op.UpdateDigest)
		case localFailed:
			return op.Problem == problemGuestUpdateStage && op.UpdateDigest == ""
		default:
			return false
		}
	}
	if op.UpdateDigest != "" {
		return false
	}
	if (op.BrowserPrepared || op.HooksFinished || op.ExtensionState != "") && (!op.IndependentStartup || !hasConnection) {
		return false
	}
	switch op.ExtensionState {
	case "", "installing", "installed", "failed":
	default:
		return false
	}
	if op.IndependentStartup && op.Command != ensureDevelopmentCommand ||
		op.BrowserProblem != "" && (!op.IndependentStartup || !hasConnection || op.BrowserProblem != problemIDE) ||
		len(op.EditorSettings) != 0 && (!op.IndependentStartup || !hasConnection) {
		return false
	}
	if op.Command == enterRepairCommand || op.Command == exitRepairCommand {
		switch op.Phase {
		case localPending, localRequired:
			return noConnection && op.Problem == ""
		case localSucceeded:
			return op.Problem == "" && op.Connection.WaitFor == "" &&
				(op.Command == enterRepairCommand && dockerContainerID.MatchString(op.Connection.ID) || op.Command == exitRepairCommand && noConnection)
		case localFailed:
			return noConnection && op.Problem == problemRepairFailed
		default:
			return false
		}
	}
	if op.Command == "shutdown-for-stop" {
		if !noConnection {
			return false
		}
		switch op.Phase {
		case localPending, localRequired, localSucceeded:
			return op.Problem == ""
		case localFailed:
			return op.Problem == problemShutdownTimeout || op.Problem == problemShutdownFailed
		default:
			return false
		}
	}
	switch op.Phase {
	case localPending, localRequired:
		return noConnection && op.Problem == ""
	case localDotfilesWait:
		return hasConnection && op.DotfilesRepository != "" && op.DotfilesOutcome == "" && op.Problem == ""
	case localWaitReached, localRemaining, localSucceeded:
		return hasConnection && op.Problem == ""
	case localFailed:
		switch op.Problem {
		case problemRequired, problemRepository, problemIDE:
			return noConnection
		case problemRemaining:
			return hasConnection
		case problemInterrupted:
			return hasConnection || noConnection
		}
	}
	return false
}

// publishBrowserTarget lets each new IDE stream resolve the current backend
// without restarting the shared tunnel or disturbing active SSH sessions.
func (j *localJournal) publishBrowserTarget() {
	socket := proxy.IDESocket
	switch j.state.BrowserPrimary {
	case "":
	case "blocked":
		socket = ""
	default:
		socket = primaryBrowserSocket(j.state.BrowserPrimary)
	}
	j.browserSocket.Store(&socket)
}

func (j *localJournal) browserTarget() string {
	if socket := j.browserSocket.Load(); socket != nil {
		return *socket
	}
	return proxy.IDESocket
}
