package fs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidbcloud/ti-cli/internal/api/endpoints"
	"github.com/tidbcloud/ti-cli/internal/apperr"
)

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
		{name: "forbidden", status: http.StatusForbidden, body: `{"error":"denied"}`, wantCode: "authz.permission_denied", wantMessage: "fs.backup.read", wantCategory: "authorization", wantExit: 4},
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

// TestCreateFileSystemBackupPollTransportFailureKeepsWaitFailed pins the class
// that regressed: a round trip that never produces an HTTP answer is not a
// server verdict, so the job may still be running and the record must say so.
func TestCreateFileSystemBackupPollTransportFailureKeepsWaitFailed(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
				"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
			})
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("response writer cannot be hijacked")
			return
		}
		conn, _, err := hijacker.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	})
	result, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.backup_wait_failed" {
		t.Fatalf("code = %q, want fs.backup_wait_failed: %q", got, apperr.MessageFor(err))
	}
	if !strings.Contains(apperr.MessageFor(err), "describe-file-system-backup") || !strings.Contains(apperr.MessageFor(err), "the job keeps running") {
		t.Fatalf("message = %q", apperr.MessageFor(err))
	}
	if strings.Contains(apperr.MessageFor(err), "try again") {
		t.Fatalf("message = %q, must not invite a retry", apperr.MessageFor(err))
	}
	if result.BackupID != "bk_1" {
		t.Fatalf("result = %#v", result)
	}
	structured, ok := err.(interface{ StructuredResult() any })
	if !ok {
		t.Fatalf("error %T carries no structured result", err)
	}
	if got := structured.StructuredResult().(FileSystemBackup); got.BackupID != "bk_1" {
		t.Fatalf("structured result = %#v, want the created backup", got)
	}
}

// TestCreateFileSystemBackupPollRateLimitKeepsWaitFailed pins 429 as pacing,
// not a definitive verdict: the job keeps running and the record survives.
func TestCreateFileSystemBackupPollRateLimitKeepsWaitFailed(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
				"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
			})
			return
		}
		http.Error(w, `{"error":"slow down"}`, http.StatusTooManyRequests)
	})
	_, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.backup_wait_failed" {
		t.Fatalf("code = %q, want fs.backup_wait_failed: %q", got, apperr.MessageFor(err))
	}
	if !strings.Contains(apperr.MessageFor(err), "the service is rate limiting requests") {
		t.Fatalf("message = %q, want the fixed rate-limit sentence", apperr.MessageFor(err))
	}
	if strings.Contains(apperr.MessageFor(err), "slow down") {
		t.Fatalf("message = %q, must not splice the server body", apperr.MessageFor(err))
	}
}

// TestCreateFileSystemBackupPollDecodeFailureKeepsWaitFailed pins an undecodable
// 2xx response as an unknown job state, not a definitive answer.
func TestCreateFileSystemBackupPollDecodeFailureKeepsWaitFailed(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
				"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"backup_id":`))
	})
	_, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.backup_wait_failed" {
		t.Fatalf("code = %q, want fs.backup_wait_failed: %q", got, apperr.MessageFor(err))
	}
}

// TestWaitResolvesTheCatalogOnce pins the endpoint lifecycle: every client the
// command needs is built from the create's endpoint before the job is accepted,
// so a catalog failure cannot sit between acceptance and the first poll.
func TestWaitResolvesTheCatalogOnce(t *testing.T) {
	var catalogRequests atomic.Int32
	var adminURL string
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/backups"):
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
		case r.Method == http.MethodGet:
			writeAdminJSON(t, w, http.StatusOK, map[string]any{"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "snapshotting", "phase": "snapshot", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer admin.Close()
	adminURL = admin.URL
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		catalogRequests.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"regions": []map[string]string{{
			"regionId": "aws-us-east-1", "cloudProvider": "aws", "serviceAddress": adminURL, "state": "ACTIVE",
		}}})
	}))
	defer catalog.Close()
	service := Service{
		HomeDir:                t.TempDir(),
		Resolver:               endpoints.Resolver{FSRegionsBaseURL: catalog.URL},
		BackupWaitTimeout:      100 * time.Millisecond,
		BackupWaitPollInterval: time.Millisecond,
	}
	if _, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: testProfile(), FileSystemID: "tenant-1", Wait: true,
	}); err == nil {
		t.Fatal("a stuck backup reported success")
	}
	if got := catalogRequests.Load(); got != 1 {
		t.Fatalf("catalog requests = %d, want 1 for create + wait", got)
	}
	// The stuck post must still be the timeout, not a resolver failure.
	if _, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: testProfile(), FileSystemID: "tenant-1", Wait: true,
	}); apperr.CodeFor(err) != "fs.operation_wait_timeout" {
		t.Fatalf("stuck wait code = %q, want fs.operation_wait_timeout", apperr.CodeFor(err))
	}
}

// TestRestoreWaitResolvesTheCatalogOnce is the restore sibling: archive read,
// create and poll all use the one endpoint resolved at command start.
func TestRestoreWaitResolvesTheCatalogOnce(t *testing.T) {
	var catalogRequests atomic.Int32
	var adminURL string
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
			writeAdminJSON(t, w, http.StatusOK, readyBackup())
		case r.Method == http.MethodPost:
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
				"source": map[string]any{"tenant_id": "tenant-1"},
				"target": map[string]any{"tenant_id": "tenant-2", "api_key": "owner-token"},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/restore-jobs/rs_1"):
			writeAdminJSON(t, w, http.StatusOK, map[string]any{
				"restore_id": "rs_1", "backup_id": "bk_1", "status": "copying_objects",
				"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
				"source": map[string]any{"tenant_id": "tenant-1"},
				"target": map[string]any{"tenant_id": "tenant-2"},
			})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer admin.Close()
	adminURL = admin.URL
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		catalogRequests.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"regions": []map[string]string{{
			"regionId": "aws-us-east-1", "cloudProvider": "aws", "serviceAddress": adminURL, "state": "ACTIVE",
		}}})
	}))
	defer catalog.Close()
	service := Service{
		HomeDir:                t.TempDir(),
		Resolver:               endpoints.Resolver{FSRegionsBaseURL: catalog.URL},
		BackupWaitTimeout:      100 * time.Millisecond,
		BackupWaitPollInterval: time.Millisecond,
	}
	if _, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: testProfile(), FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
	}); err == nil {
		t.Fatal("a stuck restore reported success")
	}
	if got := catalogRequests.Load(); got != 1 {
		t.Fatalf("catalog requests = %d, want 1 for archive read + create + wait", got)
	}
	if _, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
		Profile: testProfile(), FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
	}); apperr.CodeFor(err) != "fs.operation_wait_timeout" {
		t.Fatalf("stuck wait code = %q, want fs.operation_wait_timeout", apperr.CodeFor(err))
	}
}

// TestWaitCancellationKeepsTheRecord pins the cancellation sentence: no timeout
// budget, the created ID, and the record the command renders.
func TestWaitCancellationKeepsTheRecord(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
				"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "pending",
				"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
			})
			return
		}
		cancel()
		writeAdminJSON(t, w, http.StatusOK, map[string]any{
			"backup_id": "bk_1", "tenant_id": "tenant-1", "status": "snapshotting",
			"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
		})
	})
	result, err := service.CreateFileSystemBackup(ctx, CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if got := apperr.CodeFor(err); got != "fs.operation_wait_canceled" {
		t.Fatalf("code = %q, want fs.operation_wait_canceled", got)
	}
	message := apperr.MessageFor(err)
	if strings.Contains(message, "within") {
		t.Fatalf("message = %q, cancellation must not carry the budget", message)
	}
	if !strings.Contains(message, "waiting was canceled and the job keeps running") {
		t.Fatalf("message = %q", message)
	}
	if result.BackupID != "bk_1" {
		t.Fatalf("result = %#v, want the created backup", result)
	}
}

// TestCreateBackupNetworkFailureNamesTheListCommand pins the create advice: a
// transport failure may still have reached the server, so the error tells the
// caller to list before retrying.
func TestCreateBackupNetworkFailureNamesTheListCommand(t *testing.T) {
	service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("response writer cannot be hijacked")
			return
		}
		conn, _, err := hijacker.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	})
	_, err := service.CreateFileSystemBackup(context.Background(), CreateFileSystemBackupOptions{
		Profile: profile, FileSystemID: "tenant-1", Wait: true,
	})
	if got := apperr.CodeFor(err); got != "api.network_error" {
		t.Fatalf("code = %q, want api.network_error", got)
	}
	for _, want := range []string{"may have been accepted", "ti fs list-file-system-backups --file-system-id tenant-1"} {
		if !strings.Contains(apperr.MessageFor(err), want) {
			t.Fatalf("message = %q, want %q", apperr.MessageFor(err), want)
		}
	}
}

// TestRestorePollTransportAndRateLimitAreWaitFailed covers the restore siblings
// of the transport/429 classes: the target record and the inspection command
// survive, and 429 never splices the server body.
func TestRestorePollTransportAndRateLimitAreWaitFailed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		handle func(http.ResponseWriter, *http.Request)
		want   string
	}{
		{
			name: "transport",
			handle: func(w http.ResponseWriter, _ *http.Request) {
				hijacker, ok := w.(http.Hijacker)
				if !ok {
					t.Errorf("response writer cannot be hijacked")
					return
				}
				conn, _, err := hijacker.Hijack()
				if err != nil {
					t.Errorf("hijack: %v", err)
					return
				}
				_ = conn.Close()
			},
			want: "the connection failed before the server answered",
		},
		{
			name: "rate limit",
			handle: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, `{"error":"slow down"}`, http.StatusTooManyRequests)
			},
			want: "the service is rate limiting requests",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, profile, _ := backupTestService(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/backups/bk_1"):
					writeAdminJSON(t, w, http.StatusOK, readyBackup())
				case r.Method == http.MethodPost:
					writeAdminJSON(t, w, http.StatusAccepted, map[string]any{
						"restore_id": "rs_1", "backup_id": "bk_1", "status": "pending",
						"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
						"source": map[string]any{"tenant_id": "tenant-1"},
						"target": map[string]any{"tenant_id": "tenant-2", "api_key": "owner-token"},
					})
				default:
					tc.handle(w, r)
				}
			})
			result, err := service.RestoreFileSystemBackup(context.Background(), RestoreFileSystemBackupOptions{
				Profile: profile, FileSystemID: "tenant-1", BackupID: "bk_1", Wait: true,
			})
			if got := apperr.CodeFor(err); got != "fs.restore_wait_failed" {
				t.Fatalf("code = %q, want fs.restore_wait_failed: %q", got, apperr.MessageFor(err))
			}
			if !strings.Contains(apperr.MessageFor(err), tc.want) || !strings.Contains(apperr.MessageFor(err), "describe-file-system-restore-job") {
				t.Fatalf("message = %q", apperr.MessageFor(err))
			}
			if result.RestoreID != "rs_1" || result.TargetFileSystemID != "tenant-2" {
				t.Fatalf("result = %#v, want the created restore", result)
			}
		})
	}
}
