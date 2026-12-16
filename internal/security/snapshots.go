package security

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/google/uuid"
)

const validatorVersion = "v1"

var ErrSnapshot = errors.New("invalid security snapshot")

type Snapshot struct {
	FalcoPaths       Paths     `json:"falcoPaths,omitempty"`
	PremptiPaths     Paths     `json:"premptiPaths,omitempty"`
	ID               string    `json:"id"`
	Repository       string    `json:"repository"`
	Commit           string    `json:"commit"`
	Label            string    `json:"label"`
	Digest           string    `json:"digest"`
	ValidatorVersion string    `json:"validatorVersion"`
	Manifest         Manifest  `json:"manifest"`
	ValidatedAt      time.Time `json:"validatedAt"`
}

func ValidateSnapshot(repository string, selection Selection, raw []byte) (Snapshot, error) {
	if selection.Label == "" {
		selection.Label = selection.Commit
	}
	if ValidateRepository(repository) != nil || !selection.Valid() || !refLabel.MatchString(selection.Label) {
		return Snapshot{}, ErrSnapshot
	}
	m, err := ParseManifest("100644", raw)
	if err != nil {
		return Snapshot{}, err
	}
	if !matchingFiles(m, selection.FalcoPaths, selection.PremptiPaths) {
		return Snapshot{}, ErrSnapshot
	}
	digest, err := ManifestDigest(m)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		FalcoPaths: selection.FalcoPaths, PremptiPaths: selection.PremptiPaths, ID: uuid.NewString(), Repository: repository, Commit: selection.Commit, Label: selection.Label,
		Digest: digest, ValidatorVersion: validatorVersion, Manifest: m, ValidatedAt: time.Now().UTC(),
	}, nil
}

func matchingFiles(m Manifest, falco, prempti Paths) bool {
	if len(m.Falco) == 0 || len(m.Prempti) == 0 {
		return false
	}
	matches := func(root *NativeFile, paths Paths) bool {
		if root == nil {
			return len(paths) == 0
		}
		if len(paths) != 1+len(root.Additional) || paths[0] != root.Path {
			return false
		}
		for i, f := range root.Additional {
			if paths[i+1] != f.Path {
				return false
			}
		}
		return true
	}
	return matches(m.Falco[0].Native, falco) && matches(m.Prempti[0].Native, prempti)
}

func (s Snapshot) verify() error {
	if !matchingFiles(s.Manifest, s.FalcoPaths, s.PremptiPaths) || s.ID == "" || ValidateRepository(s.Repository) != nil || !fullCommit.MatchString(s.Commit) || !refLabel.MatchString(s.Label) || s.ValidatedAt.IsZero() || s.ValidatorVersion != validatorVersion {
		return ErrSnapshot
	}
	if digest, err := ManifestDigest(s.Manifest); err != nil || digest != s.Digest {
		return ErrSnapshot
	}
	return nil
}

// CacheSnapshot runs in the freshly authorized post-fetch transaction.
// Serialize with repository replacement even if the same commit was already
// reviewed, and return the original immutable pin on an identical retry.
func CacheSnapshot(ctx context.Context, tx *sql.Tx, revision int64, s Snapshot) (Snapshot, error) {
	if err := s.verify(); err != nil {
		return Snapshot{}, err
	}
	var current int64
	err := tx.QueryRowContext(ctx, `UPDATE security_settings SET revision=revision
 WHERE singleton=1 AND revision=$1 AND repository=$2 RETURNING revision`, revision, s.Repository).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrConflict
	}
	if err != nil {
		return Snapshot{}, err
	}
	runtime, err := json.Marshal(s.Manifest.Falco)
	if err != nil {
		return Snapshot{}, ErrSnapshot
	}
	agent, err := json.Marshal(s.Manifest.Prempti)
	if err != nil {
		return Snapshot{}, ErrSnapshot
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO security_snapshots
 (id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at,falco_path,prempti_path)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING`,
		s.ID, s.Repository, s.Commit, s.Label, s.Manifest.Version, string(runtime), string(agent), s.Digest, s.ValidatorVersion, stamp(s.ValidatedAt), s.FalcoPaths, s.PremptiPaths)
	if err != nil {
		return Snapshot{}, err
	}
	var id string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM security_snapshots WHERE repository=$1 AND commit_id=$2 AND falco_path=$3 AND prempti_path=$4`, s.Repository, s.Commit, s.FalcoPaths, s.PremptiPaths).Scan(&id); err != nil {
		return Snapshot{}, err
	}
	pin, err := LoadSnapshot(ctx, tx, s.Repository, id)
	if err != nil {
		return Snapshot{}, err
	}
	if pin.Digest != s.Digest {
		return Snapshot{}, ErrConflict
	}
	return pin, nil
}

// LoadSnapshot validates the pair against the current engine catalog without
// consulting mutable remote refs. Issued and previous pins remain available.
func LoadSnapshot(ctx context.Context, tx *sql.Tx, repository, id string) (Snapshot, error) {
	var s Snapshot
	var runtime, agent, at string
	err := tx.QueryRowContext(ctx, `SELECT id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at,falco_path,prempti_path
 FROM security_snapshots WHERE repository=$1 AND id=$2`, repository, id).Scan(
		&s.ID, &s.Repository, &s.Commit, &s.Label, &s.Manifest.Version, &runtime, &agent, &s.Digest, &s.ValidatorVersion, &at, &s.FalcoPaths, &s.PremptiPaths)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrSnapshot
	}
	if err != nil {
		return Snapshot{}, err
	}
	s.ValidatedAt, err = time.Parse(time.RFC3339Nano, at)
	if err != nil || json.Unmarshal([]byte(runtime), &s.Manifest.Falco, json.RejectUnknownMembers(true)) != nil ||
		json.Unmarshal([]byte(agent), &s.Manifest.Prempti, json.RejectUnknownMembers(true)) != nil || s.verify() != nil {
		return Snapshot{}, ErrSnapshot
	}
	return s, nil
}
