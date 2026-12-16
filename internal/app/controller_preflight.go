package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/secret"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

// ControllerState carries the active database and trust material loaded at startup.
type ControllerState struct {
	SecurityExport     *security.Exporter
	PrimaryServices    *PrimaryServices
	DB                 *sql.DB
	localCredentials   sync.Mutex
	Installation       ActiveInstallation
	BrowserTLS         tls.Certificate
	GuestCA            *guest.Authority
	DexPostgres        *identity.DexPostgres
	Secrets            *secret.Service
	cipher             *cryptostore.Store
	browserRoots       *x509.CertPool
	runtime            *config.ControllerRuntime
	browserReplacement atomic.Pointer[servedBrowserCertificate]
	browserACME        *browserACME
	retentionMaximum   *int64
	retentionGrace     time.Duration
	retentionStatus    atomic.Pointer[retentionSnapshot]
	imageCache         *imageCacheRuntime
	workspaceLogs      workspacelog.Store
	githubAppSetup     *githubAppSetup
}

// LockLocalCredentials serializes native enrollment writes and credential resets
// so the proxy can recheck the attempt cutoff immediately before forwarding.
func (s *ControllerState) LockLocalCredentials() func() {
	s.localCredentials.Lock()
	return s.localCredentials.Unlock
}

// Close releases the authoritative database on shutdown or failed composition.
func (s *ControllerState) Close() error {
	if s.imageCache != nil {
		return errors.Join(s.imageCache.Close(), s.DB.Close())
	}
	return s.DB.Close()
}

// GitHub binds a configured App to the active installation's protected store.
func (s *ControllerState) GitHub(clientID, clientSecret string, installationID int64) (*identity.GitHub, error) {
	return identity.NewGitHub(s.DB, s.cipher, clientID, clientSecret, installationID, time.Now)
}

// PreflightController loads the database and retained TLS material before any
// listener can be opened. It uses the system roots for browser certificates.
func PreflightController(ctx context.Context, cfg config.Config) (*ControllerState, error) {
	return preflightController(ctx, cfg, OpenActiveDatabase)
}

// PreflightServingController admits recovery state only with a durable review.
func PreflightServingController(ctx context.Context, cfg config.Config) (*ControllerState, error) {
	return preflightController(ctx, cfg, openServingDatabase)
}

func preflightController(ctx context.Context, cfg config.Config,
	open func(context.Context, config.Config) (*sql.DB, ActiveInstallation, error)) (*ControllerState, error) {
	db, active, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	state, err := loadControllerState(ctx, db, active, cfg)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return state, nil
}

func loadControllerState(ctx context.Context, db *sql.DB, active ActiveInstallation, cfg config.Config) (*ControllerState, error) {
	dir := cfg.InstallationDir
	cipher, err := loadControllerCipher(dir)
	if err != nil {
		conditionErr := database.Transaction(ctx, db, func(tx *sql.Tx) error {
			return writeOperationalCondition(ctx, tx, keyUnavailable, true, time.Now())
		})
		return nil, errors.Join(err, conditionErr)
	}

	now := time.Now()
	authority, err := LoadInstallationCA(dir, active.InstallationID, cipher, now)
	if err != nil {
		return nil, err
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, errors.New("cannot load system certificate trust")
	}
	browser, err := config.LoadBrowserCertificate(ctx, db, active.InstallationID,
		active.Settings.BrowserCertificateID, cipher, roots, now)
	if err != nil && (cfg.LetsEncryptEmail == "" || active.RecoveryReviewID != "" || !errors.Is(err, config.ErrInvalidBrowserCertificate)) {
		return nil, errors.New("cannot validate the active browser certificate")
	}
	state := &ControllerState{DB: db, Installation: active, BrowserTLS: browser, GuestCA: authority,
		Secrets: secret.NewService(cipher), cipher: cipher, browserRoots: roots, runtime: cfg.Runtime,
		retentionMaximum: cfg.WorkspaceRetentionMaximumSeconds, retentionGrace: cfg.RetentionOutageGrace()}
	if cfg.LetsEncryptEmail != "" {
		hosts, hostErr := config.NewServiceHosts(active.Settings.ManagementOrigin, active.Settings.IDEHostPattern, active.Settings.PreviewHostPattern)
		if hostErr != nil {
			return nil, hostErr
		}
		state.browserACME = newBrowserACME(dir, cfg.LetsEncryptEmail, hosts, roots)
		if err != nil {
			input, pair, err := state.browserACME.ensure(ctx)
			if err != nil {
				return nil, err
			}
			defer clear(input.KeyPEM)
			if _, err := state.activateManagedBrowserCertificate(ctx, input, pair); err != nil {
				return nil, err
			}
			if err := state.browserACME.record("succeeded"); err != nil {
				return nil, err
			}
		}
	}
	if active.Settings.DataProfile == "postgres" {
		state.DexPostgres, err = loadPostgresDexStorage(ctx, db, active.InstallationID, cfg.PostgresURI, cipher)
		if err != nil {
			return nil, err
		}
	}
	return state, nil
}

func loadControllerCipher(dir string) (*cryptostore.Store, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("controller requires a private installation directory")
	}
	key, err := cryptostore.LoadKey(filepath.Join(dir, "installation.key"))
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return cryptostore.New(key)
}
