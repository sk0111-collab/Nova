package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// AuditLogItem is the exact wire shape of one append-only audit row.
type AuditLogItem struct {
	ID         int64           `json:"id"`
	AdminID    string          `json:"admin_id"`
	Action     string          `json:"action"`
	TargetType *string         `json:"target_type"`
	TargetID   *string         `json:"target_id"`
	Metadata   json.RawMessage `json:"metadata"`
	IP         *string         `json:"ip"`
	CreatedAt  time.Time       `json:"created_at"`
}

func (h *Handler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var cursorTime, cursorID any
	if page.Cursor != nil {
		id, err := strconv.ParseInt(page.Cursor.ID, 10, 64)
		if err != nil {
			httpx.WriteError(w, httpx.ValidationError("cursor is invalid", nil))
			return
		}
		cursorTime, cursorID = page.Cursor.Time, id
	}

	rows, err := h.service.DB.Pool.Query(r.Context(), `
		SELECT id, admin_id, action, target_type, target_id, metadata, ip, created_at
		FROM admin_audit_logs
		WHERE ($1::timestamptz IS NULL OR $2::bigint IS NULL OR (created_at, id) < ($1::timestamptz, $2::bigint))
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, cursorTime, cursorID, page.Limit+1)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("list audit logs: %w", err))
		return
	}
	defer rows.Close()

	items := make([]AuditLogItem, 0, page.Limit+1)
	for rows.Next() {
		var item AuditLogItem
		var targetType, targetID *string
		var ip netip.Prefix
		var metadata []byte
		if err := rows.Scan(&item.ID, &item.AdminID, &item.Action, &targetType,
			&targetID, &metadata, &ip, &item.CreatedAt); err != nil {
			httpx.WriteError(w, fmt.Errorf("scan audit log: %w", err))
			return
		}
		item.TargetType, item.TargetID = targetType, targetID
		if ip.IsValid() {
			value := ip.String()
			item.IP = &value
		}
		item.Metadata = json.RawMessage(metadata)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, fmt.Errorf("iterate audit logs: %w", err))
		return
	}
	var next *string
	if len(items) > page.Limit {
		last := items[page.Limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, strconv.FormatInt(last.ID, 10))
		next = &encoded
		items = items[:page.Limit]
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page{Items: items, NextCursor: next})
}
