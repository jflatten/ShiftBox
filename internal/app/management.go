package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/imagecache"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// ManagementServices groups the handlers built from one active installation.
type ManagementServices struct {
	Session      *web.SessionHandler
	Handlers     map[string]web.AuthorizedHandler
	GitCallbacks http.Handler
	Bitbucket    *identity.Bitbucket
}

// NewManagementServices binds workspace, template, operation, capacity, and Git
// services to shared controller state. The active router checks its catalog
// separately from the protected setup listener.
func NewManagementServices(state *ControllerState, journal *operation.Journal,
	registry *proxy.Registry, launchPolicy web.WorkspaceLaunchPolicy, github *identity.GitHub, passwords identity.PasswordAdmin, now func() time.Time, tunnels ...*proxy.Tunnels,
) (ManagementServices, error) {
	if state == nil || state.DB == nil || journal == nil || registry == nil || now == nil {
		return ManagementServices{}, errors.New("management services are incompletely configured")
	}
	db, settings := state.DB, state.Installation.Settings
	if state.retentionMaximum != nil {
		launchPolicy.RetentionMaximum = state.retentionMaximum
	}
	origin := settings.ManagementOrigin
	bitbucket := identity.NewBitbucket(db, state.cipher, state.Installation.InstallationID, origin, now)
	launchPolicy.Bitbucket = bitbucket
	hosts, err := config.NewServiceHosts(origin, settings.IDEHostPattern, settings.PreviewHostPattern)
	if err != nil {
		return ManagementServices{}, err
	}
	var monitor *workspace.ServiceMonitor
	if len(tunnels) == 1 {
		state.PrimaryServices = newPrimaryServices(db, tunnels[0], hosts, now, &state.workspaceLogs)
		monitor = state.PrimaryServices.Monitor
	}
	listWorkspaces, getWorkspace := web.WorkspaceReadHandlers(db, origin, now, state.workspaceRetentionStatus, monitor)
	getOperation, streamEvents := web.OperationHandlers(db, origin, now, journal, registry)
	listTemplates, createTemplate, reviseTemplate := web.TemplateHandlers(db, origin, now, uuid.NewString)
	grantTemplate, revokeTemplate := web.TemplateGrantHandlers(db, origin, now)
	readSharing, updateSharing := web.TemplateSharingHandlers(db, origin, now)
	updateSharing = fenceBuiltImageRevocation(updateSharing, registry)
	reviseTemplate = fenceBuiltImageRevocation(reviseTemplate, registry)
	revokeTemplate = fenceBuiltImageRevocation(revokeTemplate, registry)
	updateTemplate := fenceBuiltImageRevocation(web.TemplateUpdateHandler(db, origin, now), registry)
	budget, resourceProfile := web.CapacityHandlers(db, origin, now, uuid.NewString, launchPolicy)
	publishNotice, listNotices, noticeReceipt := web.NoticeHandlers(db, origin, now, uuid.NewString)
	listMaintenance, createMaintenance := web.MaintenanceHandlers(db, origin, now, journal)
	defaultCachePath := filepath.Join(string(filepath.Separator), "var", "lib", "shiftbox", "cache", "registry")
	var cacheStatus func(context.Context) (imagecache.RuntimeStatus, error)
	var applyBuiltImagePolicy func(imagecache.BuiltPolicy)
	var builtImageAvailability func() string
	if state.imageCache != nil {
		defaultCachePath, cacheStatus = state.imageCache.defaultPath, state.imageCache.status
		applyBuiltImagePolicy = func(policy imagecache.BuiltPolicy) { state.imageCache.applyBuiltImagePolicy(policy, registry) }
		builtImageAvailability = state.imageCache.builtImageAvailability
	}
	getImageCache, updateImageCache := web.ImageCacheHandlers(db, origin, now, journal, defaultCachePath, cacheStatus)
	updateBuiltImagePolicy := web.BuiltImagePolicyHandler(db, origin, now, applyBuiltImagePolicy, builtImageAvailability)
	getClaudeCode, updateClaudeCode := web.ClaudeCodeSettingsHandlers(db, origin, now)
	getSessionTimeout, updateSessionTimeout := web.SessionTimeoutHandlers(db, origin, now)
	handlers := web.GitAuthorizationHandlers(db, origin, now, github)
	handlers["getVSCodeSettings"], handlers["updateVSCodeSettings"] = web.VSCodeSettingsHandlers(db, origin, now)
	handlers["getDotfilesPreference"], handlers["updateDotfilesPreference"] = web.DotfilesPreferenceHandlers(db, origin, now, github, bitbucket)
	for id, handler := range web.BitbucketHandlers(db, origin, now, bitbucket) {
		switch id {
		case "revokeBitbucketAuthorization", "saveBitbucketSettings", "disableBitbucketSettings":
			handler = fenceBuiltImageRevocation(handler, registry)
		}
		handlers[id] = handler
	}
	for id, handler := range state.githubAppHandlers(now) {
		handlers[id] = handler
	}
	handlers["revokeGitAuthorization"] = fenceBuiltImageRevocation(handlers["revokeGitAuthorization"], registry)
	for id, handler := range web.SecretHandlers(db, origin, state.Secrets, now) {
		handlers[id] = handler
	}
	for _, handler := range web.ResourceProfileHandlers(db, origin, now, launchPolicy) {
		handlers[handler.Route.OperationID] = handler
	}
	for _, handler := range web.GroupHandlers(db, origin, now) {
		if handler.Route.OperationID == "updateGroup" || handler.Route.OperationID == "deleteGroup" {
			handler = fenceBuiltImageRevocation(handler, registry)
		}
		handlers[handler.Route.OperationID] = handler
	}
	listConnectionGrants, revokeConnectionGrant := web.WorkspaceConnectionGrantHandlers(db, origin, now, registry)
	for _, handler := range []web.AuthorizedHandler{
		listConnectionGrants, revokeConnectionGrant,
		web.WorkspaceServiceOpenHandler(db, origin, now, journal, registry, hosts, monitor),
		web.WorkspaceServiceEventsHandler(db, origin, now, registry, monitor),
		web.WorkspaceLogsHandler(db, origin, now, registry, &state.workspaceLogs),
		listWorkspaces, getWorkspace, getOperation, streamEvents, listTemplates, createTemplate, reviseTemplate, budget, resourceProfile,
		web.TemplateCatalogHandler(db, origin, now, launchPolicy),
		web.RetireAMIHandler(db, origin, now),
		web.InfrastructureStatusHandler(db, origin, now, launchPolicy.Capabilities),
		getImageCache, updateImageCache, updateBuiltImagePolicy, getSessionTimeout, updateSessionTimeout,
		getClaudeCode, updateClaudeCode,
		web.KeepAlivePolicyHandler(db, origin, now),
		web.LaunchLogRetentionHandler(db, origin, now),
		web.NetworkPolicyHandler(db, origin, now, uuid.NewString, launchPolicy.Capabilities),
		state.browserCertificateHandler(journal, now),
		state.browserCertificateReadHandler(now),
		activePasswordHandler(db, origin, registry, passwords, now, &state.localCredentials),
		resetPasswordHandler(db, origin, registry, passwords, now, &state.localCredentials),
		resetAuthenticatorHandler(db, origin, registry, passwords, now, &state.localCredentials),
		state.createLocalUserHandler(passwords, now),
		web.ListUsersHandler(db, origin, now),
		web.ListAuditEventsHandler(db, origin, now),
		publishNotice, listNotices, noticeReceipt, listMaintenance, createMaintenance,
		web.UpdateMembershipHandler(db, origin, now, registry, journal),
		updateTemplate, grantTemplate, revokeTemplate, readSharing, updateSharing,
		web.WorkspaceLaunchHandler(db, origin, now, journal, launchPolicy),
		web.WorkspacePowerHandler(db, origin, now, journal, registry),
		web.WorkspacePolicyHandler(db, origin, now, launchPolicy, registry),
		*web.WorkspaceEntryGrantHandler(db, origin, now, hosts, monitor),
	} {
		switch handler.Route.OperationID {
		case "updateMembership", "updateClaudeCodeSettings":
			if monitor != nil {
				handler = web.RefreshServiceViewsOnCommit(handler, monitor, state.PrimaryServices.restore)
			}
		case "revokeWorkspaceConnectionGrant":
			if monitor != nil {
				handler = web.RefreshServiceViewsOnCommit(handler, monitor)
			}
		}
		handlers[handler.Route.OperationID] = handler
	}
	if state.SecurityExport == nil {
		state.SecurityExport = security.NewExporter(db, state.cipher, state.Installation.InstallationID, origin, now)
	}
	if state.githubAppSetup != nil && !state.githubAppSetup.fileManaged {
		state.SecurityExport.GitHubToken = state.githubAppSetup.securityToken
	}
	state.SecurityExport.BitbucketToken = bitbucket.AccessToken
	state.SecurityExport.BitbucketConfigured = func(ctx context.Context, tx *sql.Tx) (bool, error) {
		settings, err := bitbucket.Settings(ctx, tx)
		return settings.State == "configured", err
	}
	for _, h := range web.SecurityHandlers(db, origin, now, registry, state.SecurityExport) {
		handlers[h.Route.OperationID] = h
	}
	callbacks := http.NewServeMux()
	callbacks.Handle("/api/v1/git/authorization/callback", web.GitAuthorizationCallback(origin, github))
	callbacks.Handle("/api/v1/git/bitbucket/authorization/callback", web.BitbucketCallback(origin, bitbucket))
	return ManagementServices{
		Session: web.NewSessionHandler(db, origin, registry, now), Handlers: handlers,
		GitCallbacks: callbacks, Bitbucket: bitbucket,
	}, nil
}

// NewManagementSite mounts the API, login and identity handlers alongside the
// embedded browser assets. The caller serves it only on the management origin.
func NewManagementSite(api, login, dex, assets http.Handler, workstation ...http.Handler) (http.Handler, error) {
	if api == nil || login == nil || dex == nil || assets == nil || len(workstation) > 1 {
		return nil, errors.New("management site is incompletely configured")
	}
	mux := http.NewServeMux()
	if len(workstation) == 1 && workstation[0] != nil {
		mux.Handle("/api/v1/ssh/", workstation[0])
		mux.Handle("/api/v1/account/paired-helpers", workstation[0])
		mux.Handle("/api/v1/account/paired-helpers/", workstation[0])
	}
	mux.Handle("/api/v1/", api)
	mux.Handle("/auth/", login)
	mux.Handle("/dex/", dex)
	mux.Handle("/setup", http.NotFoundHandler())
	mux.Handle("/setup/", http.NotFoundHandler())
	mux.Handle("/", assets)
	return mux, nil
}
