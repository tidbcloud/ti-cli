package fs

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	apifs "github.com/tidbcloud/ti-cli/internal/api/fs"
	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/authz"
	"github.com/tidbcloud/ti-cli/internal/config"
	"github.com/tidbcloud/ti-cli/internal/fs/fscred"
)

// ListEventsOptions filters one file system's change log. The log records state
// changes only: reads never produce an event, and neither does a request refused
// before it started one. Each operation appears as a "started" row plus exactly
// one terminal row, so a page of "what happened" reads as pairs.
type ListEventsOptions struct {
	Profile      *config.Profile
	FileSystemID string
	// Types narrows the read to these event types; empty means every type.
	Types []string
	// Status narrows the read to one recorded outcome.
	Status string
	// Author matches the recorded author exactly.
	Author string
	// AuthorContains is a case-insensitive substring of the recorded author.
	AuthorContains string
	// StartTime and EndTime bound created_at inclusively; nil means no bound on
	// that side.
	StartTime *time.Time
	EndTime   *time.Time
	// Limit is the page size; zero keeps the server default.
	Limit int
	// BeforeID is the exclusive cursor; zero reads the newest page.
	BeforeID uint64
	// All follows next_before_id and returns the whole matching log.
	All bool
}

// ListEventsResult is one page of the change log. Total counts the readable
// events matching the request and does not depend on the cursor; NextBeforeID is
// present only when a full page came back.
type ListEventsResult struct {
	FileSystemID string              `json:"file_system_id"`
	Events       []apifs.TenantEvent `json:"events"`
	Total        int64               `json:"total"`
	NextBeforeID uint64              `json:"next_before_id,omitempty"`
}

// MaxEventPageSize bounds one change-log page, matching the server contract.
const MaxEventPageSize = 200

// ListEvents reads one file system's change log. It is an admin/control-plane
// read: the TiDB Cloud key pair authorizes the caller's organization against the
// file system, so a file system token cannot read it.
func (s Service) ListEvents(ctx context.Context, opts ListEventsOptions) (ListEventsResult, error) {
	fileSystemID := strings.TrimSpace(opts.FileSystemID)
	if fileSystemID == "" {
		return ListEventsResult{}, apperr.New("fs.missing_file_system_id", "usage", 2, "--file-system-id is required for list-file-system-events; reading the change log requires TiDB Cloud API credentials")
	}
	fileSystemID, err := fscred.ValidateFileSystemID(fileSystemID)
	if err != nil {
		return ListEventsResult{}, err
	}
	client, creds, _, err := s.adminTenantClient(ctx, opts.Profile, authz.FSVolumeEventRead, "read a file system change log")
	if err != nil {
		return ListEventsResult{}, err
	}

	result := ListEventsResult{FileSystemID: fileSystemID, Events: []apifs.TenantEvent{}}
	cursor := opts.BeforeID
	for first := true; ; first = false {
		response, listErr := client.ListEvents(ctx, creds, apifs.ListEventsOptions{
			FileSystemID:   fileSystemID,
			Types:          opts.Types,
			Status:         opts.Status,
			Author:         opts.Author,
			AuthorContains: opts.AuthorContains,
			StartTime:      opts.StartTime,
			EndTime:        opts.EndTime,
			Limit:          opts.Limit,
			BeforeID:       cursor,
		})
		if listErr != nil {
			return ListEventsResult{}, mapAdminTenantError(listErr, "read events", fileSystemID, opts.Profile.PlacementRegionCode)
		}
		if first {
			// total is filter-scoped and cursor-independent, so one read answers it.
			result.Total = response.Total
		}
		result.Events = append(result.Events, response.Events...)
		if !opts.All || response.NextBeforeID == 0 {
			if !opts.All {
				result.NextBeforeID = response.NextBeforeID
			}
			break
		}
		if cursor > 0 && response.NextBeforeID >= cursor {
			return ListEventsResult{}, apiContractError("change log pagination did not advance", nil)
		}
		cursor = response.NextBeforeID
	}
	return result, nil
}

// Human renders the log as the timeline a reader expects: newest first, one row
// per recorded event.
func (r ListEventsResult) Human() string {
	if len(r.Events) == 0 {
		return fmt.Sprintf("No events match this query in file system %s.", r.FileSystemID)
	}
	var out strings.Builder
	writer := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(writer, "TIME\tTYPE\tSTATUS\tAUTHOR\tSUMMARY")
	for _, event := range r.Events {
		author := strings.TrimSpace(event.Author)
		if author == "" {
			author = "-"
		}
		_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n",
			event.CreatedAt.UTC().Format(time.RFC3339), event.Type, event.Status, author, event.Summary)
	}
	_ = writer.Flush()
	_, _ = fmt.Fprintf(&out, "Shown %d of %d events.", len(r.Events), r.Total)
	if r.NextBeforeID > 0 {
		_, _ = fmt.Fprintf(&out, " Next page: --before-id %d, or pass --all to walk the log.", r.NextBeforeID)
	}
	return out.String()
}
