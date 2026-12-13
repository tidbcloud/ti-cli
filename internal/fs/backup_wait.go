package fs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tidbcloud/ti-cli/internal/api"
	apifs "github.com/tidbcloud/ti-cli/internal/api/fs"
	"github.com/tidbcloud/ti-cli/internal/apperr"
)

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
			// Classify before wrapping; classifyPollFailure owns the rule.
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

// outcomeUnknown reports whether a create request may still have reached the
// server: no HTTP answer (the request certainly did not get a response, so a
// retry needs the list-first advice), a 2xx whose body was lost, or a 5xx. A
// definitive 4xx, a 429 and a refused redirect mean the server refused it.
// This is deliberately not classifyPollFailure's predicate: on a poll a 429 and
// a refused redirect leave the job's state unknown.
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
