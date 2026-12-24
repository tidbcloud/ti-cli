package fs

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	apifs "github.com/tidbcloud/ti-cli/internal/api/fs"
	"github.com/tidbcloud/ti-cli/internal/authz"
	"github.com/tidbcloud/ti-cli/internal/dryrun"
)

func (s Service) DryRunCreateFileSystemBackup(ctx context.Context, commandPath string, opts CreateFileSystemBackupOptions) (dryrun.Result, error) {
	fileSystemID, request, err := backupCreateInputs(opts)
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
		{Name: "request_construction", Status: "passed", Message: "the server generates a name and uses the file system retention setting unless overridden below"},
	}
	if request.BackupName != "" {
		checks = append(checks, dryrun.Check{Name: "backup_name", Status: "passed", Message: request.BackupName})
	}
	if request.Retention != nil {
		checks = append(checks, dryrun.Check{Name: "retention_window", Status: "passed", Message: fmt.Sprintf("%d days for this backup only", request.Retention.Days)})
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
			Body:        request,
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
	fileSystemID, backupID, request, err := restoreInputs(opts)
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
	if request.DisplayName != "" {
		target = fmt.Sprintf("%q", request.DisplayName)
	}
	checks = append(checks, dryrun.Check{Name: "target_file_system", Status: "passed", Message: fmt.Sprintf("normal execution has the server create a file system with display name %s, stores its one-time owner token in the selected profile, and reports the target", target)})
	if request.ProjectID != nil {
		checks = append(checks, dryrun.Check{Name: "target_project_id", Status: "passed", Message: fmt.Sprintf("%d (the server checks access on restore)", *request.ProjectID)})
	}
	if len(request.Label) > 0 {
		checks = append(checks, dryrun.Check{Name: "target_labels", Status: "passed", Message: fmt.Sprintf("%d label(s) are applied to the created file system", len(request.Label))})
	}
	if opts.Wait {
		checks = append(checks, dryrun.Check{Name: "post_create_wait", Status: "passed", Message: fmt.Sprintf("normal execution follows the restore until it is ready, failed or rolled back, up to %s", s.backupWaitTimeout())})
	}
	return dryrun.New(
		commandPath,
		"restore_file_system_backup",
		dryrun.RequestSummary{
			Method:      http.MethodPost,
			Path:        "/v1/admin/tenants/" + fileSystemID + "/backups/" + backupID + "/restore-jobs",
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
	if err := ValidateBackupRetentionDays(opts.RetentionDays); err != nil {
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
		dryrun.Check{Name: "retention_window", Status: "passed", Message: fmt.Sprintf("%d days (accepted range %d..%d)", opts.RetentionDays, MinBackupRetentionDays, MaxBackupRetentionDays)},
	), nil
}
