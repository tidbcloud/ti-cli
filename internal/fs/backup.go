package fs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/tidbcloud/ti-cli/internal/api"
	"github.com/tidbcloud/ti-cli/internal/api/endpoints"
	apifs "github.com/tidbcloud/ti-cli/internal/api/fs"
	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/authz"
	"github.com/tidbcloud/ti-cli/internal/config"
	"github.com/tidbcloud/ti-cli/internal/dryrun"
	"github.com/tidbcloud/ti-cli/internal/fs/fscred"
)

const (
	// defaultBackupListLimit matches the server default and bounds one page.
	defaultBackupListLimit = 20
	maxBackupListLimit     = 100
	// minBackupRetentionDays and maxBackupRetentionDays mirror the server's
	// accepted window; the tenant setting decides how long a new backup lives.
	minBackupRetentionDays = 1
	maxBackupRetentionDays = 180
	// defaultBackupWaitTimeout bounds one --wait. Backup and restore move table
	// rows and object bytes, so they get more time than a metadata-only create.
	defaultBackupWaitTimeout        = 30 * time.Minute
	defaultBackupWaitPollInterval   = 5 * time.Second
	defaultRestoreTargetWaitTimeout = 10 * time.Minute
	defaultRestoreTargetPollPeriod  = 2 * time.Second
)

// backupStatusReady and friends are the server's backup lifecycle values. A
// backup is restorable only from a ready or materialized state, and failed is
// the only terminal failure.
const (
	backupStatusReady        = "ready"
	backupStatusMaterialized = "materialized"
	backupStatusFailed       = "failed"
)

// restoreStatusReady and friends are the server's restore lifecycle values.
const (
	restoreStatusReady      = "ready"
	restoreStatusFailed     = "failed"
	restoreStatusRolledBack = "rolled_back"
)

// CreateFileSystemBackupOptions queues a logical snapshot of every table the
// archive owns. WaitUntilReady follows the job until it is restorable.
type CreateFileSystemBackupOptions struct {
	Profile      *config.Profile
	FileSystemID string
	Wait         bool
}

type ListFileSystemBackupsOptions struct {
	Profile      *config.Profile
	FileSystemID string
	// Limit is the page size; zero keeps the server default.
	Limit int
	// Before is the exclusive created_at cursor; zero reads the newest page.
	Before time.Time
	// All follows next_before and returns the whole list.
	All bool
}

type DescribeFileSystemBackupOptions struct {
	Profile      *config.Profile
	FileSystemID string
	BackupID     string
}

type DeleteFileSystemBackupOptions struct {
	Profile      *config.Profile
	FileSystemID string
	BackupID     string
	// ConfirmBackupID must repeat BackupID: an archive has no recovery period.
	ConfirmBackupID string
}

// RestoreFileSystemBackupOptions creates a file system from an archive. DisplayName
// and Labels describe the created file system; both are optional, and the server
// assigns a display name when none is given.
type RestoreFileSystemBackupOptions struct {
	Profile      *config.Profile
	FileSystemID string
	BackupID     string
	DisplayName  *string
	Labels       map[string]string
	Wait         bool
}

type ListFileSystemRestoresOptions struct {
	Profile      *config.Profile
	FileSystemID string
	BackupID     string
}

type DescribeFileSystemRestoreOptions struct {
	Profile      *config.Profile
	FileSystemID string
	BackupID     string
	RestoreID    string
}

type DescribeFileSystemBackupSettingOptions struct {
	Profile      *config.Profile
	FileSystemID string
}

type UpdateFileSystemBackupSettingOptions struct {
	Profile      *config.Profile
	FileSystemID string
	// RetentionDays is the window a backup created after this call gets.
	RetentionDays int
}

type ClearFileSystemBackupSettingOptions struct {
	Profile      *config.Profile
	FileSystemID string
}

// FileSystemBackup is one backup as the product shows it. The server names the
// owner tenant; the product calls it a file system, so the JSON carries
// file_system_id.
type FileSystemBackup struct {
	FileSystemID   string     `json:"file_system_id"`
	BackupID       string     `json:"backup_id"`
	Status         string     `json:"status"`
	Phase          string     `json:"phase,omitempty"`
	SnapshotAt     *time.Time `json:"snapshot_at,omitempty"`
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

type ListFileSystemBackupsResult struct {
	FileSystemID string             `json:"file_system_id"`
	Backups      []FileSystemBackup `json:"backups"`
	// NextBefore is the created_at cursor for the following page and is absent
	// on the last page or when --all walked the list.
	NextBefore *time.Time `json:"next_before,omitempty"`
}

type DeleteFileSystemBackupResult struct {
	FileSystemID string `json:"file_system_id"`
	BackupID     string `json:"backup_id"`
	Status       string `json:"status"`
}

// FileSystemRestore is one restore job. FileSystemID is the source archive's
// file system; TargetFileSystemID is the tenant the rows land in.
type FileSystemRestore struct {
	FileSystemID       string     `json:"file_system_id"`
	BackupID           string     `json:"backup_id"`
	RestoreID          string     `json:"restore_id"`
	TargetFileSystemID string     `json:"target_file_system_id"`
	Status             string     `json:"status"`
	Phase              string     `json:"phase,omitempty"`
	CreatedBy          string     `json:"created_by,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	LastError          string     `json:"last_error,omitempty"`
}

type ListFileSystemRestoresResult struct {
	FileSystemID string              `json:"file_system_id"`
	BackupID     string              `json:"backup_id"`
	Restores     []FileSystemRestore `json:"restores"`
}

// RestoreFileSystemBackupResult reports the restore and the file system it
// created. TargetFSToken is present only when the one-time owner token could not
// be stored locally: it is the only copy of a secret that cannot be read again.
type RestoreFileSystemBackupResult struct {
	FileSystemRestore
	TargetDisplayName       string `json:"target_display_name,omitempty"`
	TargetCredentialsStored bool   `json:"target_credentials_stored"`
	TargetFSToken           string `json:"target_fs_token,omitempty"`
}

// BackupSetting is one tenant's backup setting. Retention is a named group so a
// later group (an automatic backup policy) is a sibling rather than another
// prefix on every name.
type BackupSetting struct {
	FileSystemID string          `json:"file_system_id"`
	Retention    BackupRetention `json:"retention"`
}

type BackupRetention struct {
	// Days is the window a backup created now would get.
	Days int `json:"days"`
	// Source is "tenant" when the tenant set the window, "default" otherwise.
	Source string `json:"source"`
	// TenantDays is the stored setting; absent when there is none.
	TenantDays *int `json:"tenant_days,omitempty"`
	// DefaultDays is the built-in window the tenant falls back to.
	DefaultDays int `json:"default_days"`
}

// CreateFileSystemBackup queues a backup and, with --wait, follows it until it
// is restorable or has failed.
func (s Service) CreateFileSystemBackup(ctx context.Context, opts CreateFileSystemBackupOptions) (FileSystemBackup, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "create-file-system-backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupCreate, "create a file system backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	created, err := client.CreateAdminBackup(ctx, creds, fileSystemID)
	if err != nil {
		return FileSystemBackup{}, mapBackupError(err, fileSystemID, "", "")
	}
	backup := mapAdminBackup(fileSystemID, created)
	if !opts.Wait {
		return backup, nil
	}
	switch backup.Status {
	case backupStatusReady, backupStatusMaterialized:
		return backup, nil
	case backupStatusFailed:
		return backup, backupFailedError(backup)
	default:
		waited, waitErr := s.waitForBackupReady(ctx, client, creds, fileSystemID, backup.BackupID)
		if waitErr != nil {
			return waited, withPartialResult(waitErr, waited)
		}
		return waited, nil
	}
}

// ListFileSystemBackups reads backups newest first. --all walks the created_at
// cursor; a plain read returns one page plus the cursor for the next one.
func (s Service) ListFileSystemBackups(ctx context.Context, opts ListFileSystemBackupsOptions) (ListFileSystemBackupsResult, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "list-file-system-backups")
	if err != nil {
		return ListFileSystemBackupsResult{}, err
	}
	if opts.Limit < 0 || opts.Limit > maxBackupListLimit {
		return ListFileSystemBackupsResult{}, apperr.New("fs.backup_limit_invalid", "usage", 2, fmt.Sprintf("--limit must be between 1 and %d; omit it for the server default of %d", maxBackupListLimit, defaultBackupListLimit))
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupRead, "list file system backups")
	if err != nil {
		return ListFileSystemBackupsResult{}, err
	}
	result := ListFileSystemBackupsResult{FileSystemID: fileSystemID, Backups: []FileSystemBackup{}}
	cursor := opts.Before
	for {
		response, listErr := client.ListAdminBackups(ctx, creds, fileSystemID, apifs.ListAdminBackupsOptions{Limit: opts.Limit, Before: cursor})
		if listErr != nil {
			return ListFileSystemBackupsResult{}, mapBackupError(listErr, fileSystemID, "", "")
		}
		for _, item := range response.Items {
			result.Backups = append(result.Backups, mapAdminBackup(fileSystemID, item))
		}
		if response.NextBefore == nil || !opts.All {
			result.NextBefore = response.NextBefore
			break
		}
		next := *response.NextBefore
		if !cursor.IsZero() && !next.Before(cursor) {
			return ListFileSystemBackupsResult{}, apiContractError("backup list pagination did not advance", nil)
		}
		cursor = next
	}
	return result, nil
}

func (s Service) DescribeFileSystemBackup(ctx context.Context, opts DescribeFileSystemBackupOptions) (FileSystemBackup, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "describe-file-system-backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "describe-file-system-backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupRead, "describe a file system backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	backup, err := client.GetAdminBackup(ctx, creds, fileSystemID, backupID)
	if err != nil {
		return FileSystemBackup{}, mapBackupError(err, fileSystemID, backupID, "")
	}
	return mapAdminBackup(fileSystemID, backup), nil
}

// DeleteFileSystemBackup removes the archive and its pin records. The backup ID
// must be repeated in --confirm-backup-id because nothing can recover it.
func (s Service) DeleteFileSystemBackup(ctx context.Context, opts DeleteFileSystemBackupOptions) (DeleteFileSystemBackupResult, error) {
	fileSystemID, backupID, err := s.deleteBackupInputs(opts)
	if err != nil {
		return DeleteFileSystemBackupResult{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupDelete, "delete a file system backup")
	if err != nil {
		return DeleteFileSystemBackupResult{}, err
	}
	if err := client.DeleteAdminBackup(ctx, creds, fileSystemID, backupID); err != nil {
		return DeleteFileSystemBackupResult{}, mapBackupError(err, fileSystemID, backupID, "")
	}
	return DeleteFileSystemBackupResult{FileSystemID: fileSystemID, BackupID: backupID, Status: "deleted"}, nil
}

// RestoreFileSystemBackup creates a file system from an archive: the server
// provisions the target, returns its one-time owner token, and the command
// stores that token in the selected profile before following the job with
// --wait. It first proves the archive is restorable, so no file system is
// created for a backup that cannot be loaded.
func (s Service) RestoreFileSystemBackup(ctx context.Context, opts RestoreFileSystemBackupOptions) (RestoreFileSystemBackupResult, error) {
	result, fileSystemID, backupID, displayName, labels, err := s.restoreInputs(opts)
	if err != nil {
		return result, err
	}
	client, creds, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSRestoreCreate, "restore a file system backup")
	if err != nil {
		return result, err
	}
	// A restore creates the target server-side, so the credential store must be
	// ready before the call: a store failure afterwards would lose the only copy
	// of the created file system's token.
	homeDir, err := s.prepareCreatedFileSystemStore(opts.Profile)
	if err != nil {
		return result, err
	}
	backup, err := client.GetAdminBackup(ctx, creds, fileSystemID, backupID)
	if err != nil {
		return result, mapBackupError(err, fileSystemID, backupID, "")
	}
	if !backupRestorable(backup.Status) {
		if !opts.Wait {
			return result, apperr.New("fs.backup_not_restorable", "runtime", 1, fmt.Sprintf("backup %q of file system %q is %s and cannot be restored; create it again with --wait, or inspect it with ti fs describe-file-system-backup --file-system-id %s --backup-id %s", backupID, fileSystemID, backup.Status, fileSystemID, backupID))
		}
		if _, waitErr := s.waitForBackupReady(ctx, client, creds, fileSystemID, backupID); waitErr != nil {
			return result, withoutStructuredResult(waitErr)
		}
	}
	request := apifs.AdminRestoreCreateRequest{Label: labels}
	if displayName != nil {
		request.DisplayName = *displayName
	}
	created, err := client.CreateAdminRestore(ctx, creds, fileSystemID, backupID, request)
	if err != nil {
		return result, mapBackupError(err, fileSystemID, backupID, "")
	}
	if created.TargetTenantID == "" {
		return result, apiContractError("restore response did not include a target tenant_id", nil)
	}
	if strings.TrimSpace(created.TargetAPIKey) == "" {
		return result, apperr.New("fs.restore_token_missing", "api", 1, fmt.Sprintf("restore %q of backup %q was accepted, but the response did not include the created file system's one-time owner token; inspect the restore with ti fs describe-file-system-restore --file-system-id %s --backup-id %s --restore-id %s and rotate a token with the returned file system %s", created.RestoreID, backupID, fileSystemID, backupID, created.RestoreID, created.TargetTenantID))
	}
	result.FileSystemRestore = mapAdminRestore(fileSystemID, created)
	result.TargetDisplayName = effectiveTenantDisplayName(created.TargetTenantID, created.TargetDisplayName)
	result.TargetCredentialsStored = s.storeCreatedFileSystemCredentials(ctx, opts.Profile, homeDir, created.TargetTenantID, endpoint.RegionCode, endpoint.BaseURL, created.TargetAPIKey)
	if !result.TargetCredentialsStored {
		result.TargetFSToken = created.TargetAPIKey
	}
	if !opts.Wait {
		return result, nil
	}
	switch result.Status {
	case restoreStatusReady:
		return result, nil
	case restoreStatusFailed, restoreStatusRolledBack:
		return result, restoreFailedError(result)
	default:
		restore, waitErr := s.waitForRestoreReady(ctx, client, creds, fileSystemID, backupID, result.RestoreID)
		result.FileSystemRestore = restore
		if waitErr != nil {
			return result, withPartialResult(waitErr, result)
		}
		return result, nil
	}
}

func (s Service) ListFileSystemRestores(ctx context.Context, opts ListFileSystemRestoresOptions) (ListFileSystemRestoresResult, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "list-file-system-restores")
	if err != nil {
		return ListFileSystemRestoresResult{}, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "list-file-system-restores")
	if err != nil {
		return ListFileSystemRestoresResult{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSRestoreRead, "list file system backup restores")
	if err != nil {
		return ListFileSystemRestoresResult{}, err
	}
	response, err := client.ListAdminRestores(ctx, creds, fileSystemID, backupID)
	if err != nil {
		return ListFileSystemRestoresResult{}, mapBackupError(err, fileSystemID, backupID, "")
	}
	result := ListFileSystemRestoresResult{FileSystemID: fileSystemID, BackupID: backupID, Restores: []FileSystemRestore{}}
	for _, item := range response.Items {
		result.Restores = append(result.Restores, mapAdminRestore(fileSystemID, item))
	}
	return result, nil
}

func (s Service) DescribeFileSystemRestore(ctx context.Context, opts DescribeFileSystemRestoreOptions) (FileSystemRestore, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "describe-file-system-restore")
	if err != nil {
		return FileSystemRestore{}, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "describe-file-system-restore")
	if err != nil {
		return FileSystemRestore{}, err
	}
	restoreID, err := restoreIDFlag(opts.RestoreID, "describe-file-system-restore")
	if err != nil {
		return FileSystemRestore{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSRestoreRead, "describe a file system backup restore")
	if err != nil {
		return FileSystemRestore{}, err
	}
	restore, err := client.GetAdminRestore(ctx, creds, fileSystemID, backupID, restoreID)
	if err != nil {
		return FileSystemRestore{}, mapBackupError(err, fileSystemID, backupID, restoreID)
	}
	return mapAdminRestore(fileSystemID, restore), nil
}

func (s Service) DescribeFileSystemBackupSetting(ctx context.Context, opts DescribeFileSystemBackupSettingOptions) (BackupSetting, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "describe-file-system-backup-setting")
	if err != nil {
		return BackupSetting{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupSettingRead, "read a file system backup setting")
	if err != nil {
		return BackupSetting{}, err
	}
	setting, err := client.GetAdminBackupSetting(ctx, creds, fileSystemID)
	if err != nil {
		return BackupSetting{}, mapBackupError(err, fileSystemID, "", "")
	}
	return mapAdminBackupSetting(fileSystemID, setting), nil
}

// UpdateFileSystemBackupSetting writes the tenant's retention window. It
// applies to backups created after the call, never to existing archives.
func (s Service) UpdateFileSystemBackupSetting(ctx context.Context, opts UpdateFileSystemBackupSettingOptions) (BackupSetting, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "update-file-system-backup-setting")
	if err != nil {
		return BackupSetting{}, err
	}
	if err := validateBackupRetentionDays(opts.RetentionDays); err != nil {
		return BackupSetting{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupSettingUpdate, "update a file system backup setting")
	if err != nil {
		return BackupSetting{}, err
	}
	setting, err := client.UpdateAdminBackupSetting(ctx, creds, fileSystemID, opts.RetentionDays)
	if err != nil {
		return BackupSetting{}, mapBackupError(err, fileSystemID, "", "")
	}
	return mapAdminBackupSetting(fileSystemID, setting), nil
}

// ClearFileSystemBackupSetting removes the stored setting so every group falls
// back to its built-in default. The result reports the effective setting after
// the clear, which is what a script needs; a failed follow-up read reports that
// the clear itself succeeded.
func (s Service) ClearFileSystemBackupSetting(ctx context.Context, opts ClearFileSystemBackupSettingOptions) (BackupSetting, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "clear-file-system-backup-setting")
	if err != nil {
		return BackupSetting{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSBackupSettingDelete, "clear a file system backup setting")
	if err != nil {
		return BackupSetting{}, err
	}
	if err := client.ClearAdminBackupSetting(ctx, creds, fileSystemID); err != nil {
		return BackupSetting{}, mapBackupError(err, fileSystemID, "", "")
	}
	setting, err := client.GetAdminBackupSetting(ctx, creds, fileSystemID)
	if err != nil {
		return BackupSetting{FileSystemID: fileSystemID}, apperr.Wrap("fs.backup_setting_read_after_clear", "api", 1, fmt.Sprintf("the backup setting of file system %q was cleared, but reading the effective setting failed", fileSystemID), err)
	}
	return mapAdminBackupSetting(fileSystemID, setting), nil
}

func (s Service) DryRunCreateFileSystemBackup(ctx context.Context, commandPath string, opts CreateFileSystemBackupOptions) (dryrun.Result, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "create-file-system-backup")
	if err != nil {
		return dryrun.Result{}, err
	}
	_, _, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSBackupCreate, "create a file system backup")
	if err != nil {
		return dryrun.Result{}, err
	}
	checks := []dryrun.Check{
		{Name: "config_and_credentials", Status: "passed", Message: fmt.Sprintf("profile %q loaded", profileName(opts.Profile))},
		endpointDryRunCheck(endpoint, nil),
		{Name: "permission_requirement", Status: "passed", Message: string(authz.FSBackupCreate)},
		{Name: "file_system_id", Status: "passed", Message: fileSystemID},
		{Name: "request_construction", Status: "passed", Message: "normal execution snapshots the tenant's metadata tables in one transaction and pins the objects they reference; the retention window comes from the tenant's backup setting, and the archive becomes restorable only after the job finishes"},
	}
	if opts.Wait {
		checks = append(checks, dryrun.Check{Name: "post_create_wait", Status: "passed", Message: fmt.Sprintf("normal execution follows the job until it is ready or has failed, up to %s", s.backupWaitTimeout())})
	}
	return dryrun.New(
		commandPath,
		"create_file_system_backup",
		dryrun.RequestSummary{
			Method:      http.MethodPost,
			Path:        "/v1/admin/tenants/" + fileSystemID + "/backups",
			Description: "authenticated with the selected profile's TiDB Cloud API-key headers",
		},
		checks...,
	), nil
}

func (s Service) DryRunDeleteFileSystemBackup(ctx context.Context, commandPath string, opts DeleteFileSystemBackupOptions) (dryrun.Result, error) {
	fileSystemID, backupID, err := s.deleteBackupInputs(opts)
	if err != nil {
		return dryrun.Result{}, err
	}
	_, _, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSBackupDelete, "delete a file system backup")
	if err != nil {
		return dryrun.Result{}, err
	}
	return dryrun.New(
		commandPath,
		"delete_file_system_backup",
		dryrun.RequestSummary{
			Method:      http.MethodDelete,
			Path:        "/v1/admin/tenants/" + fileSystemID + "/backups/" + backupID,
			Description: "normal execution removes the archive and its pin records; a backup that is still running or still feeding a restore is refused by the server",
		},
		dryrun.Check{Name: "config_and_credentials", Status: "passed", Message: fmt.Sprintf("profile %q loaded", profileName(opts.Profile))},
		endpointDryRunCheck(endpoint, nil),
		dryrun.Check{Name: "permission_requirement", Status: "passed", Message: string(authz.FSBackupDelete)},
		dryrun.Check{Name: "file_system_id", Status: "passed", Message: fileSystemID},
		dryrun.Check{Name: "backup_id", Status: "passed", Message: backupID},
		dryrun.Check{Name: "delete_confirmation", Status: "passed", Message: fmt.Sprintf("%q matches the backup ID", strings.TrimSpace(opts.ConfirmBackupID))},
	), nil
}

func (s Service) DryRunRestoreFileSystemBackup(ctx context.Context, commandPath string, opts RestoreFileSystemBackupOptions) (dryrun.Result, error) {
	_, fileSystemID, backupID, displayName, labels, err := s.restoreInputs(opts)
	if err != nil {
		return dryrun.Result{}, err
	}
	_, _, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSRestoreCreate, "restore a file system backup")
	if err != nil {
		return dryrun.Result{}, err
	}
	checks := []dryrun.Check{
		{Name: "config_and_credentials", Status: "passed", Message: fmt.Sprintf("profile %q loaded", profileName(opts.Profile))},
		endpointDryRunCheck(endpoint, nil),
		{Name: "permission_requirement", Status: "passed", Message: string(authz.FSRestoreCreate)},
		{Name: "file_system_id", Status: "passed", Message: fileSystemID},
		{Name: "backup_id", Status: "passed", Message: backupID},
		{Name: "backup_restorability", Status: "passed", Message: "normal execution reads the backup first and refuses to queue a restore unless it is ready or materialized"},
	}
	target := "a server-assigned display name"
	if displayName != nil {
		target = fmt.Sprintf("%q", *displayName)
	}
	checks = append(checks, dryrun.Check{Name: "target_file_system", Status: "passed", Message: fmt.Sprintf("normal execution has the server create a file system with display name %s, stores its one-time owner token in the selected profile, and reports the target", target)})
	if len(labels) > 0 {
		checks = append(checks, dryrun.Check{Name: "target_labels", Status: "passed", Message: fmt.Sprintf("%d label(s) are applied to the created file system", len(labels))})
	}
	if opts.Wait {
		checks = append(checks, dryrun.Check{Name: "post_create_wait", Status: "passed", Message: fmt.Sprintf("normal execution follows the restore until it is ready, failed or rolled back, up to %s", s.backupWaitTimeout())})
	}
	request := apifs.AdminRestoreCreateRequest{Label: labels}
	if displayName != nil {
		request.DisplayName = *displayName
	}
	return dryrun.New(
		commandPath,
		"restore_file_system_backup",
		dryrun.RequestSummary{
			Method:      http.MethodPost,
			Path:        "/v1/admin/tenants/" + fileSystemID + "/backups/" + backupID + "/restores",
			Body:        request,
			Description: "authenticated with the selected profile's TiDB Cloud API-key headers",
		},
		checks...,
	), nil
}

func (s Service) DryRunUpdateFileSystemBackupSetting(ctx context.Context, commandPath string, opts UpdateFileSystemBackupSettingOptions) (dryrun.Result, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "update-file-system-backup-setting")
	if err != nil {
		return dryrun.Result{}, err
	}
	if err := validateBackupRetentionDays(opts.RetentionDays); err != nil {
		return dryrun.Result{}, err
	}
	_, _, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSBackupSettingUpdate, "update a file system backup setting")
	if err != nil {
		return dryrun.Result{}, err
	}
	return dryrun.New(
		commandPath,
		"update_file_system_backup_setting",
		dryrun.RequestSummary{
			Method:      http.MethodPut,
			Path:        "/v1/admin/tenants/" + fileSystemID + "/backup-setting",
			Body:        apifs.AdminBackupSettingRequest{Retention: &apifs.AdminBackupRetentionUpdate{Days: opts.RetentionDays}},
			Description: "normal execution stores the tenant's own window; it applies to backups created after the call",
		},
		dryrun.Check{Name: "config_and_credentials", Status: "passed", Message: fmt.Sprintf("profile %q loaded", profileName(opts.Profile))},
		endpointDryRunCheck(endpoint, nil),
		dryrun.Check{Name: "permission_requirement", Status: "passed", Message: string(authz.FSBackupSettingUpdate)},
		dryrun.Check{Name: "file_system_id", Status: "passed", Message: fileSystemID},
		dryrun.Check{Name: "retention_window", Status: "passed", Message: fmt.Sprintf("%d days (accepted range %d..%d)", opts.RetentionDays, minBackupRetentionDays, maxBackupRetentionDays)},
	), nil
}

func (s Service) DryRunClearFileSystemBackupSetting(ctx context.Context, commandPath string, opts ClearFileSystemBackupSettingOptions) (dryrun.Result, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "clear-file-system-backup-setting")
	if err != nil {
		return dryrun.Result{}, err
	}
	_, _, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSBackupSettingDelete, "clear a file system backup setting")
	if err != nil {
		return dryrun.Result{}, err
	}
	return dryrun.New(
		commandPath,
		"clear_file_system_backup_setting",
		dryrun.RequestSummary{
			Method:      http.MethodDelete,
			Path:        "/v1/admin/tenants/" + fileSystemID + "/backup-setting",
			Description: "normal execution removes the stored setting, so every group falls back to its built-in default; it is not the same as storing the current default",
		},
		dryrun.Check{Name: "config_and_credentials", Status: "passed", Message: fmt.Sprintf("profile %q loaded", profileName(opts.Profile))},
		endpointDryRunCheck(endpoint, nil),
		dryrun.Check{Name: "permission_requirement", Status: "passed", Message: string(authz.FSBackupSettingDelete)},
		dryrun.Check{Name: "file_system_id", Status: "passed", Message: fileSystemID},
	), nil
}

func (s Service) backupClient(ctx context.Context, profile *config.Profile, permission authz.Permission, action string) (*apifs.Client, apifs.TiDBCloudCredentials, endpoints.Endpoint, error) {
	return s.adminTenantClient(ctx, profile, permission, action)
}

// waitForBackupReady follows one backup job until it is restorable, failed, or
// the wait budget is spent. A failure returns the final record as a structured
// partial result, so a caller that asked for JSON still receives the archive
// state that explains the error.
func (s Service) waitForBackupReady(ctx context.Context, client *apifs.Client, creds apifs.TiDBCloudCredentials, fileSystemID, backupID string) (FileSystemBackup, error) {
	waitCtx, cancel := context.WithTimeout(ctx, s.backupWaitTimeout())
	defer cancel()
	ticker := time.NewTicker(s.backupWaitPollInterval())
	defer ticker.Stop()
	var last FileSystemBackup
	for {
		current, err := client.GetAdminBackup(waitCtx, creds, fileSystemID, backupID)
		if err != nil {
			if waitErr := backupWaitContextError(ctx, waitCtx, backupID, fileSystemID, s.backupWaitTimeout()); waitErr != nil {
				return last, waitErr
			}
			return FileSystemBackup{}, mapBackupError(err, fileSystemID, backupID, "")
		}
		last = mapAdminBackup(fileSystemID, current)
		switch last.Status {
		case backupStatusReady, backupStatusMaterialized:
			return last, nil
		case backupStatusFailed:
			return last, backupFailedError(last)
		}
		select {
		case <-waitCtx.Done():
			return last, backupWaitContextError(ctx, waitCtx, backupID, fileSystemID, s.backupWaitTimeout())
		case <-ticker.C:
		}
	}
}

func (s Service) waitForRestoreReady(ctx context.Context, client *apifs.Client, creds apifs.TiDBCloudCredentials, fileSystemID, backupID, restoreID string) (FileSystemRestore, error) {
	waitCtx, cancel := context.WithTimeout(ctx, s.backupWaitTimeout())
	defer cancel()
	ticker := time.NewTicker(s.backupWaitPollInterval())
	defer ticker.Stop()
	var last FileSystemRestore
	for {
		current, err := client.GetAdminRestore(waitCtx, creds, fileSystemID, backupID, restoreID)
		if err != nil {
			if waitErr := restoreWaitContextError(ctx, waitCtx, fileSystemID, backupID, restoreID, s.backupWaitTimeout()); waitErr != nil {
				return last, waitErr
			}
			return FileSystemRestore{}, mapBackupError(err, fileSystemID, backupID, restoreID)
		}
		last = mapAdminRestore(fileSystemID, current)
		switch last.Status {
		case restoreStatusReady:
			return last, nil
		case restoreStatusFailed, restoreStatusRolledBack:
			return last, restoreFailedError(RestoreFileSystemBackupResult{FileSystemRestore: last})
		}
		select {
		case <-waitCtx.Done():
			return last, restoreWaitContextError(ctx, waitCtx, fileSystemID, backupID, restoreID, s.backupWaitTimeout())
		case <-ticker.C:
		}
	}
}

func (s Service) deleteBackupInputs(opts DeleteFileSystemBackupOptions) (string, string, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "delete-file-system-backup")
	if err != nil {
		return "", "", err
	}
	backupID, err := backupIDFlag(opts.BackupID, "delete-file-system-backup")
	if err != nil {
		return "", "", err
	}
	confirm := strings.TrimSpace(opts.ConfirmBackupID)
	if confirm == "" {
		return "", "", apperr.New("fs.missing_backup_confirmation", "usage", 2, "--confirm-backup-id is required for delete-file-system-backup; the value must repeat the backup ID exactly, because a deleted archive has no recovery period")
	}
	if confirm != backupID {
		return "", "", apperr.New("fs.backup_confirmation_mismatch", "usage", 2, fmt.Sprintf("--confirm-backup-id %q does not match --backup-id %q; confirm the exact backup ID reported by ti fs list-file-system-backups", confirm, backupID))
	}
	return fileSystemID, backupID, nil
}

func (s Service) restoreInputs(opts RestoreFileSystemBackupOptions) (RestoreFileSystemBackupResult, string, string, *string, map[string]string, error) {
	result := RestoreFileSystemBackupResult{}
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "restore-file-system-backup")
	if err != nil {
		return result, "", "", nil, nil, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "restore-file-system-backup")
	if err != nil {
		return result, "", "", nil, nil, err
	}
	if err := validateCreateMetadata(opts.DisplayName, opts.Labels); err != nil {
		return result, "", "", nil, nil, err
	}
	return result, fileSystemID, backupID, opts.DisplayName, opts.Labels, nil
}

// backupFileSystemID validates the required --file-system-id before any
// profile, credential, or network work.
func backupFileSystemID(raw, command string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", apperr.New("fs.missing_file_system_id", "usage", 2, fmt.Sprintf("--file-system-id is required for %s; backup and restore are control-plane operations authorized by TiDB Cloud API credentials", command))
	}
	return fscred.ValidateFileSystemID(raw)
}

func backupIDFlag(raw, command string) (string, error) {
	return backupResourceID(raw, "--backup-id", "backup", command)
}

func restoreIDFlag(raw, command string) (string, error) {
	return backupResourceID(raw, "--restore-id", "restore", command)
}

func backupResourceID(raw, flag, kind, command string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", apperr.New("fs.missing_"+kind+"_id", "usage", 2, fmt.Sprintf("%s is required for %s", flag, command))
	}
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\") || len(id) > 128 {
		return "", apperr.New("fs.invalid_"+kind+"_id", "usage", 2, fmt.Sprintf("%s must be 1-128 characters and must not contain path separators or be a dot segment", flag))
	}
	for _, r := range id {
		if r < 0x21 || r == 0x7f {
			return "", apperr.New("fs.invalid_"+kind+"_id", "usage", 2, fmt.Sprintf("%s must not contain whitespace or control characters", flag))
		}
	}
	return id, nil
}

func validateBackupRetentionDays(days int) error {
	if days < minBackupRetentionDays || days > maxBackupRetentionDays {
		return apperr.New("fs.backup_retention_invalid", "usage", 2, fmt.Sprintf("--retention-days must be between %d and %d", minBackupRetentionDays, maxBackupRetentionDays))
	}
	return nil
}

func backupRestorable(status string) bool {
	return status == backupStatusReady || status == backupStatusMaterialized
}

// partialResultError carries the job state that explains a failed wait, so a
// caller asking for JSON receives the record rather than only a sentence.
type partialResultError struct {
	code    string
	message string
	result  any
}

func (e *partialResultError) Error() string         { return e.message }
func (e *partialResultError) StructuredResult() any { return e.result }
func (e *partialResultError) AppError() *apperr.Error {
	return apperr.New(e.code, "runtime", 1, e.message)
}

func backupFailedError(backup FileSystemBackup) error {
	return &partialResultError{
		code:    "fs.backup_failed",
		message: fmt.Sprintf("backup %q of file system %q failed: %s", backup.BackupID, backup.FileSystemID, errorOrDefault(backup.LastError)),
		result:  backup,
	}
}

func restoreFailedError(result RestoreFileSystemBackupResult) error {
	return &partialResultError{
		code:    "fs.restore_failed",
		message: fmt.Sprintf("restore %q of backup %q into file system %q is %s: %s", result.RestoreID, result.BackupID, result.TargetFileSystemID, result.Status, errorOrDefault(result.LastError)),
		result:  result,
	}
}

func errorOrDefault(message string) string {
	if trimmed := strings.TrimSpace(message); trimmed != "" {
		return trimmed
	}
	return "the server recorded no error detail"
}

// waitContextError renders the one wait failure shape shared by every backup
// path: cancellation keeps the caller's error, a spent budget is a timeout, and
// both state that the job keeps running.
func waitContextError(parent, waitCtx context.Context, message string) error {
	if parent.Err() != nil {
		return apperr.Wrap("fs.operation_wait_canceled", "runtime", 1, message+"; waiting was canceled and the job keeps running", parent.Err())
	}
	if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		return apperr.New("fs.operation_wait_timeout", "runtime", 1, message)
	}
	if err := waitCtx.Err(); err != nil {
		return apperr.Wrap("fs.operation_wait_canceled", "runtime", 1, message+"; waiting stopped and the job keeps running", err)
	}
	return nil
}

// withPartialResult attaches the observed job state to a wait failure. The
// result is attached even when the failure already carried a narrower payload:
// a restore failure must report the target file system it created, not only the
// restore row.
func withPartialResult(err error, result any) error {
	if err == nil || result == nil {
		return err
	}
	return &partialResultError{code: apperr.CodeFor(err), message: apperr.MessageFor(err), result: result}
}

// withoutStructuredResult keeps the message of a failed nested job but drops its
// payload, so a restore failure never renders a backup record as its result.
func withoutStructuredResult(err error) error {
	if _, ok := err.(interface{ StructuredResult() any }); !ok {
		return err
	}
	return apperr.New(apperr.CodeFor(err), "runtime", 1, apperr.MessageFor(err))
}

func backupWaitContextError(parent, waitCtx context.Context, backupID, fileSystemID string, timeout time.Duration) error {
	return waitContextError(parent, waitCtx, fmt.Sprintf("backup %q of file system %q did not finish within %s; it may still be running; inspect it with ti fs describe-file-system-backup --file-system-id %s --backup-id %s", backupID, fileSystemID, timeout, fileSystemID, backupID))
}

func restoreWaitContextError(parent, waitCtx context.Context, fileSystemID, backupID, restoreID string, timeout time.Duration) error {
	return waitContextError(parent, waitCtx, fmt.Sprintf("restore %q of backup %q in file system %q did not finish within %s; it may still be running; inspect it with ti fs describe-file-system-restore --file-system-id %s --backup-id %s --restore-id %s", restoreID, backupID, fileSystemID, timeout, fileSystemID, backupID, restoreID))
}

func (s Service) backupWaitTimeout() time.Duration {
	if s.BackupWaitTimeout > 0 {
		return s.BackupWaitTimeout
	}
	return defaultBackupWaitTimeout
}

func (s Service) backupWaitPollInterval() time.Duration {
	if s.BackupWaitPollInterval > 0 {
		return s.BackupWaitPollInterval
	}
	return defaultBackupWaitPollInterval
}

// mapBackupError names the resource an admin error is about. A missing nested
// resource is reported as that resource, not as a missing file system; a
// conflict keeps the server's own sentence, which states the state that refuses
// the request.
func mapBackupError(err error, fileSystemID, backupID, restoreID string) error {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.StatusCode {
	case http.StatusNotFound:
		switch {
		case restoreID != "":
			return apperr.Wrap("fs.restore_not_found", "api", 1, fmt.Sprintf("restore %q of backup %q was not found in file system %q; list restores with ti fs list-file-system-restores --file-system-id %s --backup-id %s", restoreID, backupID, fileSystemID, fileSystemID, backupID), err)
		case backupID != "":
			return apperr.Wrap("fs.backup_not_found", "api", 1, fmt.Sprintf("backup %q was not found in file system %q; list backups with ti fs list-file-system-backups --file-system-id %s", backupID, fileSystemID, fileSystemID), err)
		default:
			return apperr.Wrap("fs.backup_unavailable", "api", 1, fmt.Sprintf("backups are unavailable for file system %q in the selected region: the file system may not exist, or the control plane there may not serve backups", fileSystemID), err)
		}
	case http.StatusConflict:
		return apperr.Wrap("fs.backup_conflict", "api", 1, messageOrDefault(apiErr.Message, "the request conflicts with the current backup state"), err)
	case http.StatusBadRequest:
		return err
	}
	if apiErr.StatusCode >= http.StatusInternalServerError && apiErr.RequestID != "" {
		return apperr.New(apiErr.Code, apiErr.Category, apiErr.ExitCode, fmt.Sprintf("%s (request ID: %s)", apiErr.Message, apiErr.RequestID))
	}
	return err
}

func messageOrDefault(message, fallback string) string {
	if trimmed := strings.TrimSpace(message); trimmed != "" {
		return trimmed
	}
	return fallback
}

func mapAdminBackup(fileSystemID string, backup apifs.AdminBackup) FileSystemBackup {
	return FileSystemBackup{
		FileSystemID:   fileSystemID,
		BackupID:       backup.BackupID,
		Status:         backup.Status,
		Phase:          backup.Phase,
		SnapshotAt:     backup.SnapshotTS,
		RowCount:       backup.RowCount,
		ObjectCount:    backup.ObjectCount,
		ObjectBytes:    backup.ObjectBytes,
		CreatedBy:      backup.CreatedBy,
		CreatedAt:      backup.CreatedAt,
		UpdatedAt:      backup.UpdatedAt,
		ExpiresAt:      backup.ExpiresAt,
		MaterializedAt: backup.MaterializedAt,
		LastError:      backup.LastError,
	}
}

func mapAdminRestore(fileSystemID string, restore apifs.AdminRestore) FileSystemRestore {
	return FileSystemRestore{
		FileSystemID:       fileSystemID,
		BackupID:           restore.BackupID,
		RestoreID:          restore.RestoreID,
		TargetFileSystemID: restore.TargetTenantID,
		Status:             restore.Status,
		Phase:              restore.Phase,
		CreatedBy:          restore.CreatedBy,
		CreatedAt:          restore.CreatedAt,
		UpdatedAt:          restore.UpdatedAt,
		CompletedAt:        restore.CompletedAt,
		LastError:          restore.LastError,
	}
}

func mapAdminBackupSetting(fileSystemID string, setting apifs.AdminBackupSetting) BackupSetting {
	if setting.TenantID == "" {
		setting.TenantID = fileSystemID
	}
	return BackupSetting{
		FileSystemID: setting.TenantID,
		Retention: BackupRetention{
			Days:        setting.Retention.Days,
			Source:      setting.Retention.Source,
			TenantDays:  setting.Retention.TenantDays,
			DefaultDays: setting.Retention.DefaultDays,
		},
	}
}

func (r FileSystemBackup) Human() string {
	lines := []string{
		"File system ID: " + r.FileSystemID,
		"Backup ID: " + r.BackupID,
		"Status: " + r.Status,
	}
	if r.Phase != "" {
		lines = append(lines, "Phase: "+r.Phase)
	}
	if r.SnapshotAt != nil {
		lines = append(lines, "Snapshot: "+formatTime(*r.SnapshotAt))
	}
	lines = append(lines,
		fmt.Sprintf("Rows: %d", r.RowCount),
		fmt.Sprintf("Objects: %d", r.ObjectCount),
		fmt.Sprintf("Object bytes: %d", r.ObjectBytes),
		"Created: "+formatTime(r.CreatedAt),
		"Updated: "+formatTime(r.UpdatedAt),
	)
	if r.ExpiresAt != nil {
		lines = append(lines, "Expires: "+formatTime(*r.ExpiresAt))
	}
	if r.MaterializedAt != nil {
		lines = append(lines, "Materialized: "+formatTime(*r.MaterializedAt))
	}
	if r.CreatedBy != "" {
		lines = append(lines, "Created by: "+r.CreatedBy)
	}
	if r.LastError != "" {
		lines = append(lines, "Last error: "+r.LastError)
	}
	return strings.Join(lines, "\n")
}

func (r ListFileSystemBackupsResult) Human() string {
	if len(r.Backups) == 0 {
		return fmt.Sprintf("File system %s has no backups.", r.FileSystemID)
	}
	var out strings.Builder
	writer := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(writer, "BACKUP_ID\tSTATUS\tROWS\tOBJECTS\tBYTES\tCREATED\tEXPIRES")
	for _, backup := range r.Backups {
		expires := "-"
		if backup.ExpiresAt != nil {
			expires = formatTime(*backup.ExpiresAt)
		}
		_, _ = fmt.Fprintf(writer, "%s\t%s\t%d\t%d\t%d\t%s\t%s\n", backup.BackupID, backup.Status, backup.RowCount, backup.ObjectCount, backup.ObjectBytes, formatTime(backup.CreatedAt), expires)
	}
	_ = writer.Flush()
	_, _ = fmt.Fprintf(&out, "Shown %d backup(s).", len(r.Backups))
	if r.NextBefore != nil {
		_, _ = fmt.Fprintf(&out, " Next page: --before %s, or pass --all to walk every page.", r.NextBefore.UTC().Format(time.RFC3339Nano))
	}
	return out.String()
}

func (r FileSystemRestore) Human() string {
	lines := []string{
		"File system ID: " + r.FileSystemID,
		"Backup ID: " + r.BackupID,
		"Restore ID: " + r.RestoreID,
		"Target file system ID: " + r.TargetFileSystemID,
		"Status: " + r.Status,
	}
	if r.Phase != "" {
		lines = append(lines, "Phase: "+r.Phase)
	}
	lines = append(lines, "Created: "+formatTime(r.CreatedAt), "Updated: "+formatTime(r.UpdatedAt))
	if r.CompletedAt != nil {
		lines = append(lines, "Completed: "+formatTime(*r.CompletedAt))
	}
	if r.CreatedBy != "" {
		lines = append(lines, "Created by: "+r.CreatedBy)
	}
	if r.LastError != "" {
		lines = append(lines, "Last error: "+r.LastError)
	}
	return strings.Join(lines, "\n")
}

func (r RestoreFileSystemBackupResult) Human() string {
	lines := []string{r.FileSystemRestore.Human()}
	if r.TargetDisplayName != "" {
		lines = append(lines, "Target display name: "+r.TargetDisplayName)
	}
	lines = append(lines, fmt.Sprintf("Target credentials stored: %t", r.TargetCredentialsStored))
	if r.TargetFSToken != "" {
		lines = append(lines, "Target FS token: "+r.TargetFSToken)
	}
	return strings.Join(lines, "\n")
}

func (r ListFileSystemRestoresResult) Human() string {
	if len(r.Restores) == 0 {
		return fmt.Sprintf("Backup %s of file system %s has no restores.", r.BackupID, r.FileSystemID)
	}
	var out strings.Builder
	writer := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(writer, "RESTORE_ID\tSTATUS\tTARGET\tCREATED\tCOMPLETED")
	for _, restore := range r.Restores {
		completed := "-"
		if restore.CompletedAt != nil {
			completed = formatTime(*restore.CompletedAt)
		}
		_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n", restore.RestoreID, restore.Status, restore.TargetFileSystemID, formatTime(restore.CreatedAt), completed)
	}
	_ = writer.Flush()
	_, _ = fmt.Fprintf(&out, "Shown %d restore(s) of backup %s.", len(r.Restores), r.BackupID)
	return out.String()
}

func (r DeleteFileSystemBackupResult) Human() string {
	return strings.Join([]string{
		"File system ID: " + r.FileSystemID,
		"Backup ID: " + r.BackupID,
		"Status: " + r.Status,
	}, "\n")
}

func (r BackupSetting) Human() string {
	source := "built-in default"
	if r.Retention.Source == "tenant" {
		source = "set on this file system"
	}
	lines := []string{
		"File system ID: " + r.FileSystemID,
		fmt.Sprintf("Retention days: %d", r.Retention.Days),
		"Retention source: " + source,
	}
	if r.Retention.TenantDays != nil {
		lines = append(lines, fmt.Sprintf("Tenant retention days: %d", *r.Retention.TenantDays))
	}
	lines = append(lines, fmt.Sprintf("Default retention days: %d", r.Retention.DefaultDays))
	return strings.Join(lines, "\n")
}

// formatTime renders a timestamp in UTC at second precision. Backup and restore
// rows carry sub-second values, but a text table reads better without them; JSON
// keeps the full value.
func formatTime(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.UTC().Format(time.RFC3339)
}
