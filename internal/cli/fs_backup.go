package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/authz"
	"github.com/tidbcloud/ti-cli/internal/dryrun"
	tifs "github.com/tidbcloud/ti-cli/internal/fs"
	"github.com/tidbcloud/ti-cli/internal/version"
)

func newFSCreateFileSystemBackupCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:   "create-file-system-backup",
		Short: "Back up one file system at a point in time.",
		Long: "Back up one file system at a point in time. The backend reads the file system's metadata tables in one transaction and pins the objects they reference, so the archive stays restorable after the live objects change. " +
			"The backup is queued asynchronously: without --wait the command prints the queued state, and the archive is restorable only once its status is ready.",
		Mutation:   mutatingCommand,
		Permission: authz.FSBackupCreate,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsCreateFileSystemBackupOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.CreateFileSystemBackup(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			opts, err := fsCreateFileSystemBackupOptions(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts.Profile = profile
			return service.DryRunCreateFileSystemBackup(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system to back up. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("backup-name", "", "Name for this backup (up to 128 characters). Defaults to backup-<UTC timestamp>.")
	cmd.Flags().String("retention-days", "", fmt.Sprintf("Retention for this backup only, %d-%d days. Defaults to the file system setting.", tifs.MinBackupRetentionDays, tifs.MaxBackupRetentionDays))
	cmd.Flags().Bool("wait", false, "Wait until the backup is ready (up to 30 minutes) before returning.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
}

func newFSListFileSystemBackupsCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-file-system-backups",
		Short:      "List the backups of one file system, newest first.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSBackupRead,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsListFileSystemBackupsOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.ListFileSystemBackups(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system whose backups are listed. Requires TiDB Cloud API credentials.")
	cmd.Flags().Int32("limit", 0, fmt.Sprintf("Page size (1-%d). Default: the server's %d.", tifs.MaxBackupListLimit, tifs.DefaultBackupListLimit))
	cmd.Flags().String("before", "", "Read the page older than this RFC3339 timestamp, as reported by a previous page's next_before.")
	cmd.Flags().Bool("all", false, "Follow next_before and return every backup.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
}

func newFSDescribeFileSystemBackupCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system-backup",
		Short:      "Describe one backup of a file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSBackupRead,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsDescribeFileSystemBackupOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.DescribeFileSystemBackup(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system that owns the backup. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("backup-id", "", "The backup ID, as reported by create-file-system-backup or list-file-system-backups.")
	markUsageRequired(cmd, "file-system-id", "backup-id")
	return cmd
}

func newFSDeleteFileSystemBackupCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:   "delete-file-system-backup",
		Short: "Permanently delete one file system backup.",
		Long: "Permanently delete one file system backup. An archive has no recovery period, so the command requires --confirm-backup-id to repeat the backup ID exactly. " +
			"A backup that is still running, or still feeding a restore, is refused by the server.",
		Mutation:   mutatingCommand,
		Permission: authz.FSBackupDelete,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsDeleteFileSystemBackupOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.DeleteFileSystemBackup(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			opts, err := fsDeleteFileSystemBackupOptions(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts.Profile = profile
			return service.DryRunDeleteFileSystemBackup(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system that owns the backup. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("backup-id", "", "The backup ID to delete.")
	cmd.Flags().String("confirm-backup-id", "", "The backup ID repeated exactly; deletion is irreversible.")
	markUsageRequired(cmd, "file-system-id", "backup-id", "confirm-backup-id")
	return cmd
}

func newFSRestoreFileSystemBackupCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:   "restore-file-system-backup",
		Short: "Create a file system from a backup.",
		Long: "Create a file system from one backup. The backend provisions the new file system in the same organization, restores the archive into it, and returns the created file system with its one-time owner token, which ti stores in the selected profile. " +
			"Use --display-name and --label to name it; without them the backend assigns a display name. The created file system is restoring until the job finishes, so it refuses reads and writes and the returned token is unusable until the restore reports ready. A restore never merges an archive into live data, and a deleted source file system's backup stays restorable. " +
			"If the original file system used its own AI provider, set it again on the restored file system. Until then, keyword search works, but semantic search may be unavailable or return incomplete results. " +
			"Without --wait the command returns as soon as the restore is queued.",
		Mutation:   mutatingCommand,
		Permission: authz.FSRestoreCreate,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsRestoreFileSystemBackupOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.RestoreFileSystemBackup(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			opts, err := fsRestoreFileSystemBackupOptions(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts.Profile = profile
			return service.DryRunRestoreFileSystemBackup(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system that owns the backup. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("backup-id", "", "The backup ID to restore.")
	cmd.Flags().String("project-id", "", "Target project ID in the same organization. Defaults to the caller's project scope.")
	cmd.Flags().String("display-name", "", "Display name for the file system the restore creates. Default: the backend-assigned name.")
	cmd.Flags().StringArray("label", nil, "Organization-visible metadata label for the created file system, in key=value form. Repeat up to 30 times.")
	cmd.Flags().Bool("wait", false, "Wait until the restore is ready, failed or rolled back (up to 30 minutes) before returning.")
	markUsageRequired(cmd, "file-system-id", "backup-id")
	return cmd
}

func newFSListFileSystemRestoresCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-file-system-restore-jobs",
		Short:      "List the restore jobs of one file system backup, newest first.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSRestoreRead,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsListFileSystemRestoresOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.ListFileSystemRestores(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system that owns the backup. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("backup-id", "", "The backup whose restore jobs are listed.")
	markUsageRequired(cmd, "file-system-id", "backup-id")
	return cmd
}

func newFSDescribeFileSystemRestoreCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system-restore-job",
		Short:      "Describe one restore job of a file system backup.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSRestoreRead,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsDescribeFileSystemRestoreOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.DescribeFileSystemRestore(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system that owns the backup. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("backup-id", "", "The backup that owns the restore job.")
	cmd.Flags().String("restore-id", "", "The restore ID, as reported by restore-file-system-backup or list-file-system-restore-jobs.")
	markUsageRequired(cmd, "file-system-id", "backup-id", "restore-id")
	return cmd
}

func newFSDescribeFileSystemBackupSettingCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system-backup-setting",
		Short:      "Describe the backup setting of one file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSBackupSettingRead,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsFileSystemBackupSettingOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.DescribeFileSystemBackupSetting(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system whose backup setting is read. Requires TiDB Cloud API credentials.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
}

func newFSUpdateFileSystemBackupSettingCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:   "update-file-system-backup-setting",
		Short: "Set how long new backups of one file system are kept.",
		Long: "Set how long new backups of one file system are kept. Retention belongs to the file system: a file system that matters can be kept longer than a scratch one, and no organization-level setting overrides it. " +
			"The stored window applies to backups created after the change, never to an existing archive.",
		Mutation:   mutatingCommand,
		Permission: authz.FSBackupSettingUpdate,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsUpdateFileSystemBackupSettingOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.UpdateFileSystemBackupSetting(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			opts, err := fsUpdateFileSystemBackupSettingOptions(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts.Profile = profile
			return service.DryRunUpdateFileSystemBackupSetting(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system whose backup setting is updated. Requires TiDB Cloud API credentials.")
	cmd.Flags().String("retention-days", "", fmt.Sprintf("How many days a backup created after this call is kept (%d-%d).", tifs.MinBackupRetentionDays, tifs.MaxBackupRetentionDays))
	markUsageRequired(cmd, "file-system-id", "retention-days")
	return cmd
}

// pflag integer flags infer octal from a leading zero. Retention is always decimal.
func fsBackupRetentionDays(ctx commandContext) (int, error) {
	raw, err := ctx.StringFlag("retention-days")
	if err != nil || raw == "" {
		return 0, err
	}
	days, err := strconv.Atoi(raw)
	if err != nil {
		return 0, apperr.New("fs.backup_retention_invalid", "usage", 2, "--retention-days must be a decimal integer")
	}
	return days, nil
}

func fsCreateFileSystemBackupOptions(ctx commandContext) (tifs.CreateFileSystemBackupOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.CreateFileSystemBackupOptions{}, err
	}
	wait, err := ctx.BoolFlag("wait")
	if err != nil {
		return tifs.CreateFileSystemBackupOptions{}, err
	}
	name, err := ctx.StringFlag("backup-name")
	if err != nil {
		return tifs.CreateFileSystemBackupOptions{}, err
	}
	opts := tifs.CreateFileSystemBackupOptions{FileSystemID: fileSystemID, BackupName: name, Wait: wait}
	if ctx.FlagChanged("retention-days") {
		days, err := fsBackupRetentionDays(ctx)
		if err != nil {
			return tifs.CreateFileSystemBackupOptions{}, err
		}
		opts.RetentionDays = &days
	}
	return opts, opts.ValidateOverrides()
}

func fsListFileSystemBackupsOptions(ctx commandContext) (tifs.ListFileSystemBackupsOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.ListFileSystemBackupsOptions{}, err
	}
	limit, err := ctx.Int32Flag("limit")
	if err != nil {
		return tifs.ListFileSystemBackupsOptions{}, err
	}
	if err := tifs.ValidateBackupListLimit(int(limit), ctx.FlagChanged("limit")); err != nil {
		return tifs.ListFileSystemBackupsOptions{}, err
	}
	beforeRaw, err := ctx.StringFlag("before")
	if err != nil {
		return tifs.ListFileSystemBackupsOptions{}, err
	}
	var before time.Time
	if trimmed := strings.TrimSpace(beforeRaw); trimmed != "" {
		parsed, ok := parseRFC3339Flag(trimmed)
		if !ok {
			return tifs.ListFileSystemBackupsOptions{}, apperr.New("fs.backup_cursor_invalid", "usage", 2, "--before must be an RFC3339 timestamp, such as the next_before value reported by a previous page")
		}
		before = parsed
	}
	all, err := ctx.BoolFlag("all")
	if err != nil {
		return tifs.ListFileSystemBackupsOptions{}, err
	}
	return tifs.ListFileSystemBackupsOptions{FileSystemID: fileSystemID, Limit: int(limit), Before: before, All: all}, nil
}

func fsDescribeFileSystemBackupOptions(ctx commandContext) (tifs.DescribeFileSystemBackupOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.DescribeFileSystemBackupOptions{}, err
	}
	backupID, err := ctx.StringFlag("backup-id")
	if err != nil {
		return tifs.DescribeFileSystemBackupOptions{}, err
	}
	return tifs.DescribeFileSystemBackupOptions{FileSystemID: fileSystemID, BackupID: backupID}, nil
}

func fsDeleteFileSystemBackupOptions(ctx commandContext) (tifs.DeleteFileSystemBackupOptions, error) {
	opts, err := fsDescribeFileSystemBackupOptions(ctx)
	if err != nil {
		return tifs.DeleteFileSystemBackupOptions{}, err
	}
	confirm, err := ctx.StringFlag("confirm-backup-id")
	if err != nil {
		return tifs.DeleteFileSystemBackupOptions{}, err
	}
	if err := tifs.ValidateDeleteBackupConfirmation(confirm, opts.BackupID); err != nil {
		return tifs.DeleteFileSystemBackupOptions{}, err
	}
	return tifs.DeleteFileSystemBackupOptions{FileSystemID: opts.FileSystemID, BackupID: opts.BackupID, ConfirmBackupID: confirm}, nil
}

func fsRestoreFileSystemBackupOptions(ctx commandContext) (tifs.RestoreFileSystemBackupOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.RestoreFileSystemBackupOptions{}, err
	}
	backupID, err := ctx.StringFlag("backup-id")
	if err != nil {
		return tifs.RestoreFileSystemBackupOptions{}, err
	}
	var projectID *uint64
	if ctx.FlagChanged("project-id") {
		raw, err := ctx.StringFlag("project-id")
		if err != nil {
			return tifs.RestoreFileSystemBackupOptions{}, err
		}
		id, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return tifs.RestoreFileSystemBackupOptions{}, apperr.New("fs.project_id_invalid", "usage", 2, "--project-id must be an unsigned decimal integer")
		}
		projectID = &id
	}
	displayName, err := ctx.StringFlag("display-name")
	if err != nil {
		return tifs.RestoreFileSystemBackupOptions{}, err
	}
	rawLabels, err := ctx.StringArrayFlag("label")
	if err != nil {
		return tifs.RestoreFileSystemBackupOptions{}, err
	}
	parsedDisplayName, parsedLabels, err := tifs.ParseTenantMetadata(displayName, ctx.FlagChanged("display-name"), rawLabels)
	if err != nil {
		return tifs.RestoreFileSystemBackupOptions{}, err
	}
	wait, err := ctx.BoolFlag("wait")
	if err != nil {
		return tifs.RestoreFileSystemBackupOptions{}, err
	}
	return tifs.RestoreFileSystemBackupOptions{
		FileSystemID: fileSystemID,
		BackupID:     backupID,
		ProjectID:    projectID,
		DisplayName:  parsedDisplayName,
		Labels:       parsedLabels,
		Wait:         wait,
	}, nil
}

func fsListFileSystemRestoresOptions(ctx commandContext) (tifs.ListFileSystemRestoresOptions, error) {
	opts, err := fsDescribeFileSystemBackupOptions(ctx)
	if err != nil {
		return tifs.ListFileSystemRestoresOptions{}, err
	}
	return tifs.ListFileSystemRestoresOptions{FileSystemID: opts.FileSystemID, BackupID: opts.BackupID}, nil
}

func fsDescribeFileSystemRestoreOptions(ctx commandContext) (tifs.DescribeFileSystemRestoreOptions, error) {
	opts, err := fsListFileSystemRestoresOptions(ctx)
	if err != nil {
		return tifs.DescribeFileSystemRestoreOptions{}, err
	}
	restoreID, err := ctx.StringFlag("restore-id")
	if err != nil {
		return tifs.DescribeFileSystemRestoreOptions{}, err
	}
	return tifs.DescribeFileSystemRestoreOptions{FileSystemID: opts.FileSystemID, BackupID: opts.BackupID, RestoreID: restoreID}, nil
}

func fsFileSystemBackupSettingOptions(ctx commandContext) (tifs.DescribeFileSystemBackupSettingOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.DescribeFileSystemBackupSettingOptions{}, err
	}
	return tifs.DescribeFileSystemBackupSettingOptions{FileSystemID: fileSystemID}, nil
}

func fsUpdateFileSystemBackupSettingOptions(ctx commandContext) (tifs.UpdateFileSystemBackupSettingOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.UpdateFileSystemBackupSettingOptions{}, err
	}
	retentionDays, err := fsBackupRetentionDays(ctx)
	if err != nil {
		return tifs.UpdateFileSystemBackupSettingOptions{}, err
	}
	if err := tifs.ValidateBackupRetentionDays(retentionDays); err != nil {
		return tifs.UpdateFileSystemBackupSettingOptions{}, err
	}
	return tifs.UpdateFileSystemBackupSettingOptions{FileSystemID: fileSystemID, RetentionDays: retentionDays}, nil
}
