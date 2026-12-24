package fs

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// accepted window for both tenant defaults and individual backups.
	MinBackupRetentionDays = 1
	MaxBackupRetentionDays = 30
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
// archive owns. Wait follows the job until it is restorable.
type CreateFileSystemBackupOptions struct {
	Profile       *config.Profile
	FileSystemID  string
	BackupName    string
	RetentionDays *int
	Wait          bool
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
	ProjectID    *uint64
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
	BackupName     string     `json:"backup_name,omitempty"`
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

const (
	restoreAIProviderNote        = "If the original file system used its own AI provider, set it again. Until then, keyword search works, but semantic search may be unavailable or return incomplete results."
	restoreAIProviderPendingNote = "Once the restore is ready, configure your original custom provider again."
)

// restoreAIProviderNoteForStatus returns the reminder appropriate to a restore
// lifecycle state. Only a ready target has usable search; failed terminals omit
// the advice entirely.
func restoreAIProviderNoteForStatus(status string) string {
	switch status {
	case restoreStatusReady:
		return restoreAIProviderNote
	case restoreStatusFailed, restoreStatusRolledBack:
		return ""
	default:
		return restoreAIProviderPendingNote
	}
}

// RestoreFileSystemBackupResult reports the restore and the file system it
// created. TargetFSToken is present only when the one-time owner token could not
// be stored locally: it is the only copy of a secret that cannot be read again.
// Note carries the per-file-system AI provider reminder for a restored target.
type RestoreFileSystemBackupResult struct {
	FileSystemRestore
	TargetCredentialsStored bool   `json:"target_credentials_stored"`
	TargetFSToken           string `json:"target_fs_token,omitempty"`
	Note                    string `json:"note,omitempty"`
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
	fileSystemID, request, err := backupCreateInputs(opts)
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
	created, err := client.CreateAdminBackup(ctx, creds, fileSystemID, request)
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
	var result RestoreFileSystemBackupResult
	fileSystemID, backupID, request, err := restoreInputs(opts)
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
	created, err := client.CreateAdminRestore(ctx, creds, fileSystemID, backupID, request)
	if err != nil {
		return result, withCreateRetryAdvice(err, mapBackupError(err, fileSystemID, backupID, ""),
			fmt.Sprintf("ti fs list-file-system-restore-jobs --file-system-id %s --backup-id %s", fileSystemID, backupID))
	}
	if created.Target.TenantID == "" {
		return result, apiContractError("restore response did not include a target tenant_id", nil)
	}
	result.FileSystemRestore = mapAdminRestore(fileSystemID, created)
	result.TargetDisplayName = effectiveTenantDisplayName(created.Target.TenantID, created.Target.DisplayName)
	result.Note = restoreAIProviderNoteForStatus(result.Status)
	if strings.TrimSpace(created.Target.APIKey) == "" {
		return result, &partialResultError{
			code:     "fs.restore_token_missing",
			category: "api",
			exitCode: 1,
			message:  fmt.Sprintf("restore %q of backup %q was accepted, but the response did not include the created file system's one-time owner token; inspect the restore with ti fs describe-file-system-restore-job --file-system-id %s --backup-id %s --restore-id %s and generate a token for the returned file system %s with ti fs generate-file-system-token --file-system-id %s --token-name owner --no-expiration --store-locally", created.RestoreID, backupID, fileSystemID, backupID, created.RestoreID, created.Target.TenantID, created.Target.TenantID),
			result:   result,
		}
	}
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
		waited.Note = restoreAIProviderNoteForStatus(waited.Status)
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

// ValidateOverrides checks optional flags before the CLI loads a profile.
func (opts CreateFileSystemBackupOptions) ValidateOverrides() error {
	name := strings.TrimSpace(opts.BackupName)
	if utf8.RuneCountInString(name) > 128 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return apperr.New("fs.backup_name_invalid", "usage", 2, "--backup-name must contain at most 128 characters and no control characters")
	}
	if opts.RetentionDays != nil {
		return ValidateBackupRetentionDays(*opts.RetentionDays)
	}
	return nil
}

func backupCreateInputs(opts CreateFileSystemBackupOptions) (string, apifs.AdminBackupCreateRequest, error) {
	var request apifs.AdminBackupCreateRequest
	id, err := backupFileSystemID(opts.FileSystemID, "create-file-system-backup")
	if err != nil {
		return "", request, err
	}
	if err := opts.ValidateOverrides(); err != nil {
		return "", request, err
	}
	request.BackupName = strings.TrimSpace(opts.BackupName)
	if opts.RetentionDays != nil {
		request.Retention = &apifs.AdminBackupRetentionUpdate{Days: *opts.RetentionDays}
	}
	return id, request, nil
}

func restoreInputs(opts RestoreFileSystemBackupOptions) (string, string, apifs.AdminRestoreCreateRequest, error) {
	var request apifs.AdminRestoreCreateRequest
	fileSystemID, err := backupFileSystemID(opts.FileSystemID, "restore-file-system-backup")
	if err != nil {
		return "", "", request, err
	}
	backupID, err := backupIDFlag(opts.BackupID, "restore-file-system-backup")
	if err != nil {
		return "", "", request, err
	}
	if err := validateCreateMetadata(opts.DisplayName, opts.Labels); err != nil {
		return "", "", request, err
	}
	request.ProjectID = opts.ProjectID
	request.Label = opts.Labels
	if opts.DisplayName != nil {
		request.DisplayName = *opts.DisplayName
	}
	return fileSystemID, backupID, request, nil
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

func mapAdminBackup(fileSystemID string, backup apifs.AdminBackup) FileSystemBackup {
	return FileSystemBackup{
		FileSystemID:   fileSystemID,
		BackupID:       backup.BackupID,
		BackupName:     backup.BackupName,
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
