package template

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// ErrAcknowledgmentRequired prevents a new recipient from gaining access to
// project secrets until the manager explicitly acknowledges that consequence.
var ErrAcknowledgmentRequired = errors.New("acknowledge project secret access")

// RecipientOption exposes only what a project manager needs to select a recipient.
type RecipientOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SharingView lists eligible recipients and the project's explicit selections.
// Group members are evaluated at access time and never copied into UserIDs.
type SharingView struct {
	Users    []RecipientOption `json:"users"`
	Groups   []RecipientOption `json:"groups"`
	UserIDs  []string          `json:"userIds"`
	GroupIDs []string          `json:"groupIds"`
	Version  string            `json:"version"`
}

// SharingChange replaces the reviewed selections in one transaction.
type SharingChange struct {
	UserIDs     []string `json:"userIds"`
	GroupIDs    []string `json:"groupIds"`
	Version     string   `json:"version"`
	Acknowledge bool     `json:"acknowledgeProjectSecretExposure"`
}

// Sharing reads choices and selections together so the version describes the
// exact set the manager reviewed, including grants created by older clients.
func Sharing(ctx context.Context, tx *sql.Tx, project string) (SharingView, error) {
	view := SharingView{Users: []RecipientOption{}, Groups: []RecipientOption{}, UserIDs: []string{}, GroupIDs: []string{}}
	rows, err := tx.QueryContext(ctx, `SELECT 'user' AS kind,u.id AS id,
		CASE WHEN COALESCE(u.display_name,'')='' THEN u.primary_email ELSE u.display_name || ' (' || u.primary_email || ')' END AS label,
		g.user_id IS NOT NULL AS selected
		FROM project_templates t CROSS JOIN users u
		LEFT JOIN template_grants g ON g.template_id=t.id AND g.user_id=u.id AND g.revoked_at IS NULL
		WHERE t.id=$1 AND (g.user_id IS NOT NULL OR (t.state='active' AND u.membership_state='active' AND u.id<>t.owner_user_id))
		UNION ALL
		SELECT 'group',ug.id,ug.name,g.group_id IS NOT NULL
		FROM project_templates t CROSS JOIN user_groups ug
		LEFT JOIN template_group_grants g ON g.template_id=t.id AND g.group_id=ug.id AND g.revoked_at IS NULL
		WHERE t.id=$1 AND (t.state='active' OR g.group_id IS NOT NULL)
		ORDER BY kind,label,id`, project)
	if err != nil {
		return SharingView{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var option RecipientOption
		var selected bool
		if err := rows.Scan(&kind, &option.Value, &option.Label, &selected); err != nil {
			return SharingView{}, err
		}
		options, ids := &view.Users, &view.UserIDs
		if kind == "group" {
			options, ids = &view.Groups, &view.GroupIDs
		}
		*options = append(*options, option)
		if selected {
			*ids = append(*ids, option.Value)
		}
	}
	if err := rows.Err(); err != nil {
		return SharingView{}, err
	}
	slices.Sort(view.UserIDs)
	slices.Sort(view.GroupIDs)
	data, err := json.Marshal([2][]string{view.UserIDs, view.GroupIDs})
	if err != nil {
		return SharingView{}, err
	}
	digest := sha256.Sum256(data)
	view.Version = hex.EncodeToString(digest[:])
	return view, nil
}

// ReplaceLaunchRecipients serializes with group mutations and legacy grant
// operations. Omitted recipient lists cannot accidentally revoke everyone's access.
func ReplaceLaunchRecipients(ctx context.Context, tx *sql.Tx, project, actor string, change SharingChange, now time.Time) error {
	if change.UserIDs == nil || change.GroupIDs == nil || change.Version == "" {
		return ErrInvalidInput
	}
	if _, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE singleton=1 AND state='active'"); err != nil {
		return err
	}
	if err := lockTemplate(ctx, tx, project); err != nil {
		return err
	}
	current, err := Sharing(ctx, tx, project)
	if err != nil {
		return err
	}
	if current.Version != change.Version {
		return ErrVersionMismatch
	}
	users, err := recipientChanges(current.Users, current.UserIDs, change.UserIDs)
	if err != nil {
		return err
	}
	groups, err := recipientChanges(current.Groups, current.GroupIDs, change.GroupIDs)
	if err != nil {
		return err
	}
	if (len(users.add) > 0 || len(groups.add) > 0) && !change.Acknowledge {
		return ErrAcknowledgmentRequired
	}
	for _, edits := range []struct {
		grants grantStatements
		delta  recipientDelta
	}{{userGrants, users}, {groupGrants, groups}} {
		for _, recipient := range edits.delta.remove {
			if err := edits.grants.change(ctx, tx, project, recipient, actor, false, now); err != nil {
				return err
			}
		}
		for _, recipient := range edits.delta.add {
			if err := edits.grants.change(ctx, tx, project, recipient, actor, true, now); err != nil {
				return err
			}
		}
	}
	return nil
}

type recipientDelta struct{ add, remove []string }

func recipientChanges(options []RecipientOption, current, wanted []string) (recipientDelta, error) {
	eligible := make(map[string]bool, len(options))
	for _, option := range options {
		eligible[option.Value] = true
	}
	selected := make(map[string]bool, len(wanted))
	var delta recipientDelta
	for _, id := range wanted {
		if selected[id] {
			return recipientDelta{}, ErrInvalidInput
		}
		if !eligible[id] {
			return recipientDelta{}, ErrUnavailable
		}
		selected[id] = true
		if _, exists := slices.BinarySearch(current, id); !exists {
			delta.add = append(delta.add, id)
		}
	}
	for _, id := range current {
		if !selected[id] {
			delta.remove = append(delta.remove, id)
		}
	}
	return delta, nil
}

// Each recipient type keeps its own grant history, with identical acknowledgement
// and auditing rules for both the single-user API and the sharing dialog.
type grantStatements struct{ add, revoke string }

var userGrants = grantStatements{
	add: `INSERT INTO template_grants(template_id,user_id,can_launch,project_secret_warning_ack_at,granted_by,granted_at)
		VALUES($1,$2,1,$3,$4,$3) ON CONFLICT(template_id,user_id) WHERE revoked_at IS NULL DO NOTHING`,
	revoke: `UPDATE template_grants SET revoked_at=$3 WHERE template_id=$1 AND user_id=$2 AND revoked_at IS NULL`,
}

var groupGrants = grantStatements{
	add: `INSERT INTO template_group_grants(template_id,group_id,can_launch,project_secret_warning_ack_at,granted_by,granted_at)
		VALUES($1,$2,1,$3,$4,$3) ON CONFLICT(template_id,group_id) WHERE revoked_at IS NULL DO NOTHING`,
	revoke: `UPDATE template_group_grants SET revoked_at=$3 WHERE template_id=$1 AND group_id=$2 AND revoked_at IS NULL`,
}

func (grants grantStatements) change(ctx context.Context, tx *sql.Tx, project, recipient, actor string, add bool, now time.Time) error {
	stamp := now.UTC().Format(time.RFC3339Nano)
	var result sql.Result
	var err error
	reason := "launch_revoked"
	if add {
		reason = "launch_granted"
		result, err = tx.ExecContext(ctx, grants.add, project, recipient, stamp, actor)
	} else {
		result, err = tx.ExecContext(ctx, grants.revoke, project, recipient, stamp)
	}
	if err != nil {
		return err
	}
	return auditGrantChange(ctx, tx, result, project, actor, reason, now)
}
