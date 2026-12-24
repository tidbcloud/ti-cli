package fs

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"
)

func (r FileSystemBackup) Human() string {
	lines := []string{
		"File system ID: " + r.FileSystemID,
		"Backup ID: " + r.BackupID,
		"Status: " + r.Status,
	}
	if r.BackupName != "" {
		lines = append(lines, "Backup name: "+r.BackupName)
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
	_, _ = fmt.Fprintln(writer, "BACKUP_ID\tBACKUP_NAME\tSTATUS\tROWS\tOBJECTS\tBYTES\tCREATED\tEXPIRES")
	for _, backup := range r.Backups {
		expires := "-"
		if backup.ExpiresAt != nil {
			expires = formatTime(*backup.ExpiresAt)
		}
		_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\n", backup.BackupID, backup.BackupName, backup.Status, backup.RowCount, backup.ObjectCount, backup.ObjectBytes, formatTime(backup.CreatedAt), expires)
	}
	_ = writer.Flush()
	_, _ = fmt.Fprintf(&out, "Shown %d backup(s).", len(r.Backups))
	if r.NextBefore != nil {
		_, _ = fmt.Fprintf(&out, " Next page: --before %s, or pass --all to walk every page.", r.NextBefore.UTC().Format(time.RFC3339Nano))
	}
	return out.String()
}

func restoreFileSystemLabel(id, displayName string) string {
	if displayName == "" {
		return id
	}
	return id + " (" + displayName + ")"
}

func (r FileSystemRestore) Human() string {
	lines := []string{
		"Source file system ID: " + restoreFileSystemLabel(r.FileSystemID, r.SourceDisplayName),
		"Backup ID: " + r.BackupID,
		"Restore ID: " + r.RestoreID,
		"Target file system ID: " + restoreFileSystemLabel(r.TargetFileSystemID, r.TargetDisplayName),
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
	lines = append(lines, fmt.Sprintf("Target credentials stored: %t", r.TargetCredentialsStored))
	if r.TargetFSToken != "" {
		lines = append(lines, "Target FS token: "+r.TargetFSToken)
	}
	if r.Note != "" {
		lines = append(lines, "Note: "+r.Note)
	}
	return strings.Join(lines, "\n")
}

func (r ListFileSystemRestoresResult) Human() string {
	if len(r.Restores) == 0 {
		return fmt.Sprintf("Backup %s of file system %s has no restores.", r.BackupID, r.FileSystemID)
	}
	var out strings.Builder
	writer := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(writer, "RESTORE_ID\tSTATUS\tSOURCE\tTARGET\tCREATED\tCOMPLETED")
	for _, restore := range r.Restores {
		completed := "-"
		if restore.CompletedAt != nil {
			completed = formatTime(*restore.CompletedAt)
		}
		_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\n", restore.RestoreID, restore.Status,
			restoreFileSystemLabel(restore.FileSystemID, restore.SourceDisplayName),
			restoreFileSystemLabel(restore.TargetFileSystemID, restore.TargetDisplayName),
			formatTime(restore.CreatedAt), completed)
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
	return strings.Join([]string{
		"File system ID: " + r.FileSystemID,
		fmt.Sprintf("Retention days: %d", r.Retention.Days),
	}, "\n")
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
