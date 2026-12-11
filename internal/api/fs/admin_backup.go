package fs

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tidbcloud/ti-cli/internal/apperr"
)

// AdminBackup is one logical backup of a tenant. The archive location and its
// digest are deliberately absent from the wire shape: an admin caller can see
// that a backup is ready and how large it is, not where its bytes live.
type AdminBackup struct {
	BackupID       string     `json:"backup_id"`
	TenantID       string     `json:"tenant_id"`
	Status         string     `json:"status"`
	Phase          string     `json:"phase,omitempty"`
	SnapshotTS     *time.Time `json:"snapshot_ts,omitempty"`
	RowCount       int64      `json:"row_count"`
	ObjectCount    int64      `json:"object_count"`
	ObjectBytes    int64      `json:"object_bytes"`
	CreatedBy      string     `json:"created_by,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	MaterializedAt *time.Time `json:"materialized_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
}

// AdminBackupListResponse is one page of backups, newest first. NextBefore is
// the created_at cursor to pass as before for the following page and is absent
// on the last page.
type AdminBackupListResponse struct {
	Items      []AdminBackup `json:"items"`
	NextBefore *time.Time    `json:"next_before,omitempty"`
}

// AdminRestore is one restore job of a backup into another tenant.
type AdminRestore struct {
	RestoreID      string     `json:"restore_id"`
	BackupID       string     `json:"backup_id"`
	SourceTenantID string     `json:"source_tenant_id"`
	TargetTenantID string     `json:"target_tenant_id"`
	Status         string     `json:"status"`
	Phase          string     `json:"phase,omitempty"`
	CreatedBy      string     `json:"created_by,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	// TargetDisplayName and TargetAPIKey are present only on the create
	// response. The key is the created file system's one-time owner token.
	TargetDisplayName string `json:"target_display_name,omitempty"`
	TargetAPIKey      string `json:"target_api_key,omitempty"`
}

type AdminRestoreListResponse struct {
	Items []AdminRestore `json:"items"`
}

// AdminRestoreCreateRequest names the file system a restore creates. The server
// provisions it and returns the target and its one-time owner token; a restore
// never merges an archive into an existing tenant.
type AdminRestoreCreateRequest struct {
	DisplayName string            `json:"display_name,omitempty"`
	Label       map[string]string `json:"label,omitempty"`
}

// AdminBackupRetention is the retention group of a backup setting: the window a
// new backup gets and where that window came from.
type AdminBackupRetention struct {
	Days int `json:"days"`
	// Source is "tenant" when the tenant set the window, "default" otherwise.
	Source string `json:"source"`
	// TenantDays is the stored setting; absent when there is none.
	TenantDays *int `json:"tenant_days,omitempty"`
	// DefaultDays is the built-in window a tenant falls back to.
	DefaultDays int `json:"default_days"`
}

type AdminBackupSetting struct {
	TenantID  string               `json:"tenant_id"`
	Retention AdminBackupRetention `json:"retention"`
}

// AdminBackupRetentionUpdate sets the tenant's retention window. Clearing the
// setting is a DELETE, so a request always carries a real window.
type AdminBackupRetentionUpdate struct {
	Days int `json:"days"`
}

type AdminBackupSettingRequest struct {
	Retention *AdminBackupRetentionUpdate `json:"retention,omitempty"`
}

type ListAdminBackupsOptions struct {
	// Limit is the page size; zero keeps the server default.
	Limit int
	// Before is the exclusive created_at cursor; zero reads the newest page.
	Before time.Time
}

// adminPathSegment validates one caller-supplied path segment. It does not use
// url.PathEscape: the shared client resolves a request path through its decoded
// form, so an escaped separator would arrive as a real one. Rejecting the shapes
// that can change the path keeps every request inside its collection.
func adminPathSegment(value, kind string) (string, error) {
	id := strings.TrimSpace(value)
	if id == "" || len(id) > 128 {
		return "", apperr.New("api.invalid_path_segment", "usage", 2, kind+" must be 1-128 characters")
	}
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", apperr.New("api.invalid_path_segment", "usage", 2, kind+" must not contain path separators or be a dot segment")
	}
	for _, r := range id {
		if r < 0x21 || r == 0x7f {
			return "", apperr.New("api.invalid_path_segment", "usage", 2, kind+" must not contain whitespace or control characters")
		}
	}
	return id, nil
}

func adminBackupsPath(tenantID string) (string, error) {
	id, err := adminPathSegment(tenantID, "file system ID")
	if err != nil {
		return "", err
	}
	return "/v1/admin/tenants/" + id + "/backups", nil
}

func adminBackupPath(tenantID, backupID string) (string, error) {
	base, err := adminBackupsPath(tenantID)
	if err != nil {
		return "", err
	}
	id, err := adminPathSegment(backupID, "backup ID")
	if err != nil {
		return "", err
	}
	return base + "/" + id, nil
}

func adminBackupRestoresPath(tenantID, backupID string) (string, error) {
	base, err := adminBackupPath(tenantID, backupID)
	if err != nil {
		return "", err
	}
	return base + "/restores", nil
}

func adminBackupRestorePath(tenantID, backupID, restoreID string) (string, error) {
	base, err := adminBackupRestoresPath(tenantID, backupID)
	if err != nil {
		return "", err
	}
	id, err := adminPathSegment(restoreID, "restore ID")
	if err != nil {
		return "", err
	}
	return base + "/" + id, nil
}

func adminBackupSettingPath(tenantID string) (string, error) {
	id, err := adminPathSegment(tenantID, "file system ID")
	if err != nil {
		return "", err
	}
	return "/v1/admin/tenants/" + id + "/backup-setting", nil
}

// ListAdminBackups reads one page of a tenant's backups, newest first.
func (c *Client) ListAdminBackups(ctx context.Context, creds TiDBCloudCredentials, tenantID string, opts ListAdminBackupsOptions) (AdminBackupListResponse, error) {
	query := url.Values{}
	if opts.Limit > 0 {
		query.Set("limit", strconv.Itoa(opts.Limit))
	}
	if !opts.Before.IsZero() {
		query.Set("before", opts.Before.UTC().Format(time.RFC3339Nano))
	}
	target, err := adminBackupsPath(tenantID)
	if err != nil {
		return AdminBackupListResponse{}, err
	}
	if encoded := query.Encode(); encoded != "" {
		target += "?" + encoded
	}
	req, err := c.api.NewRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return AdminBackupListResponse{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminBackupListResponse
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminBackupListResponse{}, err
	}
	if response.Items == nil {
		response.Items = []AdminBackup{}
	}
	return response, nil
}

// CreateAdminBackup queues a logical backup. The tenant must be active or
// read_only; the archive becomes restorable only after the job finishes.
func (c *Client) CreateAdminBackup(ctx context.Context, creds TiDBCloudCredentials, tenantID string) (AdminBackup, error) {
	target, err := adminBackupsPath(tenantID)
	if err != nil {
		return AdminBackup{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodPost, target, struct{}{})
	if err != nil {
		return AdminBackup{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminBackup
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminBackup{}, err
	}
	return response, nil
}

func (c *Client) GetAdminBackup(ctx context.Context, creds TiDBCloudCredentials, tenantID, backupID string) (AdminBackup, error) {
	target, err := adminBackupPath(tenantID, backupID)
	if err != nil {
		return AdminBackup{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return AdminBackup{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminBackup
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminBackup{}, err
	}
	return response, nil
}

// DeleteAdminBackup removes the archive and its pin records. The server answers
// 204 with no body.
func (c *Client) DeleteAdminBackup(ctx context.Context, creds TiDBCloudCredentials, tenantID, backupID string) error {
	target, err := adminBackupPath(tenantID, backupID)
	if err != nil {
		return err
	}
	req, err := c.api.NewRequest(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	return c.api.DoJSON(req, nil)
}

// ListAdminRestores reads the restores of one backup, newest first.
func (c *Client) ListAdminRestores(ctx context.Context, creds TiDBCloudCredentials, tenantID, backupID string) (AdminRestoreListResponse, error) {
	target, err := adminBackupRestoresPath(tenantID, backupID)
	if err != nil {
		return AdminRestoreListResponse{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return AdminRestoreListResponse{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminRestoreListResponse
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminRestoreListResponse{}, err
	}
	if response.Items == nil {
		response.Items = []AdminRestore{}
	}
	return response, nil
}

// CreateAdminRestore creates a file system from the archive. The server provisions
// the target in the caller's organization and returns it with its one-time owner
// token; a restore never merges an archive into an existing tenant.
func (c *Client) CreateAdminRestore(ctx context.Context, creds TiDBCloudCredentials, tenantID, backupID string, input AdminRestoreCreateRequest) (AdminRestore, error) {
	target, err := adminBackupRestoresPath(tenantID, backupID)
	if err != nil {
		return AdminRestore{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodPost, target, input)
	if err != nil {
		return AdminRestore{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminRestore
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminRestore{}, err
	}
	return response, nil
}

func (c *Client) GetAdminRestore(ctx context.Context, creds TiDBCloudCredentials, tenantID, backupID, restoreID string) (AdminRestore, error) {
	target, err := adminBackupRestorePath(tenantID, backupID, restoreID)
	if err != nil {
		return AdminRestore{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return AdminRestore{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminRestore
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminRestore{}, err
	}
	return response, nil
}

// GetAdminBackupSetting reads the tenant's backup setting. The retention group
// reports the window a backup created now would get, whether the tenant set it
// or it came from the built-in default.
func (c *Client) GetAdminBackupSetting(ctx context.Context, creds TiDBCloudCredentials, tenantID string) (AdminBackupSetting, error) {
	target, err := adminBackupSettingPath(tenantID)
	if err != nil {
		return AdminBackupSetting{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return AdminBackupSetting{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminBackupSetting
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminBackupSetting{}, err
	}
	return response, nil
}

// UpdateAdminBackupSetting writes the tenant's retention window and returns the
// effective setting. It applies to backups created after the call.
func (c *Client) UpdateAdminBackupSetting(ctx context.Context, creds TiDBCloudCredentials, tenantID string, days int) (AdminBackupSetting, error) {
	request := AdminBackupSettingRequest{Retention: &AdminBackupRetentionUpdate{Days: days}}
	target, err := adminBackupSettingPath(tenantID)
	if err != nil {
		return AdminBackupSetting{}, err
	}
	req, err := c.api.NewRequest(ctx, http.MethodPut, target, request)
	if err != nil {
		return AdminBackupSetting{}, err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	var response AdminBackupSetting
	if err := c.api.DoJSON(req, &response); err != nil {
		return AdminBackupSetting{}, err
	}
	return response, nil
}

// ClearAdminBackupSetting removes the setting the tenant stored, so every group
// falls back to its built-in default. The server answers 204 even when the
// tenant had none.
func (c *Client) ClearAdminBackupSetting(ctx context.Context, creds TiDBCloudCredentials, tenantID string) error {
	target, err := adminBackupSettingPath(tenantID)
	if err != nil {
		return err
	}
	req, err := c.api.NewRequest(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	setTiDBCloudCredentialHeaders(req, creds)
	return c.api.DoJSON(req, nil)
}
