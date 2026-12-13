package fs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidbcloud/ti-cli/internal/api"
	apifs "github.com/tidbcloud/ti-cli/internal/api/fs"
	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/config"
	"github.com/tidbcloud/ti-cli/internal/fs/fscred"
)

// backupTestLog records the requests a fake admin endpoint received, in order.
type backupTestLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *backupTestLog) add(entry string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

func (l *backupTestLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.entries...)
}

// backupTestService points one service at a fake admin endpoint whose catalog
// entry is the server itself, so the control-plane path is exercised without a
// network or a companion.
func backupTestService(t *testing.T, handler http.HandlerFunc) (Service, *config.Profile, *backupTestLog) {
	t.Helper()
	log := &backupTestLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r.Method + " " + r.URL.RequestURI())
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	home := t.TempDir()
	service := Service{
		HomeDir:                home,
		Resolver:               testFSRegionResolver(t, "aws-us-east-1", server.URL),
		BackupWaitPollInterval: time.Millisecond,
		BackupWaitTimeout:      5 * time.Second,
	}
	profile := testProfile()
	profile.HomeDir = home
	return service, profile, log
}

func writeAdminJSON(t *testing.T, w http.ResponseWriter, status int, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("encode response: %v", err)
	}
}

func readyBackup() map[string]any {
	return map[string]any{
		"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "ready", "phase": "verify",
		"snapshot_ts": "2026-12-01T00:00:01Z", "row_count": 12, "object_count": 1, "object_bytes": 2048,
		"created_by": "api-key:1a2b", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:05:00Z",
		"expires_at": "2026-12-31T00:00:00Z",
	}
}

func TestCreateFileSystemBackupWaitsForRestorableStatus(t *testing.T) {
	polls := 0
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		assertAdminCredentialHeaders(t, r)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create body: %v", err)
				return
			}
			if len(body) != 0 {
				t.Errorf("create body = %#v, want an empty object", body)
			}
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending", "phase": "queued", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			polls++
			if polls < 2 {
				writeAdminJSON(t, w, http.StatusOK, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "snapshotting", "phase": "snapshot", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
				return
			}
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})

	result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", Wait: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "ready" || result.BackupID != "bk_1" || result.RowCount != 12 || result.ObjectBytes != 2048 {
		t.Fatalf("result = %#v", result)
	}
	if result.SnapshotAt == nil || result.ExpiresAt == nil {
		t.Fatalf("optional timestamps were dropped: %#v", result)
	}
	want := []string{
		"POST /v1/admin/tenants/tenant-1/backups",
		"GET /v1/admin/tenants/tenant-1/backups/bk_1",
		"GET /v1/admin/tenants/tenant-1/backups/bk_1",
	}
	if got := log.list(); len(got) != len(want) {
		t.Fatalf("requests = %#v", got)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("request %d = %q, want %q", i, got[i], want[i])
			}
		}
	}
}

func TestCreateFileSystemBackupWithoutWaitReturnsTheQueuedJob(t *testing.T) {
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"backup_id": "bk_queued", "tenant_id": "tenant-1", "status": "pending", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
	})

	result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "pending" || result.BackupID != "bk_queued" {
		t.Fatalf("result = %#v", result)
	}
	if got := log.list(); len(got) != 1 {
		t.Fatalf("requests = %#v, want only the queue call", got)
	}
}

func TestCreateFileSystemBackupFailureKeepsTheArchiveRecord(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
			return
		}
		writeAdminJSON(t, w, http.StatusOK, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "failed", "last_error": "object store unavailable", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
	})

	result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", Wait: true})
	if err == nil {
		t.Fatal("expected a failed backup to be an error")
	}
	if got := apperr.CodeFor(err); got != "fs.backup_failed" {
		t.Fatalf("code = %q, want fs.backup_failed", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "object store unavailable") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
	partial, ok := err.(interface{ StructuredResult() any })
	if !ok {
		t.Fatalf("failed backup must carry the archive record, got %T", err)
	}
	record, ok := partial.StructuredResult().(FileSystemBackup)
	if !ok || record.Status != "failed" || result.BackupID != "bk_1" {
		t.Fatalf("structured result = %#v", partial.StructuredResult())
	}
}

func TestCreateFileSystemBackupWaitTimeoutKeepsTheLastState(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
			return
		}
		writeAdminJSON(t, w, http.StatusOK, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "snapshotting", "phase": "snapshot", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
	})
	service.BackupWaitTimeout = 25 * time.Millisecond

	_, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", Wait: true})
	if err == nil {
		t.Fatal("expected a wait timeout")
	}
	if got := apperr.CodeFor(err); got != "fs.operation_wait_timeout" {
		t.Fatalf("code = %q, want fs.operation_wait_timeout", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "describe-file-system-backup") {
		t.Fatalf("timeout message must name the inspection command: %q", apperr.MessageFor(err))
	}
	partial, ok := err.(interface{ StructuredResult() any })
	if !ok {
		t.Fatalf("timeout must carry the last observed state, got %T", err)
	}
	record := partial.StructuredResult().(FileSystemBackup)
	if record.Status != "snapshotting" || record.BackupID != "bk_1" {
		t.Fatalf("structured result = %#v", record)
	}
}

func TestListFileSystemBackupsWalksTheCursor(t *testing.T) {
	requests := 0
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/admin/tenants/tenant-1/backups" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			return
		}
		requests++
		switch requests {
		case 1:
			if got := r.URL.Query().Get("before"); got != "" {
				t.Errorf("first page before = %q", got)
			}
			if got := r.URL.Query().Get("limit"); got != "2" {
				t.Errorf("limit = %q", got)
			}
			writeAdminJSON(t, w, http.StatusOK, map[string]any{
				"items":       []map[string]any{{"backup_id": "bk_2", "tenant_id": "tenant-1", "status": "ready", "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"}},
				"next_before": "2026-12-02T00:00:00Z",
			})
		case 2:
			if got := r.URL.Query().Get("before"); got != "2026-12-02T00:00:00Z" {
				t.Errorf("second page before = %q", got)
			}
			writeAdminJSON(t, w, http.StatusOK, map[string]any{
				"items": []map[string]any{{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "materialized", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"}},
			})
		default:
			t.Errorf("unexpected extra page")
		}
	})

	all, err := service.ListFileSystemBackups(context.Background(), ListFileSystemBackupsOptions{Profile: profile, FileSystemID: "tenant-1", Limit: 2, All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Backups) != 2 || all.Backups[1].BackupID != "bk_1" || all.NextBefore != nil {
		t.Fatalf("all = %#v", all)
	}
	if got := all.Backups[0].FileSystemID; got != "tenant-1" {
		t.Fatalf("file_system_id = %q", got)
	}
}

func TestListFileSystemBackupsPageKeepsTheCursor(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		writeAdminJSON(t, w, http.StatusOK, map[string]any{
			"items":       []map[string]any{{"backup_id": "bk_2", "tenant_id": "tenant-1", "status": "ready", "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"}},
			"next_before": "2026-12-02T00:00:00Z",
		})
	})

	result, err := service.ListFileSystemBackups(context.Background(), ListFileSystemBackupsOptions{Profile: profile, FileSystemID: "tenant-1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.NextBefore == nil || result.NextBefore.UTC().Format(time.RFC3339) != "2026-12-02T00:00:00Z" {
		t.Fatalf("next_before = %v", result.NextBefore)
	}
	if len(result.Backups) != 1 {
		t.Fatalf("backups = %#v", result.Backups)
	}
}

func TestListFileSystemBackupsRejectsANonAdvancingCursor(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		writeAdminJSON(t, w, http.StatusOK, map[string]any{
			"items":       []map[string]any{{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "ready", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"}},
			"next_before": "2026-12-01T00:00:00Z",
		})
	})

	_, err := service.ListFileSystemBackups(context.Background(), ListFileSystemBackupsOptions{Profile: profile, FileSystemID: "tenant-1", All: true})
	if got := apperr.CodeFor(err); got != "fs.api_contract" {
		t.Fatalf("code = %q, want fs.api_contract", got)
	}
}

func TestListFileSystemBackupsValidatesItsFlags(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("validation failure made a request: %s %s", r.Method, r.URL.RequestURI())
	})
	for _, limit := range []int{-1, 101} {
		if _, err := service.ListFileSystemBackups(context.Background(), ListFileSystemBackupsOptions{Profile: profile, FileSystemID: "tenant-1", Limit: limit}); apperr.CodeFor(err) != "fs.backup_limit_invalid" {
			t.Fatalf("limit %d error = %v", limit, err)
		}
	}
	if _, err := service.ListFileSystemBackups(context.Background(), ListFileSystemBackupsOptions{Profile: profile, Limit: 1}); apperr.CodeFor(err) != "fs.missing_file_system_id" {
		t.Fatalf("missing file system error = %v", err)
	}
}

func TestDescribeFileSystemBackupNamesAMissingBackup(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		writeAdminJSON(t, w, http.StatusNotFound, map[string]any{"error": "backup not found", "code": "not_found"})
	})
	_, err := service.DescribeFileSystemBackup(context.Background(), DescribeFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_missing"})
	if got := apperr.CodeFor(err); got != "fs.backup_not_found" {
		t.Fatalf("code = %q", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "list-file-system-backups") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
}

func TestDeleteFileSystemBackupRequiresTheExactConfirmation(t *testing.T) {
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a mismatched confirmation made a request: %s %s", r.Method, r.URL.RequestURI())
	})
	for _, confirm := range []string{"", "bk_other"} {
		_, err := service.DeleteFileSystemBackup(context.Background(), DeleteFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", ConfirmBackupID: confirm})
		if got := apperr.ExitCodeFor(err); got != 2 {
			t.Fatalf("confirm %q exit code = %d, want 2 (%v)", confirm, got, err)
		}
	}
	if got := log.list(); len(got) != 0 {
		t.Fatalf("requests = %#v", got)
	}
}

func TestDeleteFileSystemBackupRemovesTheArchive(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/v1/admin/tenants/tenant-1/backups/bk_1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	result, err := service.DeleteFileSystemBackup(context.Background(), DeleteFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", ConfirmBackupID: "bk_1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "deleted" || result.BackupID != "bk_1" {
		t.Fatalf("result = %#v", result)
	}
}

func TestDeleteFileSystemBackupKeepsTheServerConflict(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		writeAdminJSON(t, w, http.StatusConflict, map[string]any{"error": "backup is snapshotting and cannot be deleted", "code": "conflict"})
	})
	_, err := service.DeleteFileSystemBackup(context.Background(), DeleteFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", ConfirmBackupID: "bk_1"})
	if got := apperr.CodeFor(err); got != "fs.backup_conflict" {
		t.Fatalf("code = %q", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "snapshotting") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
}

// restoreTestHandler is the fake backend for one restore flow: a ready archive,
// a restore that creates its target, and a job that becomes ready on the second
// poll. The response carries the created file system and its one-time token, as
// the server does.
func restoreTestHandler(t *testing.T, polls *int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode restore body: %v", err)
				return
			}
			labels, _ := body["label"].(map[string]any)
			if body["display_name"] != "restored-workspace" || labels["team"] != "ai" {
				t.Errorf("restore body = %#v", body)
			}
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
				"source":     map[string]any{"tenant_id": "tenant-1", "display_name": "source-workspace"},
				"target":     map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace", "api_key": "restored-owner-token"},
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs/rs_1":
			*polls++
			if *polls < 2 {
				writeAdminJSON(t, w, http.StatusOK, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "copying_objects", "phase": "objects", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
				return
			}
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "ready", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z", "completed_at": "2026-12-02T00:10:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}
}

func TestRestoreFileSystemBackupCreatesTargetAndStoresToken(t *testing.T) {
	polls := 0
	service, profile, log := backupTestService(t, restoreTestHandler(t, &polls))
	displayName := "restored-workspace"

	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName, Labels: map[string]string{"team": "ai"}, Wait: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "ready" || result.RestoreID != "rs_1" || result.TargetFileSystemID != "tenant-new" {
		t.Fatalf("result = %#v", result)
	}
	if !result.TargetCredentialsStored || result.TargetDisplayName != "restored-workspace" || result.TargetFSToken != "" {
		t.Fatalf("target metadata = %#v", result)
	}
	credential, err := fscred.GetCredential(profile.HomeDir, profile.Name, "tenant-new")
	if err != nil {
		t.Fatalf("read stored target credential: %v", err)
	}
	if credential.APIKey != "restored-owner-token" {
		t.Fatalf("stored credential = %#v", credential)
	}
	// The client never provisions the target itself: all it does is read the
	// archive, queue the restore, and follow the job.
	want := []string{
		"GET /v1/admin/tenants/tenant-1/backups/bk_1",
		"POST /v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs",
		"GET /v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs/rs_1",
		"GET /v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs/rs_1",
	}
	got := log.list()
	if len(got) != len(want) {
		t.Fatalf("requests = %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("request %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRestoreFileSystemBackupWithoutWaitQueuesAndReportsTheTarget(t *testing.T) {
	polls := 0
	service, profile, _ := backupTestService(t, restoreTestHandler(t, &polls))
	displayName := "restored-workspace"

	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName, Labels: map[string]string{"team": "ai"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "pending" || result.RestoreID != "rs_1" || result.TargetFileSystemID != "tenant-new" || !result.TargetCredentialsStored {
		t.Fatalf("result = %#v", result)
	}
	if polls != 0 {
		t.Fatalf("polls = %d, want none without --wait", polls)
	}
}

func TestRestoreFileSystemBackupRefusesANonRestorableArchiveBeforeQueueing(t *testing.T) {
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			t.Errorf("a non-restorable archive queued a restore: %s %s", r.Method, r.URL.RequestURI())
			return
		}
		writeAdminJSON(t, w, http.StatusOK, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "snapshotting", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
	})
	displayName := "restored-workspace"

	_, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName,
	})
	if got := apperr.CodeFor(err); got != "fs.backup_not_restorable" {
		t.Fatalf("code = %q", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "snapshotting") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
	if got := log.list(); len(got) != 1 {
		t.Fatalf("requests = %#v, want only the backup read", got)
	}
}

func TestRestoreFileSystemBackupWaitsForARunningBackupWhenAsked(t *testing.T) {
	backupPolls, restorePolls := 0, 0
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			backupPolls++
			status := "snapshotting"
			if backupPolls >= 2 {
				status = "ready"
			}
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": status, "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore-jobs"):
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace", "api_key": "owner-token"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/restore-jobs/rs_1"):
			restorePolls++
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "ready", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	displayName := "restored-workspace"

	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName, Wait: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if backupPolls != 2 || restorePolls != 1 || result.Status != "ready" {
		t.Fatalf("backupPolls=%d restorePolls=%d result=%#v", backupPolls, restorePolls, result)
	}
}

func TestRestoreFileSystemBackupValidatesItsInputs(t *testing.T) {
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid inputs made a request: %s %s", r.Method, r.URL.RequestURI())
	})
	badName := "x"
	cases := []struct {
		name string
		opts RestoreFileSystemBackupOptions
		code string
	}{
		{"missing file system", RestoreFileSystemBackupOptions{BackupID: "bk_1"}, "fs.missing_file_system_id"},
		{"missing backup", RestoreFileSystemBackupOptions{FileSystemID: "tenant-1"}, "fs.missing_backup_id"},
		{"invalid display name", RestoreFileSystemBackupOptions{FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &badName}, "fs.invalid_display_name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.Profile = profile
			_, err := service.RestoreFileSystemBackup(context.Background(), tc.opts)
			if got := apperr.CodeFor(err); got != tc.code {
				t.Fatalf("code = %q, want %q (%v)", got, tc.code, err)
			}
			if got := apperr.ExitCodeFor(err); got != 2 {
				t.Fatalf("exit code = %d, want 2", got)
			}
		})
	}
	if got := log.list(); len(got) != 0 {
		t.Fatalf("requests = %#v", got)
	}
}

func TestRestoreFileSystemBackupKeepsTheServerConflict(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore-jobs"):
			writeAdminJSON(t, w, http.StatusConflict, map[string]any{"error": "tenant is deleting and cannot be restored from", "code": "conflict"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	displayName := "restored-workspace"

	_, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName,
	})
	if got := apperr.CodeFor(err); got != "fs.backup_conflict" {
		t.Fatalf("code = %q", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "deleting") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
}

func TestRestoreFileSystemBackupFailedJobKeepsTheTargetItCreated(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore-jobs"):
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace", "api_key": "owner-token"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/restore-jobs/rs_1"):
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "failed", "last_error": "restore target is not empty", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	displayName := "restored-workspace"

	_, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName, Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.restore_failed" {
		t.Fatalf("code = %q", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "restore target is not empty") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
	if !strings.Contains(apperr.MessageFor(err), "delete-file-system --file-system-id tenant-new --confirm-file-system-name restored-workspace") {
		t.Fatalf("message = %q, want the kept-target cleanup command", apperr.MessageFor(err))
	}
	partial := err.(interface{ StructuredResult() any }).StructuredResult().(RestoreFileSystemBackupResult)
	if partial.TargetFileSystemID != "tenant-new" || partial.TargetDisplayName != "restored-workspace" || partial.Status != "failed" {
		t.Fatalf("partial result = %#v", partial)
	}
}

func TestRestoreFileSystemBackupWaitTimeoutKeepsTheRestoreRecord(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore-jobs"):
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace", "api_key": "owner-token"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/restore-jobs/rs_1"):
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "loading_rows", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	service.BackupWaitTimeout = 25 * time.Millisecond
	displayName := "restored-workspace"

	_, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName, Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.operation_wait_timeout" {
		t.Fatalf("code = %q", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "describe-file-system-restore-job") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
	partial := err.(interface{ StructuredResult() any }).StructuredResult().(RestoreFileSystemBackupResult)
	if partial.Status != "loading_rows" || partial.TargetDisplayName != "restored-workspace" {
		t.Fatalf("partial result = %#v", partial)
	}
}

func TestRestoreFileSystemBackupReturnsTheTokenWhenStorageFails(t *testing.T) {
	var (
		service Service
		profile *config.Profile
	)
	service, profile, _ = backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore-jobs"):
			// Break the credential store after the preflight, so the created token
			// cannot be written. The command must still hand it back.
			root := filepath.Join(profile.HomeDir, ".ti", "fs_credentials")
			_ = os.RemoveAll(root)
			if err := os.WriteFile(root, []byte("not a directory"), 0o600); err != nil {
				t.Errorf("break credential store: %v", err)
				return
			}
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace", "api_key": "owner-token"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	displayName := "restored-workspace"
	var stderr strings.Builder
	service.Stderr = &stderr

	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.TargetCredentialsStored || result.TargetFSToken != "owner-token" {
		t.Fatalf("result = %#v", result)
	}
	if !strings.Contains(stderr.String(), "could not be stored locally") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRestoreFileSystemBackupRejectsAResponseWithoutAToken(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore-jobs"):
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending", "source": map[string]any{"tenant_id": "tenant-1"}, "target": map[string]any{"tenant_id": "tenant-new"}, "created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	displayName := "restored-workspace"

	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName,
	})
	if got := apperr.CodeFor(err); got != "fs.restore_token_missing" {
		t.Fatalf("code = %q (%v)", got, err)
	}
	for _, want := range []string{"tenant-new", "generate-file-system-token"} {
		if !strings.Contains(apperr.MessageFor(err), want) {
			t.Fatalf("message = %q, want %q", apperr.MessageFor(err), want)
		}
	}
	if result.RestoreID != "rs_1" || result.TargetFileSystemID != "tenant-new" {
		t.Fatalf("result = %#v, want the accepted restore record", result)
	}
}

func TestBackupSettingRoundTrip(t *testing.T) {
	reads := 0
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/tenants/tenant-1/backup-setting" {
			t.Errorf("unexpected path %s", r.URL.Path)
			return
		}
		switch r.Method {
		case http.MethodGet:
			reads++
			if reads == 1 {
				writeAdminJSON(t, w, http.StatusOK, map[string]any{"tenant_id": "tenant-1", "retention": map[string]any{"days": 7}})
				return
			}
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"tenant_id": "tenant-1", "retention": map[string]any{"days": 7}})
		case http.MethodPut:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode setting body: %v", err)
				return
			}
			retention, _ := body["retention"].(map[string]any)
			if retention["days"] != float64(21) || len(body) != 1 {
				t.Errorf("setting body = %#v", body)
			}
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"tenant_id": "tenant-1", "retention": map[string]any{"days": 21}})
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	})

	setting, err := service.DescribeFileSystemBackupSetting(context.Background(), DescribeFileSystemBackupSettingOptions{Profile: profile, FileSystemID: "tenant-1"})
	if err != nil {
		t.Fatal(err)
	}
	if setting.Retention.Days != 7 {
		t.Fatalf("default setting = %#v", setting)
	}
	updated, err := service.UpdateFileSystemBackupSetting(context.Background(), UpdateFileSystemBackupSettingOptions{Profile: profile, FileSystemID: "tenant-1", RetentionDays: 21})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Retention.Days != 21 {
		t.Fatalf("updated setting = %#v", updated)
	}
	want := []string{
		"GET /v1/admin/tenants/tenant-1/backup-setting",
		"PUT /v1/admin/tenants/tenant-1/backup-setting",
	}
	got := log.list()
	if len(got) != len(want) {
		t.Fatalf("requests = %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("request %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBackupSettingValidatesTheWindow(t *testing.T) {
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid window made a request: %s %s", r.Method, r.URL.RequestURI())
	})
	for _, days := range []int{0, -1, 181} {
		_, err := service.UpdateFileSystemBackupSetting(context.Background(), UpdateFileSystemBackupSettingOptions{Profile: profile, FileSystemID: "tenant-1", RetentionDays: days})
		if got := apperr.CodeFor(err); got != "fs.backup_retention_invalid" {
			t.Fatalf("days %d: code = %q (%v)", days, got, err)
		}
		if got := apperr.ExitCodeFor(err); got != 2 {
			t.Fatalf("days %d: exit code = %d", days, got)
		}
	}
	if got := log.list(); len(got) != 0 {
		t.Fatalf("requests = %#v", got)
	}
}

func TestBackupDryRunsDescribeTheRequest(t *testing.T) {
	service, profile, log := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("dry-run made a request: %s %s", r.Method, r.URL.RequestURI())
	})
	displayName := "restored-workspace"

	create, err := service.DryRunCreateFileSystemBackup(context.Background(), "ti fs create-file-system-backup", CreateFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", Wait: true})
	if err != nil {
		t.Fatal(err)
	}
	if create.Operation != "create_file_system_backup" || create.Request.Method != http.MethodPost || create.Request.Path != "/v1/admin/tenants/tenant-1/backups" {
		t.Fatalf("create dry-run = %#v", create)
	}
	assertDryRunChecks(t, create, "config_and_credentials", "endpoint_selection", "permission_requirement", "file_system_id", "post_create_wait", "remote_mutation")

	del, err := service.DryRunDeleteFileSystemBackup(context.Background(), "ti fs delete-file-system-backup", DeleteFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", ConfirmBackupID: "bk_1"})
	if err != nil {
		t.Fatal(err)
	}
	if del.Request.Method != http.MethodDelete || del.Request.Path != "/v1/admin/tenants/tenant-1/backups/bk_1" {
		t.Fatalf("delete dry-run = %#v", del)
	}
	assertDryRunChecks(t, del, "delete_confirmation", "backup_id")

	restore, err := service.DryRunRestoreFileSystemBackup(context.Background(), "ti fs restore-file-system-backup", RestoreFileSystemBackupOptions{Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", DisplayName: &displayName, Wait: true})
	if err != nil {
		t.Fatal(err)
	}
	if restore.Request.Method != http.MethodPost || restore.Request.Path != "/v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs" {
		t.Fatalf("restore dry-run = %#v", restore)
	}
	body, ok := restore.Request.Body.(apifs.AdminRestoreCreateRequest)
	if !ok || body.DisplayName != "restored-workspace" {
		t.Fatalf("restore dry-run body = %#v", restore.Request.Body)
	}
	assertDryRunChecks(t, restore, "backup_restorability", "target_file_system", "post_create_wait")

	setting, err := service.DryRunUpdateFileSystemBackupSetting(context.Background(), "ti fs update-file-system-backup-setting", UpdateFileSystemBackupSettingOptions{Profile: profile, FileSystemID: "tenant-1", RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if setting.Request.Method != http.MethodPut || setting.Request.Path != "/v1/admin/tenants/tenant-1/backup-setting" {
		t.Fatalf("update setting dry-run = %#v", setting)
	}
	assertDryRunChecks(t, setting, "retention_window")

	if got := log.list(); len(got) != 0 {
		t.Fatalf("requests = %#v", got)
	}
}

func assertDryRunChecks(t *testing.T, result any, names ...string) {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal dry-run result: %v", err)
	}
	var decoded struct {
		Checks []struct {
			Name string `json:"name"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("decode dry-run result: %v", err)
	}
	checks := make([]string, 0, len(decoded.Checks))
	for _, check := range decoded.Checks {
		checks = append(checks, check.Name)
	}
	for _, name := range names {
		found := false
		for _, check := range checks {
			if check == name {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("dry-run checks %v are missing %q", checks, name)
		}
	}
}

func TestBackupHumanRendering(t *testing.T) {
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	expires := created.AddDate(0, 1, 0)
	snapshot := created.Add(time.Second)
	backup := FileSystemBackup{
		FileSystemID: "tenant-1", BackupID: "bk_1", Status: "ready", Phase: "verify",
		SnapshotAt: &snapshot, RowCount: 12, ObjectCount: 1, ObjectBytes: 2048,
		CreatedBy: "api-key:1a2b", CreatedAt: created, UpdatedAt: created.Add(5 * time.Minute), ExpiresAt: &expires,
	}
	text := backup.Human()
	for _, want := range []string{"Backup ID: bk_1", "Status: ready", "Snapshot: 2026-12-01T00:00:01Z", "Rows: 12", "Objects: 1", "Object bytes: 2048", "Expires: 2027-01-01T00:00:00Z", "Created by: api-key:1a2b"} {
		if !strings.Contains(text, want) {
			t.Fatalf("backup text missing %q:\n%s", want, text)
		}
	}

	list := ListFileSystemBackupsResult{FileSystemID: "tenant-1", Backups: []FileSystemBackup{backup}, NextBefore: &expires}
	listText := list.Human()
	for _, want := range []string{"BACKUP_ID", "bk_1", "Shown 1 backup(s).", "Next page: --before 2027-01-01T00:00:00Z"} {
		if !strings.Contains(listText, want) {
			t.Fatalf("backup list text missing %q:\n%s", want, listText)
		}
	}
	if empty := (ListFileSystemBackupsResult{FileSystemID: "tenant-1"}).Human(); !strings.Contains(empty, "has no backups") {
		t.Fatalf("empty list text = %q", empty)
	}

	restore := FileSystemRestore{
		FileSystemID: "tenant-1", BackupID: "bk_1", RestoreID: "rs_1", TargetFileSystemID: "tenant-2",
		Status: "ready", Phase: "verify", CreatedAt: created, UpdatedAt: created, CompletedAt: &expires,
	}
	restoreText := restore.Human()
	for _, want := range []string{"Restore ID: rs_1", "Target file system ID: tenant-2", "Status: ready", "Completed: 2027-01-01T00:00:00Z"} {
		if !strings.Contains(restoreText, want) {
			t.Fatalf("restore text missing %q:\n%s", want, restoreText)
		}
	}

	restores := ListFileSystemRestoresResult{FileSystemID: "tenant-1", BackupID: "bk_1", Restores: []FileSystemRestore{restore}}
	restoresText := restores.Human()
	for _, want := range []string{"RESTORE_ID", "rs_1", "tenant-2", "Shown 1 restore(s) of backup bk_1."} {
		if !strings.Contains(restoresText, want) {
			t.Fatalf("restore list text missing %q:\n%s", want, restoresText)
		}
	}

	restore.TargetDisplayName = "restored-workspace"
	createdTarget := RestoreFileSystemBackupResult{FileSystemRestore: restore, TargetCredentialsStored: true}
	createdText := createdTarget.Human()
	for _, want := range []string{"Target file system ID: tenant-2 (restored-workspace)", "Target credentials stored: true"} {
		if !strings.Contains(createdText, want) {
			t.Fatalf("created-target text missing %q:\n%s", want, createdText)
		}
	}

	setting := BackupSetting{FileSystemID: "tenant-1", Retention: BackupRetention{Days: 30}}
	if text := setting.Human(); !strings.Contains(text, "Retention days: 30") || strings.Contains(text, "source") {
		t.Fatalf("setting text = %q", text)
	}
	if text := (DeleteFileSystemBackupResult{FileSystemID: "tenant-1", BackupID: "bk_1", Status: "deleted"}).Human(); !strings.Contains(text, "Status: deleted") {
		t.Fatalf("delete text = %q", text)
	}
}

func TestBackupErrorMappingNamesTheMissingResource(t *testing.T) {
	missingRestore := mapBackupError(&api.Error{StatusCode: 404}, "tenant-1", "bk_1", "rs_1")
	if got := apperr.CodeFor(missingRestore); got != "fs.restore_not_found" {
		t.Fatalf("restore code = %q", got)
	}
	missingBackup := mapBackupError(&api.Error{StatusCode: 404}, "tenant-1", "bk_1", "")
	if got := apperr.CodeFor(missingBackup); got != "fs.backup_not_found" {
		t.Fatalf("backup code = %q", got)
	}
	missingTenant := mapBackupError(&api.Error{StatusCode: 404}, "tenant-1", "", "")
	if got := apperr.CodeFor(missingTenant); got != "fs.backup_unavailable" {
		t.Fatalf("tenant code = %q", got)
	}
	if got := mapBackupError(fmt.Errorf("transport reset"), "tenant-1", "bk_1", ""); got == nil || got.Error() != "transport reset" {
		t.Fatalf("non-API error = %v", got)
	}
}

// TestCreateFileSystemBackupPollFailureKeepsTheCreatedJob pins the first poll
// failure: the created archive keeps running, so the command must report its ID
// and the inspection command, never a zero record that invites a second backup.
func TestCreateFileSystemBackupPollFailureKeepsTheCreatedJob(t *testing.T) {
	polls := 0
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups":
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
				"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			polls++
			http.Error(w, `{"error":"transient"}`, http.StatusInternalServerError)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if err == nil {
		t.Fatal("a poll failure reported success")
	}
	if got := apperr.CodeFor(err); got != "fs.backup_wait_failed" {
		t.Fatalf("code = %q, want fs.backup_wait_failed", got)
	}
	for _, want := range []string{"bk_1", "tenant-1", "the job keeps running", "describe-file-system-backup"} {
		if !strings.Contains(apperr.MessageFor(err), want) {
			t.Fatalf("message = %q, want %q", apperr.MessageFor(err), want)
		}
	}
	if result.BackupID != "bk_1" || result.FileSystemID != "tenant-1" {
		t.Fatalf("result = %#v, want the created backup", result)
	}
	if polls == 0 {
		t.Fatal("the first poll was not attempted")
	}
}

// TestCreateFileSystemBackupLaterPollFailureKeepsTheLastRecord pins a failure
// after a successful poll: the last observed state is what the caller sees.
func TestCreateFileSystemBackupLaterPollFailureKeepsTheLastRecord(t *testing.T) {
	polls := 0
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups":
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
				"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			polls++
			if polls == 1 {
				writeAdminJSON(t, w, http.StatusOK, map[string]any{
					"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "snapshotting", "phase": "snapshot",
					"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:01:00Z",
				})
				return
			}
			http.Error(w, `{"error":"transient"}`, http.StatusInternalServerError)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if apperr.CodeFor(err) != "fs.backup_wait_failed" {
		t.Fatalf("error = %v, want fs.backup_wait_failed", err)
	}
	if result.BackupID != "bk_1" || result.Status != "snapshotting" || result.Phase != "snapshot" {
		t.Fatalf("result = %#v, want the last observed row", result)
	}
}

// TestRestoreFileSystemBackupPollFailureKeepsTheCreatedJob pins the same contract
// for the resource-creating command: a poll failure must not lose the restore ID
// or the target, because retrying would create a second file system.
func TestRestoreFileSystemBackupPollFailureKeepsTheCreatedJob(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs":
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
				"source": map[string]any{"tenant_id": "tenant-1"},
				"target": map[string]any{"tenant_id": "tenant-2", "api_key": "owner-token"},
			})
		default:
			http.Error(w, `{"error":"transient"}`, http.StatusInternalServerError)
		}
	})
	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
	})
	if err == nil {
		t.Fatal("a poll failure reported success")
	}
	if got := apperr.CodeFor(err); got != "fs.restore_wait_failed" {
		t.Fatalf("code = %q, want fs.restore_wait_failed", got)
	}
	for _, want := range []string{"rs_1", "the job keeps running", "describe-file-system-restore-job"} {
		if !strings.Contains(apperr.MessageFor(err), want) {
			t.Fatalf("message = %q, want %q", apperr.MessageFor(err), want)
		}
	}
	if result.RestoreID != "rs_1" || result.TargetFileSystemID != "tenant-2" || !result.TargetCredentialsStored {
		t.Fatalf("result = %#v, want the created restore and target", result)
	}
}

// TestRestoreFileSystemBackupLaterPollFailureKeepsTheLastRecord is the restore
// side of the later-poll case: the last observed job state survives the error.
func TestRestoreFileSystemBackupLaterPollFailureKeepsTheLastRecord(t *testing.T) {
	polls := 0
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs":
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
				"source": map[string]any{"tenant_id": "tenant-1"},
				"target": map[string]any{"tenant_id": "tenant-2", "api_key": "owner-token"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1/restore-jobs/rs_1":
			polls++
			if polls == 1 {
				writeAdminJSON(t, w, http.StatusOK, map[string]any{
					"restore_id": "rs_1", "backup_id": "bk_1", "status": "copying_objects", "phase": "objects",
					"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:01:00Z",
					"source": map[string]any{"tenant_id": "tenant-1"},
					"target": map[string]any{"tenant_id": "tenant-2"},
				})
				return
			}
			http.Error(w, `{"error":"transient"}`, http.StatusInternalServerError)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
	})
	if apperr.CodeFor(err) != "fs.restore_wait_failed" {
		t.Fatalf("error = %v, want fs.restore_wait_failed", err)
	}
	if result.RestoreID != "rs_1" || result.Status != "copying_objects" || result.Phase != "objects" || result.TargetFileSystemID != "tenant-2" {
		t.Fatalf("result = %#v, want the last observed row with the created target", result)
	}
}

// TestCreateFileSystemBackupPollFailureKeepsTheServerClassification pins that a
// failed poll is not flattened into one sentence: a gone archive, a rejected
// key, a missing permission and a 5xx keep their own code, category and advice,
// while only the last one may claim the job keeps running.
func TestCreateFileSystemBackupPollFailureKeepsTheServerClassification(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		wantCode     string
		wantMessage  string
		wantCategory string
		wantExit     int
	}{
		{name: "gone", status: http.StatusNotFound, body: `{"error":"backup not found"}`, wantCode: "fs.backup_not_found", wantMessage: "list backups", wantCategory: "api", wantExit: 1},
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"error":"invalid key"}`, wantCode: "auth.invalid_credentials", wantMessage: "authentication failed", wantCategory: "authentication", wantExit: 3},
		{name: "forbidden", status: http.StatusForbidden, body: `{"error":"denied"}`, wantCode: "authz.permission_denied", wantMessage: "permission denied", wantCategory: "authorization", wantExit: 4},
		{name: "server", status: http.StatusInternalServerError, body: `{"error":"transient"}`, wantCode: "fs.backup_wait_failed", wantMessage: "the job keeps running", wantCategory: "runtime", wantExit: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
						"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
						"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
					})
				default:
					http.Error(w, tc.body, tc.status)
				}
			})
			result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
				Profile: profile, FileSystemID: "tenant-1", Wait: true,
			})
			if err == nil {
				t.Fatal("a poll failure reported success")
			}
			if got := apperr.CodeFor(err); got != tc.wantCode {
				t.Fatalf("code = %q, want %q", got, tc.wantCode)
			}
			if got := apperr.CategoryFor(err); got != tc.wantCategory {
				t.Fatalf("category = %q, want %q", got, tc.wantCategory)
			}
			if got := apperr.ExitCodeFor(err); got != tc.wantExit {
				t.Fatalf("exit = %d, want %d", got, tc.wantExit)
			}
			if !strings.Contains(apperr.MessageFor(err), tc.wantMessage) {
				t.Fatalf("message = %q, want %q", apperr.MessageFor(err), tc.wantMessage)
			}
			if result.BackupID != "bk_1" || result.FileSystemID != "tenant-1" {
				t.Fatalf("result = %#v, want the created backup", result)
			}
		})
	}
}

// TestRestoreFileSystemBackupPollNotFoundKeepsTheRestoreCode covers the restore
// path's 404: it names the restore and the list command, not "the job keeps
// running" for a row that is gone.
func TestRestoreFileSystemBackupPollNotFoundKeepsTheRestoreCode(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost:
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
				"source": map[string]any{"tenant_id": "tenant-1"},
				"target": map[string]any{"tenant_id": "tenant-2", "api_key": "owner-token"},
			})
		default:
			http.Error(w, `{"error":"restore not found"}`, http.StatusNotFound)
		}
	})
	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.restore_not_found" {
		t.Fatalf("code = %q, want fs.restore_not_found", got)
	}
	if !strings.Contains(apperr.MessageFor(err), "list restore jobs") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
	if strings.Contains(apperr.MessageFor(err), "keeps running") {
		t.Fatalf("message = %q, a gone restore must not claim it keeps running", apperr.MessageFor(err))
	}
	if result.RestoreID != "rs_1" || result.TargetFileSystemID != "tenant-2" {
		t.Fatalf("result = %#v, want the created restore", result)
	}
}

// TestRestoreFileSystemBackupWaitKeepsTheCreateDisplayNames pins the merge into
// the seed: a job read may omit display names, and a wait must not replace the
// names the create response already returned.
func TestRestoreFileSystemBackupWaitKeepsTheCreateDisplayNames(t *testing.T) {
	polls := 0
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_1":
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost:
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
				"source": map[string]any{"tenant_id": "tenant-1", "display_name": "source-workspace"},
				"target": map[string]any{"tenant_id": "tenant-new", "display_name": "restored-workspace", "api_key": "owner-token"},
			})
		case r.Method == http.MethodGet:
			polls++
			// The job read keeps the target id but cannot resolve either name.
			writeAdminJSON(t, w, http.StatusOK, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "ready",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:10:00Z",
				"source": map[string]any{"tenant_id": "tenant-1"},
				"target": map[string]any{"tenant_id": "tenant-new"},
			})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if polls == 0 || result.TargetDisplayName != "restored-workspace" || result.SourceDisplayName != "source-workspace" {
		t.Fatalf("result = %#v (polls=%d), want the create display names preserved", result, polls)
	}
}
