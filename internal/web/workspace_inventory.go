package web

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
)

const workspacePageSize = 50

// Stored activity times are UTC RFC3339 with variable fractional precision.
// Normalize fractions so sorting and range comparisons agree on both databases.
const activityKey = "(substr(w.last_activity_at,1,19) || '.' || substr(substr(rtrim(w.last_activity_at,'Z'),21) || '000000000',1,9))"
const nameKey = "lower(CASE WHEN COALESCE(w.name,'')='' OR w.name=w.id THEN 'Unnamed workspace' ELSE w.name END)"
const ownerKey = "lower(COALESCE(NULLIF(u.display_name,''),u.primary_email))"

var inventorySortKeys = map[string]string{
	"": "w.id", "name": nameKey, "owner": ownerKey, "state": "w.lifecycle_current",
	"cpu": "w.cpu_count", "memory": "w.memory_mib", "disk": "w.disk_mib", "activity": activityKey, "services": "w.id",
}

type inventoryOrder struct {
	Sort      string `json:"sort"`
	Direction string `json:"direction"`
}

type inventoryCursor struct {
	inventoryOrder
	Value *string `json:"value"`
	ID    string  `json:"id"`
	Name  string  `json:"name,omitempty"`
}

func (c inventoryCursor) encode() string {
	if c.Sort == "" {
		return c.ID
	}
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

type inventoryQuery struct {
	inventoryOrder
	statement    string
	service      string
	serviceAfter *inventoryCursor
	args         []any
}

func (q *inventoryQuery) bind(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}

func invalidInventoryFilter() error {
	return Problem{Status: 400, Code: "request.invalid_filter", Title: "Check the workspace filters"}
}

// workspaceInventoryQuery binds each supplied value and uses only controller-defined
// column expressions. The owner constraint applies before any lifecycle projection.
func workspaceInventoryQuery(values url.Values, p auth.Principal) (inventoryQuery, error) {
	q := inventoryQuery{inventoryOrder: inventoryOrder{Sort: values.Get("sortBy"), Direction: values.Get("direction")}}
	if q.Direction == "" {
		q.Direction = "asc"
	}
	if _, ok := inventorySortKeys[q.Sort]; !ok || (q.Direction != "asc" && q.Direction != "desc") || (q.Sort == "" && q.Direction != "asc") {
		return q, invalidInventoryFilter()
	}
	q.service = values.Get("service")
	switch q.service {
	case "ide":
		q.service = "code-server"
	case "", "code-server", "ssh", "claude-code", "none":
	default:
		return q, invalidInventoryFilter()
	}
	candidates := []string{"1=1"}
	if p.User.Role != "administrator" {
		candidates = append(candidates, "w.owner_user_id="+q.bind(p.User.ID))
	}
	if owner := values.Get("owner"); owner != "" {
		if !ValidUUID(owner) {
			return q, invalidInventoryFilter()
		}
		candidates = append(candidates, "w.owner_user_id="+q.bind(owner))
	}
	milestones := []string{"unknown", "provisioned", "stopped", "vm-running", "container-ready", "ready", "repair-ready", "updated", "unreachable", "deleted"}
	where := []string{"1=1"}
	for _, choice := range []struct {
		key, column string
		allowed     []string
		clauses     *[]string
	}{
		{"state", "w.observed_state", []string{"unknown", "provisioning", "stopped", "starting", "running", "unreachable", "stopping", "deleting", "deleted", "failed"}, &candidates},
		{"lifecycleState", "w.lifecycle_current", milestones, &where},
		{"nextState", "w.lifecycle_next", append(slices.Clone(milestones), "failed"), &where},
		{"lifecycleMode", "w.lifecycle_mode", []string{"settled", "transitioning", "timed_out", "failed"}, &where},
	} {
		value := values.Get(choice.key)
		if value == "" {
			continue
		}
		if !slices.Contains(choice.allowed, value) {
			return q, invalidInventoryFilter()
		}
		*choice.clauses = append(*choice.clauses, choice.column+"="+q.bind(value))
	}
	for _, flag := range []struct{ key, condition string }{{"excludeDeleted", "w.observed_state<>'deleted'"}, {"activityMissing", "w.last_activity_at IS NULL"}} {
		switch values.Get(flag.key) {
		case "", "false":
		case "true":
			candidates = append(candidates, flag.condition)
		default:
			return q, invalidInventoryFilter()
		}
	}
	for _, resource := range []struct{ name, column string }{{"Cpu", "w.cpu_count"}, {"Memory", "w.memory_mib"}, {"Disk", "w.disk_mib"}} {
		minimum := int64(0)
		for _, bound := range []struct{ prefix, operator string }{{"min", ">="}, {"max", "<="}} {
			value := values.Get(bound.prefix + resource.name)
			if value == "" {
				continue
			}
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < minimum {
				return q, invalidInventoryFilter()
			}
			if bound.prefix == "min" {
				minimum = n
			}
			candidates = append(candidates, resource.column+bound.operator+q.bind(n))
		}
	}
	var from time.Time
	for _, bound := range []struct{ name, operator string }{{"activityFrom", ">="}, {"activityBefore", "<"}} {
		value := values.Get(bound.name)
		if value == "" {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, value)
		if err != nil || values.Get("activityMissing") == "true" {
			return q, invalidInventoryFilter()
		}
		if bound.name == "activityFrom" {
			from = stamp
		} else if !from.IsZero() && !stamp.After(from) {
			return q, invalidInventoryFilter()
		}
		key := stamp.UTC().Format("2006-01-02T15:04:05.000000000")
		candidates = append(candidates, activityKey+bound.operator+q.bind(key))
	}
	for _, search := range []struct{ key, column string }{{"name", nameKey}, {"ownerName", ownerKey}} {
		value := strings.TrimSpace(values.Get(search.key))
		if value == "" {
			continue
		}
		if len(value) > 512 || strings.ContainsRune(value, 0) {
			return q, invalidInventoryFilter()
		}
		escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value)
		pattern := " LIKE lower(" + q.bind("%"+escaped+"%") + ") ESCAPE '!'"
		condition := search.column + pattern
		if search.key == "ownerName" {
			condition = "(" + condition + " OR lower(u.primary_email)" + pattern + ")"
		}
		where = append(where, condition)
	}
	if raw := values.Get("cursor"); raw != "" && q.Sort == "services" {
		c, err := q.decodeCursor(raw)
		if err != nil || c.Value == nil {
			return q, invalidInventoryFilter()
		}
		q.serviceAfter = &c
	} else if raw != "" {
		condition, err := q.after(raw)
		if err != nil {
			return q, err
		}
		where = append(where, condition)
	}
	key := inventorySortKeys[q.Sort]
	// SQL keywords cannot be bound as parameters. Select a fixed clause
	// for each supported direction and keep request text out of the SQL.
	order := key + " ASC NULLS LAST"
	if q.Direction == "desc" {
		order = key + " DESC NULLS LAST"
	}
	if q.Sort != "" {
		order += ",w.id ASC"
	}
	q.statement = "WITH workspace_candidates AS (SELECT w.* FROM workspaces w WHERE " + strings.Join(candidates, " AND ") + ")" +
		workspaceLifecycleCTEs + "SELECT " + workspaceProjection + "," + key + workspaceFrom +
		" WHERE " + strings.Join(where, " AND ") + " ORDER BY " + order
	// Live route evidence is process-local. Apply its authorization, filter and
	// sort before truncating the result; SQL-only queries retain their limit.
	if q.Sort != "services" && q.service == "" {
		q.statement += " LIMIT " + strconv.Itoa(workspacePageSize+1)
	}
	return q, nil
}

// The boundary contains the observed sort value as well as the ID. Continuing
// a page therefore works even if its last workspace has since been deleted.
func (q *inventoryQuery) after(raw string) (string, error) {
	if q.Sort == "" {
		if !ValidUUID(raw) {
			return "", invalidInventoryFilter()
		}
		return "w.id>" + q.bind(raw), nil
	}
	c, err := q.decodeCursor(raw)
	if err != nil {
		return "", err
	}
	key := inventorySortKeys[q.Sort]
	if c.Value == nil {
		if q.Sort != "activity" {
			return "", invalidInventoryFilter()
		}
		return "(" + key + " IS NULL AND w.id>" + q.bind(c.ID) + ")", nil
	}
	var value any = *c.Value
	if strings.ContainsRune(*c.Value, 0) {
		return "", invalidInventoryFilter()
	}
	if q.Sort == "cpu" || q.Sort == "memory" || q.Sort == "disk" {
		n, err := strconv.ParseInt(*c.Value, 10, 64)
		if err != nil {
			return "", invalidInventoryFilter()
		}
		value = n
	}
	bound := q.bind(value)
	op := ">"
	if q.Direction == "desc" {
		op = "<"
	}
	return "(" + key + op + bound + " OR (" + key + "=" + bound + " AND w.id>" + q.bind(c.ID) + ") OR " + key + " IS NULL)", nil
}

func (q *inventoryQuery) decodeCursor(raw string) (inventoryCursor, error) {
	var c inventoryCursor
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(b, &c) != nil || !ValidUUID(c.ID) || c.inventoryOrder != q.inventoryOrder {
		return c, invalidInventoryFilter()
	}
	return c, nil
}

type inventoryCandidate struct {
	item   workspaceListItem
	cursor inventoryCursor
}

func (q *inventoryQuery) matchServices(c *inventoryCandidate) bool {
	services := c.item.Services
	if q.service == "none" && len(services) != 0 || q.service != "" && q.service != "none" && !slices.Contains(services, q.service) {
		return false
	}
	if q.Sort != "services" {
		return true
	}
	// Sort by the displayed service labels in alphabetical order. The digits
	// retain that order for combinations, including a shorter matching prefix.
	var key strings.Builder
	for i, id := range []string{"claude-code", "code-server", "ssh"} {
		if slices.Contains(services, id) {
			key.WriteByte(byte('1' + i))
		}
	}
	v := key.String()
	c.cursor.Value = &v
	c.cursor.Name = strings.ToLower(c.item.Name)
	if c.item.Name == c.item.ID {
		c.cursor.Name = "unnamed workspace"
	}
	return q.serviceAfter == nil || q.compareServices(c.cursor, *q.serviceAfter) > 0
}

func (q *inventoryQuery) compareServices(a, b inventoryCursor) int {
	order := cmp.Compare(*a.Value, *b.Value)
	if q.Direction == "desc" {
		order = -order
	}
	return cmp.Or(order, cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
}

type inventoryPage struct {
	Items      []workspaceListItem `json:"items"`
	NextCursor *string             `json:"nextCursor"`
}

func (q *inventoryQuery) page(candidates []inventoryCandidate) inventoryPage {
	if q.Sort == "services" {
		slices.SortFunc(candidates, func(a, b inventoryCandidate) int { return q.compareServices(a.cursor, b.cursor) })
	}
	page := inventoryPage{Items: make([]workspaceListItem, 0, min(workspacePageSize, len(candidates)))}
	if len(candidates) > workspacePageSize {
		candidates = candidates[:workspacePageSize]
		next := candidates[workspacePageSize-1].cursor.encode()
		page.NextCursor = &next
	}
	for _, c := range candidates {
		page.Items = append(page.Items, c.item)
	}
	return page
}
