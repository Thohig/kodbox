package core

import (
	"time"
)

type AuditEntry struct {
	At     time.Time
	Actor  string // "servern" när åtgärden gjordes med ett kommando
	Action string
	Target string
	Detail string
}

// audit skriver en rad i loggen, i samma transaktion som åtgärden så att
// det ena aldrig sker utan det andra. actor nil = kommando på servern.
func (c *Core) audit(q querier, actor *int64, action, target, detail string) error {
	_, err := q.Exec(`INSERT INTO audit_log (actor_id, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?)`,
		actor, action, target, detail, c.unix())
	return err
}

// AuditLog ger de senaste raderna i loggen, nyast först. Bara för sysop.
func (c *Core) AuditLog(actorID int64, limit int) ([]AuditEntry, error) {
	if _, err := c.sysop(c.db, actorID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT l.created_at, COALESCE(a.name, 'servern'), l.action, l.target, l.detail
		FROM audit_log l LEFT JOIN accounts a ON a.id = l.actor_id
		ORDER BY l.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&at, &e.Actor, &e.Action, &e.Target, &e.Detail); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		list = append(list, e)
	}
	return list, rows.Err()
}
