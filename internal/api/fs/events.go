package fs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ListEventsOptions selects one page of a file system's change log. Every filter
// narrows the read and none of them widens it past the file system in the path.
type ListEventsOptions struct {
	FileSystemID string
	// Types narrows to these event types; empty means every type.
	Types []string
	// Status narrows to one recorded outcome.
	Status string
	// Author matches the recorded author exactly.
	Author string
	// AuthorContains is a case-insensitive substring of the recorded author.
	AuthorContains string
	// StartTime and EndTime bound created_at inclusively. Nil means no bound on
	// that side. The client sends the UTC RFC3339 spelling, so a time carrying a
	// +08:00 location selects the same rows as its UTC form.
	StartTime *time.Time
	EndTime   *time.Time
	// Limit is the page size; zero keeps the server default.
	Limit int
	// BeforeID is the exclusive cursor; zero reads the newest page.
	BeforeID uint64
}

// TenantEvent is one recorded state change. Every operation appears as a
// "started" row plus exactly one terminal row, so a page reads as pairs that
// share Detail.operation_id.
type TenantEvent struct {
	ID        uint64               `json:"id"`
	Type      string               `json:"type"`
	CreatedAt time.Time            `json:"created_at"`
	Status    string               `json:"status"`
	Author    string               `json:"author,omitempty"`
	Summary   string               `json:"summary"`
	Resource  *TenantEventResource `json:"resource,omitempty"`
	Detail    json.RawMessage      `json:"detail,omitempty"`
}

// TenantEventResource names the object an event changed when that object is
// narrower than the file system itself.
type TenantEventResource struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// ListEventsResponse is one page of the log. Total counts the readable events
// matching the request and does not depend on the cursor.
type ListEventsResponse struct {
	Events       []TenantEvent `json:"events"`
	Total        int64         `json:"total"`
	NextBeforeID uint64        `json:"next_before_id,omitempty"`
}

// ListEvents reads one page of a file system's change log (newest first). It is an
// admin read: the TiDB Cloud key pair authorizes the caller's organization
// against the file system in the path.
func (c *Client) ListEvents(ctx context.Context, creds TiDBCloudCredentials, opts ListEventsOptions) (ListEventsResponse, error) {
	fileSystemID := strings.TrimSpace(opts.FileSystemID)
	query := url.Values{}
	for _, eventType := range opts.Types {
		if trimmed := strings.TrimSpace(eventType); trimmed != "" {
			query.Add("type", trimmed)
		}
	}
	if status := strings.TrimSpace(opts.Status); status != "" {
		query.Set("status", status)
	}
	if author := strings.TrimSpace(opts.Author); author != "" {
		query.Set("author", author)
	}
	if contains := strings.TrimSpace(opts.AuthorContains); contains != "" {
		query.Set("author_contains", contains)
	}
	if opts.StartTime != nil {
		query.Set("start_time", opts.StartTime.UTC().Format(time.RFC3339Nano))
	}
	if opts.EndTime != nil {
		query.Set("end_time", opts.EndTime.UTC().Format(time.RFC3339Nano))
	}
	if opts.Limit > 0 {
		query.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.BeforeID > 0 {
		query.Set("before_id", strconv.FormatUint(opts.BeforeID, 10))
	}
	target := "/v1/admin/tenants/" + url.PathEscape(fileSystemID) + "/events"
	if encoded := query.Encode(); encoded != "" {
		target += "?" + encoded
	}
	req, err := c.api.NewRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ListEventsResponse{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response ListEventsResponse
	if err := c.api.DoJSON(req, &response); err != nil {
		return ListEventsResponse{}, err
	}
	if response.Events == nil {
		response.Events = []TenantEvent{}
	}
	return response, nil
}
