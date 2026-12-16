package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jflatten/ShiftBox/internal/cryptostore"
)

// CredentialPurpose keeps repository and collector material out of application secret scopes.
type CredentialPurpose string

const (
	RepositoryCredential CredentialPurpose = "repository"
	ExportBearer         CredentialPurpose = "export_bearer"
	ExportHeaders        CredentialPurpose = "export_headers"
	ExportPrivateKey     CredentialPurpose = "export_private_key"
	ExportCertificate    CredentialPurpose = "export_certificate"
	ExportCA             CredentialPurpose = "export_ca"
)

// CredentialContext binds ciphertext to one installation, purpose and controller-owned target identity.
func CredentialContext(installation string, purpose CredentialPurpose, target string) (cryptostore.Context, error) {
	switch purpose {
	case RepositoryCredential, ExportBearer, ExportHeaders, ExportPrivateKey, ExportCertificate, ExportCA:
	default:
		return cryptostore.Context{}, errors.New("invalid security credential purpose")
	}
	if strings.TrimSpace(installation) == "" || strings.TrimSpace(target) == "" {
		return cryptostore.Context{}, errors.New("missing security credential binding")
	}
	return cryptostore.Context{
		KeyVersion: 1, RecordType: "security_credential", Scope: "installation",
		OwnerID: installation, RecordID: target, Name: string(purpose),
	}, nil
}

// SaveRepository runs under the settings revision lock. A URL change never
// carries a credential or a selected policy to a different remote.
func (e *Exporter) SaveRepository(ctx context.Context, tx *sql.Tx, endpoint, method, token string) error {
	var old, id, previous string
	var pinned bool
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(repository,''),COALESCE(credential_id,''),repository_auth,
 snapshot_id IS NOT NULL OR EXISTS(SELECT 1 FROM security_project_policies WHERE snapshot_id IS NOT NULL)
 FROM security_settings WHERE singleton=1`).Scan(&old, &id, &previous, &pinned)
	if err != nil {
		return err
	}
	if endpoint != old && pinned {
		return ErrConflict
	}
	if endpoint != "" && ValidateRepository(endpoint) != nil {
		return ErrRepository
	}
	if method == "" {
		method = "none"
		if old == endpoint {
			method = previous
		}
		if token != "" {
			method = "manual"
		}
	}
	if method != "manual" && token != "" {
		return ErrRepository
	}
	var next string
	switch method {
	case "manual":
		if endpoint == "" || len(token) > 8192 || strings.ContainsAny(token, "\r\n\x00") {
			return ErrRepository
		}
		if token == "" {
			if old != endpoint || id == "" {
				return ErrRepository
			}
			next = id
		} else {
			if e == nil {
				return ErrRepository
			}
			next, err = e.seal(ctx, tx, endpoint, map[CredentialPurpose]string{RepositoryCredential: token})
			if err != nil {
				return err
			}
		}
	case "bitbucket":
		if !strings.HasPrefix(endpoint, "https://bitbucket.org/") || e == nil || e.BitbucketConfigured == nil || e.BitbucketToken == nil {
			return ErrRepository
		}
		enabled, err := e.BitbucketConfigured(ctx, tx)
		if err != nil || !enabled {
			return ErrRepository
		}
	case "github_app":
		if e == nil || e.GitHubToken == nil || !strings.HasPrefix(endpoint, "https://github.com/") {
			return ErrRepository
		}
	case "none":
	default:
		return ErrRepository
	}
	_, err = tx.ExecContext(ctx, `UPDATE security_settings SET repository=NULLIF($1,''),repository_auth=$2,credential_id=NULLIF($3,'') WHERE singleton=1`, endpoint, method, next)
	if err == nil && id != "" && id != next {
		_, err = tx.ExecContext(ctx, "DELETE FROM protected_values WHERE id=$1", id)
	}
	return err
}

func (e *Exporter) ReadRepository(ctx context.Context, tx *sql.Tx) (Repository, int64, string, error) {
	var r Repository
	var rev int64
	var id, method string
	err := tx.QueryRowContext(ctx, `SELECT revision,COALESCE(repository,''),repository_auth,COALESCE(credential_id,'') FROM security_settings WHERE singleton=1`).Scan(&rev, &r.URL, &method, &id)
	if err != nil || method != "manual" {
		return r, rev, method, err
	}
	var raw string
	var values map[CredentialPurpose]cryptostore.Value
	if e == nil || e.cipher == nil || tx.QueryRowContext(ctx, "SELECT value_json FROM protected_values WHERE id=$1", id).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &values) != nil {
		return Repository{}, 0, "", ErrRepository
	}
	binding, err := CredentialContext(e.installation, RepositoryCredential, r.URL+"#"+id)
	if err != nil {
		return Repository{}, 0, "", ErrRepository
	}
	data, err := e.cipher.Open(binding, values[RepositoryCredential])
	if err != nil {
		return Repository{}, 0, "", ErrRepository
	}
	r.Token = string(data)
	clear(data)
	return r, rev, method, nil
}
