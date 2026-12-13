package fs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tidbcloud/ti-cli/internal/api"
	"github.com/tidbcloud/ti-cli/internal/api/endpoints"
	apifs "github.com/tidbcloud/ti-cli/internal/api/fs"
	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/authz"
	"github.com/tidbcloud/ti-cli/internal/config"
	"github.com/tidbcloud/ti-cli/internal/fs/fscred"
)

const (
	// DefaultBackupListLimit matches the server default and bounds one page.
	DefaultBackupListLimit = 20
	// MaxBackupListLimit is the server's page cap; an over-limit flag fails
	// locally instead of being clamped into an answer the caller did not ask for.
	MaxBackupListLimit = 100
	// MinBackupRetentionDays and MaxBackupRetentionDays mirror the server's
	// accepted window; the tenant setting decides how long a new backup lives.
	MinBackupRetentionDays = 1
	MaxBackupRetentionDays = 180
	// defaultBackupWaitTimeout bounds one --wait. Backup and restore move table
	// rows and object bytes, so they get more time than a metadata-only create.
	defaultBackupWaitTimeout      = 30 * time.Minute
	defaultBackupWaitPollInterval = 5 * time.Second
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
// file system and TargetFileSystemID the file system the job created; the
// display names make a job readable without another lookup.
type FileSystemRestore struct {
	FileSystemID       string     `json:"file_system_id"`
	SourceDisplayName  string     `json:"source_display_name,omitempty"`
	BackupID           string     `json:"backup_id"`
	RestoreID          string     `json:"restore_id"`
	TargetFileSystemID string     `json:"target_file_system_id"`
	TargetDisplayName  string     `json:"target_display_name,omitempty"`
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
	// Days is the window a backup created now gets.
	Days int `json:"days"`
}

// CreateFileSystemBackup queues a backup and, with --wait, follows it until it
// is restorable or has failed.
func (s Service) CreateFileSystemBackup(ctx context.Context, opts CreateFileSystemBackupOptions) (FileSystemBackup, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "create-file-system-backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	client, creds, endpoint, err := s.backupClient(ctx, opts.Profile, authz.FSBackupCreate, "create a file system backup")
	if err != nil {
		return FileSystemBackup{}, err
	}
	// Build the poll client before the create: after the job is accepted there is
	// no safe failure path that re-resolves the endpoint.
	readClient, readCreds, err := s.adminClientAtEndpoint(opts.Profile, endpoint, authz.FSBackupRead, "read backup status")
	if err != nil {
		return FileSystemBackup{}, err
	}
	created, err := client.CreateAdminBackup(ctx, creds, fileSystemID)
	if err != nil {
		return FileSystemBackup{}, withCreateRetryAdvice(err, mapBackupError(err, fileSystemID, "", ""),
			fmt.Sprintf("ti fs list-file-system-backups --file-system-id %s", fileSystemID))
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
		// Poll with the read permission built from the create's endpoint: a key
		// that may create but not read must hear about the missing read action.
		waited, waitErr := s.waitForBackupReady(ctx, readClient, readCreds, fileSystemID, backup.BackupID, backup)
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
	if err := ValidateBackupListLimit(opts.Limit, false); err != nil {
		return ListFileSystemBackupsResult{}, err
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
	// Both read clients come from the endpoint the create already resolved, and
	// are built before the create: a catalog failure after acceptance would leave
	// a created file system without a poll or a record.
	readClient, readCreds, err := s.adminClientAtEndpoint(opts.Profile, endpoint, authz.FSBackupRead, "read backup status")
	if err != nil {
		return result, err
	}
	restoreClient, restoreCreds, err := s.adminClientAtEndpoint(opts.Profile, endpoint, authz.FSRestoreRead, "read restore status")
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
	backup, err := readClient.GetAdminBackup(ctx, readCreds, fileSystemID, backupID)
	if err != nil {
		return result, mapBackupError(err, fileSystemID, backupID, "")
	}
	if !backupRestorable(backup.Status) {
		if !opts.Wait {
			return result, apperr.New("fs.backup_not_restorable", "runtime", 1, fmt.Sprintf("backup %q of file system %q is %s and cannot be restored; create it again with --wait, or inspect it with ti fs describe-file-system-backup --file-system-id %s --backup-id %s", backupID, fileSystemID, backup.Status, fileSystemID, backupID))
		}
		if _, waitErr := s.waitForBackupReady(ctx, readClient, readCreds, fileSystemID, backupID, FileSystemBackup{FileSystemID: fileSystemID, BackupID: backupID}); waitErr != nil {
			return result, withoutStructuredResult(waitErr)
		}
	}
	request := apifs.AdminRestoreCreateRequest{Label: labels}
	if displayName != nil {
		request.DisplayName = *displayName
	}
	created, err := client.CreateAdminRestore(ctx, creds, fileSystemID, backupID, request)
	if err != nil {
		return result, withCreateRetryAdvice(err, mapBackupError(err, fileSystemID, backupID, ""),
			fmt.Sprintf("ti fs list-file-system-restore-jobs --file-system-id %s --backup-id %s", fileSystemID, backupID))
	}
	if created.Target.TenantID == "" {
		return result, apiContractError("restore response did not include a target tenant_id", nil)
	}
	if strings.TrimSpace(created.Target.APIKey) == "" {
		result.FileSystemRestore = mapAdminRestore(fileSystemID, created)
		result.TargetDisplayName = effectiveTenantDisplayName(created.Target.TenantID, created.Target.DisplayName)
		return result, &partialResultError{
			code:     "fs.restore_token_missing",
			category: "api",
			exitCode: 1,
			message:  fmt.Sprintf("restore %q of backup %q was accepted, but the response did not include the created file system's one-time owner token; inspect the restore with ti fs describe-file-system-restore-job --file-system-id %s --backup-id %s --restore-id %s and generate a token for the returned file system %s with ti fs generate-file-system-token --file-system-id %s --token-name owner --no-expiration --store-locally", created.RestoreID, backupID, fileSystemID, backupID, created.RestoreID, created.Target.TenantID, created.Target.TenantID),
			result:   result,
		}
	}
	result.FileSystemRestore = mapAdminRestore(fileSystemID, created)
	result.TargetDisplayName = effectiveTenantDisplayName(created.Target.TenantID, created.Target.DisplayName)
	result.TargetCredentialsStored = s.storeCreatedFileSystemCredentials(ctx, opts.Profile, homeDir, created.Target.TenantID, endpoint.RegionCode, endpoint.BaseURL, created.Target.APIKey)
	if !result.TargetCredentialsStored {
		result.TargetFSToken = created.Target.APIKey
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
		waited, waitErr := s.waitForRestoreReady(ctx, restoreClient, restoreCreds, fileSystemID, backupID, result.RestoreID, result)
		if waitErr != nil {
			return waited, withPartialResult(waitErr, waited)
		}
		return waited, nil
	}
}

func (s Service) ListFileSystemRestores(ctx context.Context, opts ListFileSystemRestoresOptions) (ListFileSystemRestoresResult, error) {
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "list-file-system-restore-jobs")
	if err != nil {
		return ListFileSystemRestoresResult{}, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "list-file-system-restore-jobs")
	if err != nil {
		return ListFileSystemRestoresResult{}, err
	}
	client, creds, _, err := s.backupClient(ctx, opts.Profile, authz.FSRestoreRead, "list file system restore jobs")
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
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "describe-file-system-restore-job")
	if err != nil {
		return FileSystemRestore{}, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "describe-file-system-restore-job")
	if err != nil {
		return FileSystemRestore{}, err
	}
	restoreID, err := restoreIDFlag(opts.RestoreID, "describe-file-system-restore-job")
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
	if err := ValidateBackupRetentionDays(opts.RetentionDays); err != nil {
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

func (s Service) backupClient(ctx context.Context, profile *config.Profile, permission authz.Permission, action string) (*apifs.Client, apifs.TiDBCloudCredentials, endpoints.Endpoint, error) {
	return s.adminTenantClient(ctx, profile, permission, action)
}

// waitForBackupReady follows one backup job until it is restorable, failed, or
// the wait budget is spent. A failure returns the final record as a structured
// partial result, so a caller that asked for JSON still receives the archive
// state that explains the error.
func (s Service) waitForBackupReady(ctx context.Context, client *apifs.Client, creds apifs.TiDBCloudCredentials, fileSystemID, backupID string, seed FileSystemBackup) (FileSystemBackup, error) {
	waitCtx, cancel := context.WithTimeout(ctx, s.backupWaitTimeout())
	defer cancel()
	ticker := time.NewTicker(s.backupWaitPollInterval())
	defer ticker.Stop()
	last := seed
	for {
		current, err := client.GetAdminBackup(waitCtx, creds, fileSystemID, backupID)
		if err != nil {
			if waitErr := backupWaitContextError(waitCtx, backupID, fileSystemID, s.backupWaitTimeout()); waitErr != nil {
				return last, waitErr
			}
			// Classify before wrapping: a gone archive, a rejected key and a missing
			// permission must keep their own code and sentence. Only transport and
			// 5xx failures are "the job keeps running" retry advice.
			mapped := mapBackupError(err, fileSystemID, backupID, "")
			return last, classifyPollFailure(err, mapped, func(detail string) error {
				return backupPollFailedError(err, detail, fileSystemID, backupID)
			})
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
			return last, backupWaitContextError(waitCtx, backupID, fileSystemID, s.backupWaitTimeout())
		case <-ticker.C:
		}
	}
}

func (s Service) waitForRestoreReady(ctx context.Context, client *apifs.Client, creds apifs.TiDBCloudCredentials, fileSystemID, backupID, restoreID string, seed RestoreFileSystemBackupResult) (RestoreFileSystemBackupResult, error) {
	waitCtx, cancel := context.WithTimeout(ctx, s.backupWaitTimeout())
	defer cancel()
	ticker := time.NewTicker(s.backupWaitPollInterval())
	defer ticker.Stop()
	last := seed
	for {
		current, err := client.GetAdminRestore(waitCtx, creds, fileSystemID, backupID, restoreID)
		if err != nil {
			if waitErr := restoreWaitContextError(waitCtx, fileSystemID, backupID, restoreID, s.backupWaitTimeout()); waitErr != nil {
				return last, waitErr
			}
			mapped := mapBackupError(err, fileSystemID, backupID, restoreID)
			return last, classifyPollFailure(err, mapped, func(detail string) error {
				return restorePollFailedError(err, detail, fileSystemID, backupID, restoreID)
			})
		}
		observed := mapAdminRestore(fileSystemID, current)
		// A job read may omit the display names (or, on an older row, the target
		// id) that the create response already established. Merge the observation
		// into the seed instead of replacing it.
		if observed.TargetFileSystemID == "" {
			observed.TargetFileSystemID = last.TargetFileSystemID
		}
		if observed.TargetDisplayName == "" {
			observed.TargetDisplayName = last.TargetDisplayName
		}
		if observed.SourceDisplayName == "" {
			observed.SourceDisplayName = last.SourceDisplayName
		}
		last.FileSystemRestore = observed
		switch last.Status {
		case restoreStatusReady:
			return last, nil
		case restoreStatusFailed, restoreStatusRolledBack:
			return last, restoreFailedError(last)
		}
		select {
		case <-waitCtx.Done():
			return last, restoreWaitContextError(waitCtx, fileSystemID, backupID, restoreID, s.backupWaitTimeout())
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
	if err := ValidateDeleteBackupConfirmation(opts.ConfirmBackupID, backupID); err != nil {
		return "", "", err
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

// ValidateBackupRetentionDays owns the server's accepted window. The CLI calls
// it before loading a profile, and the service calls it again before building a
// request.
func ValidateBackupRetentionDays(days int) error {
	if days < MinBackupRetentionDays || days > MaxBackupRetentionDays {
		return apperr.New("fs.backup_retention_invalid", "usage", 2, fmt.Sprintf("--retention-days must be between %d and %d", MinBackupRetentionDays, MaxBackupRetentionDays))
	}
	return nil
}

// ValidateBackupListLimit bounds one page. explicit distinguishes an omitted
// --limit (0 means the server default) from an explicit 0.
func ValidateBackupListLimit(limit int, explicit bool) error {
	if limit < 0 || limit > MaxBackupListLimit || (limit == 0 && explicit) {
		return apperr.New("fs.backup_limit_invalid", "usage", 2, fmt.Sprintf("--limit must be between 1 and %d; omit it for the server default of %d", MaxBackupListLimit, DefaultBackupListLimit))
	}
	return nil
}

// ValidateDeleteBackupConfirmation owns both the empty and the mismatch case,
// so the command reports the same code and sentence before it loads a profile.
func ValidateDeleteBackupConfirmation(confirm, backupID string) error {
	confirm = strings.TrimSpace(confirm)
	if confirm == "" {
		return apperr.New("fs.missing_backup_confirmation", "usage", 2, "--confirm-backup-id is required for delete-file-system-backup; the value must repeat the backup ID exactly, because a deleted archive has no recovery period")
	}
	if confirm != backupID {
		return apperr.New("fs.backup_confirmation_mismatch", "usage", 2, fmt.Sprintf("--confirm-backup-id %q does not match --backup-id %q; confirm the exact backup ID reported by ti fs list-file-system-backups", confirm, backupID))
	}
	return nil
}

func backupRestorable(status string) bool {
	return status == backupStatusReady || status == backupStatusMaterialized
}

// partialResultError carries the job state that explains a failed wait, so a
// caller asking for JSON receives the record rather than only a sentence. The
// underlying error is kept so authentication/authorization categories and the
// transport cause survive the wrapping.
type partialResultError struct {
	code     string
	category string
	exitCode int
	message  string
	result   any
	cause    error
}

func (e *partialResultError) Error() string         { return e.message }
func (e *partialResultError) Unwrap() error         { return e.cause }
func (e *partialResultError) StructuredResult() any { return e.result }
func (e *partialResultError) AppError() *apperr.Error {
	return apperr.Wrap(e.code, e.category, e.exitCode, e.message, e.cause)
}

func backupFailedError(backup FileSystemBackup) error {
	return &partialResultError{
		code:     "fs.backup_failed",
		category: "runtime",
		exitCode: 1,
		message:  fmt.Sprintf("backup %q of file system %q failed: %s", backup.BackupID, backup.FileSystemID, errorOrDefault(backup.LastError)),
		result:   backup,
	}
}

func restoreFailedError(result RestoreFileSystemBackupResult) error {
	message := fmt.Sprintf("restore %q of backup %q into file system %q is %s: %s", result.RestoreID, result.BackupID, result.TargetFileSystemID, result.Status, errorOrDefault(result.LastError))
	if result.TargetFileSystemID != "" && result.TargetDisplayName != "" {
		message += fmt.Sprintf("; the target file system was kept; delete it with ti fs delete-file-system --file-system-id %s --confirm-file-system-name %s", result.TargetFileSystemID, result.TargetDisplayName)
	}
	return &partialResultError{
		code:     "fs.restore_failed",
		category: "runtime",
		exitCode: 1,
		message:  message,
		result:   result,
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
func waitContextError(waitCtx context.Context, timeoutMessage, cancelMessage string) error {
	if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		return apperr.New("fs.operation_wait_timeout", "runtime", 1, timeoutMessage)
	}
	if err := waitCtx.Err(); err != nil {
		return apperr.Wrap("fs.operation_wait_canceled", "runtime", 1, cancelMessage, err)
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
	return &partialResultError{
		code:     apperr.CodeFor(err),
		category: apperr.CategoryFor(err),
		exitCode: apperr.ExitCodeFor(err),
		message:  apperr.MessageFor(err),
		result:   result,
		cause:    err,
	}
}

// withoutStructuredResult keeps the message of a failed nested job but drops its
// payload, so a restore failure never renders a backup record as its result.
func withoutStructuredResult(err error) error {
	if _, ok := err.(interface{ StructuredResult() any }); !ok {
		return err
	}
	return apperr.New(apperr.CodeFor(err), "runtime", 1, apperr.MessageFor(err))
}

// classifyPollFailure keeps a definitive 4xx answer (except 429 pacing) as the
// server's own verdict. Every other poll failure leaves the job's state unknown,
// so it becomes fs.*_wait_failed with the cause sentence and the inspection
// command instead of a bare API error that invites a second create.
func classifyPollFailure(err, mapped error, waitFailed func(detail string) error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 &&
		apiErr.StatusCode != http.StatusTooManyRequests {
		// A definitive 4xx is the server's own verdict. Everything else — no HTTP
		// answer, 429 pacing, 5xx, an undecodable 2xx, a refused redirect — leaves
		// the job's state unknown, so the record and "keeps running" advice stay.
		return mapped
	}
	detail := apperr.MessageFor(mapped)
	switch {
	case apiErr != nil && apiErr.StatusCode == 0:
		// "check network connectivity and try again" is wrong in the middle of
		// "the job keeps running": the command must not invite a second create.
		detail = "the connection failed before the server answered"
	case apiErr != nil && apiErr.StatusCode == http.StatusTooManyRequests:
		detail = "the service is rate limiting requests"
	}
	return waitFailed(detail)
}

// backupPollFailedError reports an unknown-state poll failure while the job
// keeps running. The created backup ID and the inspection command are in the message,
// so the caller never has to queue a second backup to find out what happened.
func backupPollFailedError(err error, detail, fileSystemID, backupID string) error {
	return apperr.Wrap("fs.backup_wait_failed", "runtime", 1,
		fmt.Sprintf("backup %q of file system %q could not be polled: %s; the job keeps running; inspect it with ti fs describe-file-system-backup --file-system-id %s --backup-id %s", backupID, fileSystemID, detail, fileSystemID, backupID), err)
}

// restorePollFailedError is the same contract for a restore: the created target
// is not re-created on a poll failure, it is inspected with the returned id.
func restorePollFailedError(err error, detail, fileSystemID, backupID, restoreID string) error {
	return apperr.Wrap("fs.restore_wait_failed", "runtime", 1,
		fmt.Sprintf("restore %q of backup %q in file system %q could not be polled: %s; the job keeps running; inspect it with ti fs describe-file-system-restore-job --file-system-id %s --backup-id %s --restore-id %s", restoreID, backupID, fileSystemID, detail, fileSystemID, backupID, restoreID), err)
}

func backupWaitContextError(waitCtx context.Context, backupID, fileSystemID string, timeout time.Duration) error {
	inspect := fmt.Sprintf("inspect it with ti fs describe-file-system-backup --file-system-id %s --backup-id %s", fileSystemID, backupID)
	return waitContextError(waitCtx,
		fmt.Sprintf("backup %q of file system %q did not finish within %s; it may still be running; %s", backupID, fileSystemID, timeout, inspect),
		fmt.Sprintf("backup %q of file system %q was still running; waiting was canceled and the job keeps running; %s", backupID, fileSystemID, inspect))
}

func restoreWaitContextError(waitCtx context.Context, fileSystemID, backupID, restoreID string, timeout time.Duration) error {
	inspect := fmt.Sprintf("inspect it with ti fs describe-file-system-restore-job --file-system-id %s --backup-id %s --restore-id %s", fileSystemID, backupID, restoreID)
	return waitContextError(waitCtx,
		fmt.Sprintf("restore %q of backup %q in file system %q did not finish within %s; it may still be running; %s", restoreID, backupID, fileSystemID, timeout, inspect),
		fmt.Sprintf("restore %q of backup %q in file system %q was still running; waiting was canceled and the job keeps running; %s", restoreID, backupID, fileSystemID, inspect))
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
			return apperr.Wrap("fs.restore_not_found", "api", 1, fmt.Sprintf("restore %q of backup %q was not found in file system %q; list restore jobs with ti fs list-file-system-restore-jobs --file-system-id %s --backup-id %s", restoreID, backupID, fileSystemID, fileSystemID, backupID), err)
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

// withCreateRetryAdvice appends the inspection command when a create request may
// have reached the server even though the client saw a failure. Without it a
// restore retry would create a second file system.
func withCreateRetryAdvice(raw, mapped error, listCommand string) error {
	if !outcomeUnknown(raw) {
		return mapped
	}
	return apperr.Wrap(apperr.CodeFor(mapped), apperr.CategoryFor(mapped), apperr.ExitCodeFor(mapped),
		apperr.MessageFor(mapped)+"; the request may have been accepted, so run "+listCommand+" before retrying", mapped)
}

// outcomeUnknown reports whether a failed request may still have reached the
// server: no HTTP answer, a 2xx whose body was lost, or a 5xx. A definitive 4xx
// (429 is pacing, not a verdict) means the server refused it.
func outcomeUnknown(err error) bool {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return true
	}
	return apiErr.StatusCode == 0 || (apiErr.StatusCode >= 200 && apiErr.StatusCode < 300) ||
		apiErr.StatusCode >= http.StatusInternalServerError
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
	sourceID := restore.Source.TenantID
	if sourceID == "" {
		sourceID = fileSystemID
	}
	return FileSystemRestore{
		FileSystemID:       sourceID,
		SourceDisplayName:  restore.Source.DisplayName,
		BackupID:           restore.BackupID,
		RestoreID:          restore.RestoreID,
		TargetFileSystemID: restore.Target.TenantID,
		TargetDisplayName:  restore.Target.DisplayName,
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
		Retention:    BackupRetention{Days: setting.Retention.Days},
	}
}
