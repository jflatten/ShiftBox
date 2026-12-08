package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/imagecache"
	"github.com/jflatten/ShiftBox/internal/launchlog"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

type workspaceView struct {
	workspaceServiceView
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	OwnerID            string             `json:"ownerId"`
	OwnerName          string             `json:"ownerName"`
	TemplateID         string             `json:"templateId"`
	TemplateRevision   int64              `json:"templateRevision"`
	PlatformRelease    string             `json:"platformRelease"`
	ProviderKind       string             `json:"providerKind"`
	DesiredState       string             `json:"desiredState"`
	ObservedState      string             `json:"observedState"`
	Generation         int64              `json:"generation"`
	Resources          workspaceResources `json:"resources"`
	CurrentOperationID *string            `json:"currentOperationId"`
	Lifecycle          workspaceLifecycle `json:"lifecycle"`
	PreviewPorts       []int              `json:"previewPorts"`
	LastActivityAt     *string            `json:"lastActivityAt"`
	RetentionDeadline  *string            `json:"retentionDeadline"`
	Version            int64              `json:"version"`
	keepAliveOverride  *int64
	createdAt          string
	hasProviderVM      bool
}

type workspaceListItem struct {
	workspaceView
	Services []string `json:"services"`
}

type workspaceLifecycle struct {
	Current             string  `json:"current"`
	Next                *string `json:"next"`
	Mode                string  `json:"mode"`
	WorkflowOperationID *string `json:"workflowOperationId"`
}

type workspaceResources struct {
	CPUCount  int64 `json:"cpuCount"`
	MemoryMiB int64 `json:"memoryMiB"`
	DiskMiB   int64 `json:"diskMiB"`
}

const workspaceProjection = `w.id,w.owner_user_id,COALESCE(NULLIF(u.display_name,''),u.primary_email),w.template_id,w.template_revision,a.release_id,a.provider_kind,
	w.desired_state,w.observed_state,w.generation,w.cpu_count,w.memory_mib,w.disk_mib,
	w.active_operation_id,w.last_activity_at,w.retention_deadline,w.version,w.preview_ports_json,
	COALESCE(NULLIF(w.name,''),w.id),w.keep_alive_minutes,w.created_at,
	w.lifecycle_current,w.lifecycle_next,w.lifecycle_mode,w.workflow_operation_id,(w.provider_instance_id IS NOT NULL)`

const workspaceFrom = ` FROM workspace_lifecycle w JOIN platform_artifacts a ON a.id=w.platform_artifact_id
	JOIN users u ON u.id=w.owner_user_id`

// List and detail read the same evidence in one SQL statement. Scheduled
// maintenance waits outside the journal until admitted for this workspace.
var workspaceLifecycleCTEs = `
,lifecycle_steps(step_key,milestone,confirms) AS (VALUES ` + lifecycleStepValues() + `
), workflow AS (
	SELECT w.*,
		(SELECT o.id FROM operations o WHERE o.workspace_id=w.id AND o.generation=w.generation
		 AND o.status IN ('pending','running','waiting') ORDER BY o.created_at DESC,o.id DESC LIMIT 1) AS active_operation_id,
		(SELECT o.id FROM operations o WHERE o.workspace_id=w.id AND o.generation=w.generation
		 AND (o.type IN ('provision','start','rebuild','repair','stop','delete')
			OR (o.type='update' AND o.originating_action='maintenance.update_guest'))
		 ORDER BY o.created_at DESC,o.id DESC LIMIT 1) AS workflow_operation_id,
		CASE w.observed_state WHEN 'running' THEN 'vm-running' WHEN 'stopped' THEN 'stopped'
			WHEN 'deleted' THEN 'deleted' WHEN 'unreachable' THEN 'unreachable' ELSE 'unknown' END AS observed_milestone
	FROM workspace_candidates w
), evidence AS (
	SELECT w.*,o.type AS workflow_kind,o.status AS workflow_status,
		(SELECT m.milestone FROM operation_steps s JOIN lifecycle_steps m ON m.step_key=s.step_key
		 WHERE s.operation_id=o.id AND s.status='succeeded' AND m.confirms
		 ORDER BY s.step_index DESC LIMIT 1) AS verified,
		(SELECT m.milestone FROM operations prior
		 JOIN operation_steps s ON s.operation_id=prior.id JOIN lifecycle_steps m ON m.step_key=s.step_key
		 WHERE prior.workspace_id=w.id AND prior.generation=w.generation
		   AND prior.type IN ('provision','start','rebuild','repair','stop','delete')
		   AND (prior.created_at<o.created_at OR (prior.created_at=o.created_at AND prior.id<o.id))
		   AND s.status='succeeded' AND m.confirms
		 ORDER BY prior.created_at DESC,prior.id DESC,s.step_index DESC LIMIT 1) AS prior_verified,
		(SELECT m.milestone FROM operation_steps s JOIN lifecycle_steps m ON m.step_key=s.step_key
		 WHERE s.operation_id=o.id AND s.status IN ('pending','active') AND o.status IN ('pending','running','waiting')
		   AND NOT (o.type='delete' AND w.observed_state='stopped' AND m.milestone='stopped')
		 ORDER BY s.step_index LIMIT 1) AS target,
		EXISTS (SELECT 1 FROM operation_steps s JOIN lifecycle_steps m ON m.step_key=s.step_key
		WHERE s.operation_id=o.id AND o.status<>'cancelled' AND s.status='failed') AS transition_failed,
		EXISTS (SELECT 1 FROM operation_steps s JOIN lifecycle_steps m ON m.step_key=s.step_key
		WHERE s.operation_id=o.id AND s.transition_timeout_at IS NOT NULL AND o.status IN ('pending','running','waiting')
		   AND NOT EXISTS (
			 SELECT 1 FROM operation_steps confirmed JOIN lifecycle_steps verified ON verified.step_key=confirmed.step_key
			 WHERE confirmed.operation_id=o.id AND confirmed.status='succeeded' AND confirmed.step_index>=s.step_index
			   AND verified.confirms AND verified.milestone=m.milestone)) AS transition_timed_out,
		EXISTS (SELECT 1 FROM operation_steps s WHERE s.operation_id=o.id AND s.step_key='maintenance_boot') AS maintenance_boot
	FROM workflow w LEFT JOIN operations o ON o.id=w.workflow_operation_id
), workspace_lifecycle AS (
	SELECT w.*,
		CASE
		 WHEN observed_state='deleted' THEN 'deleted'
		 WHEN workflow_status IS NULL OR workflow_status='cancelled' THEN observed_milestone
		 WHEN workflow_status='succeeded' AND observed_state<>'running' THEN observed_milestone
		 WHEN workflow_kind='update' AND verified='updated' AND target IS NULL AND NOT transition_failed
			THEN COALESCE(prior_verified,observed_milestone)
		 ELSE COALESCE(verified,CASE
			WHEN workflow_kind='provision' THEN 'unknown'
			WHEN workflow_kind='start' OR maintenance_boot THEN 'stopped'
			WHEN observed_milestone IN ('stopped','unreachable') THEN observed_milestone
			WHEN observed_milestone='vm-running' AND prior_verified IN ('stopped','deleted','provisioned') THEN observed_milestone
			ELSE COALESCE(prior_verified,observed_milestone) END)
		END AS lifecycle_current,
		CASE WHEN observed_state='deleted' THEN NULL WHEN transition_failed THEN 'failed' ELSE target END AS lifecycle_next,
		CASE WHEN observed_state='deleted' THEN 'settled' WHEN transition_failed THEN 'failed'
			WHEN target IS NOT NULL AND transition_timed_out THEN 'timed_out'
			WHEN target IS NOT NULL THEN 'transitioning' ELSE 'settled' END AS lifecycle_mode
	FROM evidence w
)
`

var workspaceDetailQuery = `WITH workspace_candidates AS (SELECT * FROM workspaces WHERE id=$1)` + workspaceLifecycleCTEs + "SELECT " + workspaceProjection + workspaceFrom

func lifecycleStepValues() string {
	steps := workspace.LifecycleSteps()
	values := make([]string, 0, len(steps))
	// The mapping contains only compile-time workspace constants.
	for _, step := range steps {
		values = append(values, fmt.Sprintf("('%s','%s',%t)", step.Key, step.Milestone, step.Confirms))
	}
	return strings.Join(values, ",")
}

// WorkspaceRetentionStatus reports whether the automatic cleanup scheduler can
// commit new deletions. The workspace's original deadline remains independent.
type WorkspaceRetentionStatus struct {
	State      string     `json:"state"`
	GraceUntil *time.Time `json:"graceUntil,omitempty"`
}

// WorkspaceReadHandlers returns the list and detail operations for management.
func WorkspaceReadHandlers(db *sql.DB, origin string, now func() time.Time,
	retention func(time.Time) WorkspaceRetentionStatus, monitors ...*workspace.ServiceMonitor,
) (AuthorizedHandler, AuthorizedHandler) {
	var monitor *workspace.ServiceMonitor
	if len(monitors) > 0 {
		monitor = monitors[0]
	}
	store := auth.NewStore(db)
	list := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodGet, Path: "/workspaces", OperationID: "listWorkspaces", Action: "workspace.list"},
		Resolve: func(_ context.Context, _ *sql.Tx, _ *http.Request, principal auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: "workspace.list", Resource: auth.Resource{Type: "workspace", OwnerID: principal.User.ID}}, nil
		},
		Apply: func(ctx context.Context, tx *sql.Tx, r *http.Request, principal auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			return listWorkspaces(ctx, tx, r, store, principal, now(), monitor)
		},
	}
	detail := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route:   ManagementRoute{Method: http.MethodGet, Path: "/workspaces/{workspaceId}", OperationID: "getWorkspace", Action: "workspace.view"},
		Resolve: resolveWorkspaceView,
		Apply: func(ctx context.Context, tx *sql.Tx, _ *http.Request, principal auth.Principal, target AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			view, err := scanWorkspace(tx.QueryRowContext(ctx, workspaceDetailQuery, target.Resource.ID))
			if err != nil {
				return nil, err
			}
			keepAlivePolicy, err := workspace.ReadKeepAlivePolicy(ctx, tx)
			if err != nil {
				return nil, err
			}
			keepAliveMinutes := keepAlivePolicy.EffectiveMinutes(view.keepAliveOverride)
			var shutdownAt *string
			var inactivityMinutes int64
			if view.DesiredState == "running" {
				baseline := view.createdAt
				if view.LastActivityAt != nil {
					baseline = *view.LastActivityAt
				}
				last, err := time.Parse(time.RFC3339Nano, baseline)
				if err != nil {
					return nil, err
				}
				inactivityMinutes = max(0, int64(now().Sub(last)/time.Minute))
				if keepAliveMinutes > 0 {
					deadline := last.Add(time.Duration(keepAliveMinutes) * time.Minute).UTC().Format(time.RFC3339Nano)
					shutdownAt = &deadline
				}
			}
			resource := auth.Resource{Type: "workspace", ID: view.ID, OwnerID: view.OwnerID, Eligible: true}
			entry, err := serviceEntryTarget(ctx, tx, store, principal, resource)
			if err != nil {
				return nil, err
			}
			enabled, err := claudeCodeEnabled(ctx, tx, principal.InstallationID)
			if err != nil {
				return nil, err
			}
			view.workspaceServiceView, err = projectPrimaryServices(ctx, tx, principal, view, entry, enabled, now(), monitor)
			if err != nil {
				return nil, err
			}
			repairResource, _, err := serviceWorkspace(ctx, tx, view.ID, "repair")
			if err != nil {
				return nil, err
			}
			repairEntry, err := serviceEntryTarget(ctx, tx, store, principal, repairResource)
			if err != nil {
				return nil, err
			}
			maintenance, err := workspace.ReadWorkspaceMaintenance(ctx, tx, view.ID, view.Generation)
			if err != nil {
				return nil, err
			}
			probes := []workspace.ProbeResult{}
			if view.DesiredState == "running" && view.ObservedState == "running" {
				probes, err = workspace.ReadProbeResults(ctx, tx, view.ID, view.Generation, now())
				if err != nil {
					return nil, err
				}
			}
			var lastFailedID *string
			var canStartRepair, canRetryAfterRepair bool
			var canInterruptDeployment bool
			if view.CurrentOperationID != nil && auth.Authorize(principal, "workspace.stop", target.Resource, nil, now()).Allowed {
				deployment, err := workspace.InterruptibleDeployment(ctx, tx, view.ID)
				if err != nil {
					return nil, err
				}
				canInterruptDeployment = deployment == *view.CurrentOperationID
			}
			if view.CurrentOperationID == nil {
				// A later successful workflow supersedes an older failure.
				err := tx.QueryRowContext(ctx, `SELECT CASE WHEN status='failed' THEN id END
					FROM operations WHERE workspace_id=$1 AND generation=$2
					ORDER BY created_at DESC,id DESC LIMIT 1`, view.ID, view.Generation).Scan(&lastFailedID)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, err
				}
				if view.DesiredState == "running" && view.ObservedState == "running" &&
					auth.Authorize(principal, "workspace.repair", target.Resource, nil, now()).Allowed {
					canRetryAfterRepair, err = workspace.RepairActive(ctx, tx, view.ID, view.Generation)
					if err != nil {
						return nil, err
					}
					if lastFailedID != nil && !canRetryAfterRepair {
						canStartRepair, err = workspace.RepairAvailable(ctx, tx, view.ID, view.Generation, now())
						if err != nil {
							return nil, err
						}
					}
				}
			}
			freshness, err := imagecache.ReadWorkspaceFreshness(ctx, tx, view.ID, view.Generation)
			if err != nil {
				return nil, err
			}
			launchOperationID, err := launchlog.WorkspaceOperation(ctx, tx, view.ID)
			if err != nil {
				return nil, err
			}
			// Expose the current entry decision without issuing a grant.
			response := struct {
				workspaceView
				ImageCache               *imagecache.WorkspaceFreshness  `json:"imageCache,omitempty"`
				Probes                   []workspace.ProbeResult         `json:"probes"`
				CanOpenRepair            bool                            `json:"canOpenRepair"`
				CanOpenPreviews          bool                            `json:"canOpenPreviews"`
				CanEditPreviewPorts      bool                            `json:"canEditPreviewPorts"`
				CanEditKeepAlive         bool                            `json:"canEditKeepAlive"`
				KeepAlivePolicy          workspace.KeepAlivePolicy       `json:"keepAlivePolicy"`
				KeepAliveMinutes         int64                           `json:"keepAliveMinutes"`
				KeepAliveOverrideMinutes *int64                          `json:"keepAliveOverrideMinutes"`
				InactivityShutdownAt     *string                         `json:"inactivityShutdownAt"`
				InactivityMinutes        int64                           `json:"inactivityMinutes"`
				CanStartRepair           bool                            `json:"canStartRepair"`
				CanRetryAfterRepair      bool                            `json:"canRetryAfterRepair"`
				CanInterruptDeployment   bool                            `json:"canInterruptDeployment"`
				CanStart                 bool                            `json:"canStart"`
				LaunchOperationID        *string                         `json:"launchOperationId,omitempty"`
				LastFailedOperationID    *string                         `json:"lastFailedOperationId"`
				Retention                *WorkspaceRetentionStatus       `json:"retention,omitempty"`
				Maintenance              *workspace.WorkspaceMaintenance `json:"maintenance,omitempty"`
			}{
				workspaceView: view,
				ImageCache:    freshness,
				Probes:        probes,
				CanOpenRepair: auth.Authorize(principal, repairEntry.Action, repairEntry.Resource, repairEntry.Grants, now()).Allowed,
				CanOpenPreviews: view.DesiredState == "running" && view.ObservedState == "running" && auth.Authorize(principal, entry.Action,
					auth.Resource{Type: "workspace", ID: view.ID, OwnerID: view.OwnerID, Eligible: true}, entry.Grants, now()).Allowed,
				CanEditPreviewPorts:      auth.Authorize(principal, "workspace.update_policy", target.Resource, nil, now()).Allowed,
				CanEditKeepAlive:         auth.Authorize(principal, "workspace.update_policy", target.Resource, nil, now()).Allowed,
				KeepAlivePolicy:          keepAlivePolicy,
				KeepAliveMinutes:         keepAliveMinutes,
				KeepAliveOverrideMinutes: view.keepAliveOverride,
				InactivityShutdownAt:     shutdownAt,
				InactivityMinutes:        inactivityMinutes,
				CanStartRepair:           canStartRepair,
				CanRetryAfterRepair:      canRetryAfterRepair,
				CanInterruptDeployment:   canInterruptDeployment,
				CanStart:                 view.hasProviderVM && auth.Authorize(principal, "workspace.start", target.Resource, nil, now()).Allowed,
				LaunchOperationID:        launchOperationID,
				LastFailedOperationID:    lastFailedID,
				Maintenance:              maintenance,
			}
			if retention != nil && view.RetentionDeadline != nil {
				status := retention(now())
				response.Retention = &status
			}
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(view.Version, 10)))
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(response)
			}), nil
		},
	}
	return list, detail
}

func resolveWorkspaceView(ctx context.Context, tx *sql.Tx, r *http.Request, principal auth.Principal) (AuthorizationTarget, error) {
	id := r.PathValue("workspaceId")
	if !ValidUUID(id) {
		return AuthorizationTarget{}, Problem{Status: 400, Code: "request.invalid_id", Title: "Invalid workspace identifier"}
	}
	resource := auth.Resource{Type: "workspace", ID: id}
	err := tx.QueryRowContext(ctx, `SELECT owner_user_id FROM workspaces WHERE id=$1`, id).Scan(&resource.OwnerID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && resource.OwnerID != principal.User.ID && principal.User.Role != "administrator") {
		return AuthorizationTarget{}, Problem{Status: 404, Code: "workspace.not_found", Title: "Workspace not found"}
	}
	if err != nil {
		return AuthorizationTarget{}, err
	}
	return AuthorizationTarget{Action: "workspace.view", Resource: resource}, nil
}

func listWorkspaces(ctx context.Context, tx *sql.Tx, r *http.Request, store *auth.Store, principal auth.Principal, now time.Time, monitor *workspace.ServiceMonitor) (http.Handler, error) {
	q, err := workspaceInventoryQuery(r.URL.Query(), principal)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, q.statement, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []inventoryCandidate
	for rows.Next() {
		var key *string
		view, err := scanWorkspace(rows, &key)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, inventoryCandidate{item: workspaceListItem{workspaceView: view}, cursor: inventoryCursor{inventoryOrder: q.inventoryOrder, Value: key, ID: view.ID}})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Additional reads use the same authorization transaction after releasing the rows.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	enabled, err := claudeCodeEnabled(ctx, tx, principal.InstallationID)
	if err != nil {
		return nil, err
	}
	matches := candidates[:0]
	for _, c := range candidates {
		v := &c.item
		resource := auth.Resource{Type: "workspace", ID: v.ID, OwnerID: v.OwnerID, Eligible: true}
		entry, err := serviceEntryTarget(ctx, tx, store, principal, resource)
		if err != nil {
			return nil, err
		}
		v.workspaceServiceView, err = projectPrimaryServices(ctx, tx, principal, v.workspaceView, entry, enabled, now, monitor)
		if err != nil {
			return nil, err
		}
		v.Services = v.availableServices()
		if q.matchServices(&c) {
			matches = append(matches, c)
		}
	}
	result := q.page(matches)
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}), nil
}

type workspaceServiceView struct {
	ServiceStates       map[string]string `json:"serviceStates"`
	ServiceReasons      map[string]string `json:"serviceReasons,omitempty"`
	RequestableServices []string          `json:"requestableServices"`
	CanOpenIDE          bool              `json:"canOpenIde"`
}

func (v workspaceView) availableServices() []string {
	services := []string{}
	for _, id := range v.RequestableServices {
		if v.DesiredState == "stopped" || v.ServiceStates[id] == workspace.ServiceAvailable {
			services = append(services, id)
		}
	}
	return services
}

// projectPrimaryServices checks the same current authority and durable attempt
// for inventory and detail. A read never starts a service or requests a grant.
func projectPrimaryServices(ctx context.Context, tx *sql.Tx, p auth.Principal, v workspaceView, entry AuthorizationTarget, claudeEnabled bool, now time.Time, monitor *workspace.ServiceMonitor) (workspaceServiceView, error) {
	out := workspaceServiceView{ServiceStates: map[string]string{}, RequestableServices: []string{}}
	if !auth.Authorize(p, entry.Action, entry.Resource, entry.Grants, now).Allowed {
		return out, nil
	}
	ids := []string{workspace.ProbeCodeServer, workspace.ServiceSSH}
	if claudeEnabled {
		ids = append(ids, workspace.ServiceClaude)
	}
	if v.DesiredState == "stopped" && v.ObservedState == "stopped" && auth.Authorize(p, "workspace.start", entry.Resource, nil, now).Allowed {
		start, err := workspace.ReadSSHStart(ctx, tx, v.ID, v.Generation, "", now)
		if err != nil {
			return out, err
		}
		if start.CanStart {
			out.RequestableServices = ids
		}
		return out, nil
	}
	if v.DesiredState != "running" {
		return out, nil
	}
	start, err := workspace.ReadServiceStartup(ctx, tx, v.ID, now)
	if err != nil {
		return out, err
	}
	if start.WorkspaceID == "" {
		// A running workspace predating the journal needs new proof. Keep
		// repair and other explicitly selected workflows on their own routes.
		if v.ObservedState == "running" && v.CurrentOperationID == nil && v.Lifecycle.WorkflowOperationID == nil {
			for _, id := range ids {
				out.ServiceStates[id] = workspace.ServiceUnknown
			}
		}
		return out, nil
	}
	var live map[string]workspace.ServiceObservation
	if monitor != nil {
		live = monitor.Snapshot(v.ID)
	}
	for _, id := range ids {
		state, reason := workspace.ServiceUnknown, ""
		if start.Starting {
			state = workspace.ServiceStarting
			if !now.Before(start.AdmittedAt.Add(workspace.ServiceStartupTimeout)) {
				state, reason = workspace.ServiceTimedOut, "Workspace service startup timed out."
			}
		}
		o, ok := live[id]
		if ok && o.InstallationID == start.InstallationID && o.Generation == start.Generation && o.OperationID == start.OperationID && o.DispatchVersion == start.DispatchVersion &&
			o.ManualStopVersion == start.ManualStopVersion && o.PrimaryID == start.PrimaryID {
			state, reason = o.State, o.Reason
			if state == workspace.ServiceAvailable && (!start.Probeable || !now.Before(o.ExpiresAt)) {
				state, reason = workspace.ServiceUnknown, ""
			}
		}
		if start.GateFailure != "" {
			state, reason = workspace.ServiceFailed, start.GateFailure
		}
		out.ServiceStates[id] = state
		if reason != "" {
			if out.ServiceReasons == nil {
				out.ServiceReasons = make(map[string]string)
			}
			out.ServiceReasons[id] = reason
		}
		if state == workspace.ServiceStarting || state == workspace.ServiceAvailable {
			out.RequestableServices = append(out.RequestableServices, id)
		}
	}
	out.CanOpenIDE = out.ServiceStates[workspace.ProbeCodeServer] == workspace.ServiceAvailable
	return out, nil
}

func scanWorkspace(row interface{ Scan(...any) error }, extra ...any) (workspaceView, error) {
	var view workspaceView
	var previewJSON string
	columns := []any{&view.ID, &view.OwnerID, &view.OwnerName, &view.TemplateID, &view.TemplateRevision, &view.PlatformRelease, &view.ProviderKind,
		&view.DesiredState, &view.ObservedState, &view.Generation,
		&view.Resources.CPUCount, &view.Resources.MemoryMiB, &view.Resources.DiskMiB,
		&view.CurrentOperationID, &view.LastActivityAt, &view.RetentionDeadline, &view.Version, &previewJSON, &view.Name,
		&view.keepAliveOverride, &view.createdAt, &view.Lifecycle.Current, &view.Lifecycle.Next, &view.Lifecycle.Mode,
		&view.Lifecycle.WorkflowOperationID, &view.hasProviderVM}
	err := row.Scan(append(columns, extra...)...)
	if err != nil {
		return view, err
	}
	view.PreviewPorts, err = workspace.ParsePreviewPorts(previewJSON)
	return view, err
}
