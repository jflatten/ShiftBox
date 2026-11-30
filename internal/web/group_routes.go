package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
)

type groupInput struct {
	Name      string   `json:"name"`
	MemberIDs []string `json:"memberIds"`
}

type groupView struct {
	groupInput
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// GroupHandlers exposes the administrator's group catalog and its versioned membership edits.
func GroupHandlers(db *sql.DB, origin string, now func() time.Time) []AuthorizedHandler {
	const collection = "/admin/groups"
	const item = collection + "/{groupId}"
	list := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodGet, Path: collection, OperationID: "listGroups", Action: "group.list"},
		Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: "group.list"}, nil
		},
		Apply: listGroups,
	}
	mutation := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Lookup: SerializedMembershipPrincipal(db),
		Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: "group.manage"}, nil
		},
		Apply: func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			return changeGroup(ctx, tx, r, actor.User.ID, now())
		},
	}
	create, update, remove := mutation, mutation, mutation
	create.Route = ManagementRoute{Method: http.MethodPost, Path: collection, OperationID: "createGroup", Action: "group.manage"}
	update.Route = ManagementRoute{Method: http.MethodPut, Path: item, OperationID: "updateGroup", Action: "group.manage"}
	remove.Route = ManagementRoute{Method: http.MethodDelete, Path: item, OperationID: "deleteGroup", Action: "group.manage"}
	return []AuthorizedHandler{list, create, update, remove}
}

func listGroups(ctx context.Context, tx *sql.Tx, _ *http.Request, _ auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.name,g.version,m.user_id FROM user_groups g
		LEFT JOIN user_group_members m ON m.group_id=g.id ORDER BY lower(g.name),g.id,m.user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []groupView{}
	for rows.Next() {
		var g groupView
		var member sql.NullString
		if err := rows.Scan(&g.ID, &g.Name, &g.Version, &member); err != nil {
			return nil, err
		}
		if len(groups) == 0 || groups[len(groups)-1].ID != g.ID {
			g.MemberIDs = []string{}
			groups = append(groups, g)
		}
		if member.Valid {
			group := &groups[len(groups)-1]
			group.MemberIDs = append(group.MemberIDs, member.String)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Items []groupView `json:"items"`
		}{groups})
	}), nil
}

func changeGroup(ctx context.Context, tx *sql.Tx, r *http.Request, actor string, now time.Time) (http.Handler, error) {
	g := groupView{ID: r.PathValue("groupId")}
	if r.Method != http.MethodPost {
		if !ValidUUID(g.ID) {
			return nil, Problem{Status: 400, Code: "request.invalid_id", Title: "Invalid group identifier"}
		}
		expected, err := RequireVersion(r)
		if err != nil {
			return nil, err
		}
		err = tx.QueryRowContext(ctx, "SELECT version FROM user_groups WHERE id=$1", g.ID).Scan(&g.Version)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil, Problem{Status: 404, Code: "group.not_found", Title: "This group no longer exists"}
		case err != nil:
			return nil, err
		case expected != g.Version:
			return nil, Problem{Status: 412, Code: "request.version_mismatch", Title: "This group changed. Reload the groups and try again."}
		}
	}
	if r.Method == http.MethodDelete {
		// Foreign keys also remove the group's memberships and project grants.
		if _, err := tx.ExecContext(ctx, "DELETE FROM user_groups WHERE id=$1", g.ID); err != nil {
			return nil, err
		}
		return noContent(), auditGroup(ctx, tx, g.ID, actor, "group_deleted", now)
	}
	if err := DecodeJSON(nil, r, &g.groupInput, 1<<20); err != nil {
		return nil, err
	}
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || utf8.RuneCountInString(g.Name) > 120 || strings.ContainsFunc(g.Name, unicode.IsControl) {
		return nil, Problem{Status: 400, Code: "group.invalid_name", Title: "Enter a group name of 1 to 120 characters"}
	}
	var duplicate bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM user_groups WHERE lower(name)=lower($1) AND id<>$2)", g.Name, g.ID).Scan(&duplicate); err != nil {
		return nil, err
	}
	if duplicate {
		return nil, Problem{Status: 409, Code: "group.name_in_use", Title: "Another group already has this name"}
	}
	reason, status := "group_updated", http.StatusOK
	g.Version++
	if r.Method == http.MethodPost {
		g.ID = uuid.NewString()
		reason, status = "group_created", http.StatusCreated
		if _, err := tx.ExecContext(ctx, "INSERT INTO user_groups(id,name,version) VALUES($1,$2,$3)", g.ID, g.Name, g.Version); err != nil {
			return nil, err
		}
	} else if _, err := tx.ExecContext(ctx, "UPDATE user_groups SET name=$2,version=$3 WHERE id=$1", g.ID, g.Name, g.Version); err != nil {
		return nil, err
	}
	if err := replaceGroupMembers(ctx, tx, g.ID, g.MemberIDs); err != nil {
		return nil, err
	}
	if err := auditGroup(ctx, tx, g.ID, actor, reason, now); err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(g.Version, 10)))
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(g)
	}), nil
}

func replaceGroupMembers(ctx context.Context, tx *sql.Tx, groupID string, ids []string) error {
	if len(ids) == 0 {
		return Problem{Status: 400, Code: "group.members_required", Title: "Choose at least one member"}
	}
	params := make([]string, len(ids))
	args := []any{groupID}
	for i, id := range ids {
		if !ValidUUID(id) {
			return Problem{Status: 400, Code: "group.invalid_member", Title: "Choose valid user accounts"}
		}
		args = append(args, id)
		params[i] = "$" + strconv.Itoa(i+2)
	}
	selected := "(" + strings.Join(params, ",") + ")"
	if _, err := tx.ExecContext(ctx, "DELETE FROM user_group_members WHERE group_id=$1 AND user_id NOT IN "+selected, args...); err != nil {
		return err
	}
	// A disabled account can stay on the roster until removed. Only active
	// accounts can join, and the final count rejects unknown or duplicate IDs.
	if _, err := tx.ExecContext(ctx, `INSERT INTO user_group_members(group_id,user_id)
		SELECT $1,id FROM users WHERE membership_state='active' AND id IN `+selected+
		" ON CONFLICT(group_id,user_id) DO NOTHING", args...); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM user_group_members WHERE group_id=$1", groupID).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return Problem{Status: 400, Code: "group.invalid_member", Title: "Choose distinct accounts. New members must be active."}
	}
	return nil
}

func auditGroup(ctx context.Context, tx *sql.Tx, id, actor, reason string, now time.Time) error {
	_, err := audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: actor, Action: "group.manage", ResourceType: "group", ResourceID: id, Outcome: "allowed", ReasonCode: reason})
	return err
}
