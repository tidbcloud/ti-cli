package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBackupAdmin is a stateful stand-in for the FS admin endpoints that back
// up and restore a tenant. It answers the exact routes the CLI calls, so the
// black-box test can pin request shapes, pagination, and the state transitions
// the CLI reports without a live deployment.
type fakeBackupAdmin struct {
	mu sync.Mutex

	backups    map[string]*fakeBackupRow
	order      []string
	nextBackup int
	polls      map[string]int

	restores     map[string]*fakeRestoreRow
	restoreOrder []string

	settingDays int
	deletes     int
	tenantPosts int
	restoreBody string
	pollFailure int
}

type fakeBackupRow struct {
	Name          string
	RetentionDays int
	ID            string
	Status        string
	Phase         string
	Created       time.Time
	Rows          int64
	Objects       int64
	Bytes         int64
	LastErr       string
	AutoReady     bool
}

type fakeRestoreRow struct {
	ID          string
	Backup      string
	Target      string
	DisplayName string
	APIKey      string
	Status      string
	Phase       string
	Err         string
}

func newFakeBackupAdmin() *fakeBackupAdmin {
	admin := &fakeBackupAdmin{
		settingDays: 7,
		backups:     map[string]*fakeBackupRow{},
		restores:    map[string]*fakeRestoreRow{},
	}
	// A running archive exists before the test starts, so the "restore refuses
	// an archive that is not restorable" path is reachable in one command.
	admin.order = append(admin.order, "bk_pending")
	admin.backups["bk_pending"] = &fakeBackupRow{ID: "bk_pending", Status: "snapshotting", Phase: "snapshot", Created: time.Now().UTC().Add(-time.Hour), Rows: 3}
	return admin
}

func (a *fakeBackupAdmin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	writeJSON := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/v1/admin/tenants":
		// The CLI must never provision the target itself: the backend owns it.
		a.tenantPosts++
		http.Error(w, `{"error":"unexpected tenant create","code":"invalid_request"}`, http.StatusInternalServerError)
	case r.Method == http.MethodGet && path == "/v1/admin/tenants/tenant-new":
		writeJSON(http.StatusOK, map[string]any{"tenant_id": "tenant-new", "display_name": "ti-e2e-restored", "label": map[string]string{}, "status": "active", "kind": "live"})
	case r.Method == http.MethodGet && path == "/v1/admin/tenants/tenant-src":
		writeJSON(http.StatusOK, map[string]any{"tenant_id": "tenant-src", "display_name": "ti-e2e-source", "label": map[string]string{}, "status": "active", "kind": "live"})
	case path == "/v1/admin/tenants/tenant-src/backup-setting":
		switch r.Method {
		case http.MethodGet:
			writeJSON(http.StatusOK, a.settingResponse())
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			var body struct {
				Retention struct {
					Days int `json:"days"`
				} `json:"retention"`
			}
			if err := json.Unmarshal(data, &body); err != nil || body.Retention.Days == 0 {
				http.Error(w, `{"error":"retention.days is required","code":"invalid_request"}`, http.StatusBadRequest)
				return
			}
			a.settingDays = body.Retention.Days
			writeJSON(http.StatusOK, a.settingResponse())
		case http.MethodDelete:
			// The server dropped the clear path; the fake must not keep it alive.
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		default:
			http.NotFound(w, r)
		}
	case path == "/v1/admin/tenants/tenant-src/backups":
		switch r.Method {
		case http.MethodPost:
			var body struct {
				BackupName string `json:"backup_name"`
				Retention  *struct {
					Days int `json:"days"`
				} `json:"retention"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			days := a.settingDays
			if body.Retention != nil {
				days = body.Retention.Days
			}
			a.nextBackup++
			id := "bk_" + strconv.Itoa(a.nextBackup)
			// Newer archives get newer timestamps, so the newest-first list order
			// and the created_at cursor agree with the response order.
			row := &fakeBackupRow{ID: id, Status: "pending", Phase: "queued", Created: time.Now().UTC().Add(time.Duration(a.nextBackup) * time.Second), Rows: 12, Objects: 1, Bytes: 2048, AutoReady: true}
			row.Name, row.RetentionDays = body.BackupName, days
			if row.Name == "" {
				row.Name = "backup-" + row.Created.Format("20060102-150405.000")
			}
			a.backups[id] = row
			a.order = append([]string{id}, a.order...)
			writeJSON(http.StatusAccepted, a.backupResponse(row))
		case http.MethodGet:
			limit := 20
			if raw := r.URL.Query().Get("limit"); raw != "" {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed <= 0 {
					http.Error(w, `{"error":"limit must be between 1 and 100","code":"invalid_request"}`, http.StatusBadRequest)
					return
				}
				limit = parsed
			}
			var before time.Time
			if raw := r.URL.Query().Get("before"); raw != "" {
				parsed, err := time.Parse(time.RFC3339, raw)
				if err != nil {
					http.Error(w, `{"error":"before must be an RFC3339 timestamp","code":"invalid_request"}`, http.StatusBadRequest)
					return
				}
				before = parsed
			}
			eligible := []*fakeBackupRow{}
			for _, id := range a.order {
				row := a.backups[id]
				if before.IsZero() || row.Created.Before(before) {
					eligible = append(eligible, row)
				}
			}
			items := []map[string]any{}
			for i, row := range eligible {
				if i == limit {
					break
				}
				items = append(items, a.backupResponse(row))
			}
			response := map[string]any{"items": items}
			// next_before is the last returned row's created_at and is present only
			// when another eligible row remains.
			if len(eligible) > limit {
				// Nano precision: the CLI prints and accepts exactly this value.
				response["next_before"] = eligible[limit-1].Created.UTC().Format(time.RFC3339Nano)
			}
			writeJSON(http.StatusOK, response)
		default:
			http.NotFound(w, r)
		}
	case strings.HasPrefix(path, "/v1/admin/tenants/tenant-src/backups/"):
		a.serveBackupItem(w, r, strings.TrimPrefix(path, "/v1/admin/tenants/tenant-src/backups/"), writeJSON)
	default:
		http.Error(w, `{"error":"not found","code":"not_found"}`, http.StatusNotFound)
	}
}

func (a *fakeBackupAdmin) serveBackupItem(w http.ResponseWriter, r *http.Request, rest string, writeJSON func(int, any)) {
	parts := strings.Split(rest, "/")
	id := parts[0]
	row, ok := a.backups[id]
	if !ok {
		http.Error(w, `{"error":"backup not found","code":"not_found"}`, http.StatusNotFound)
		return
	}
	switch {
	case len(parts) == 1 && r.Method == http.MethodGet:
		if a.pollFailure != 0 {
			http.Error(w, `{"error":"transient"}`, a.pollFailure)
			return
		}
		if row.Status == "pending" && row.AutoReady {
			row.Status = "ready"
			row.Phase = "verify"
		}
		writeJSON(http.StatusOK, a.backupResponse(row))
	case len(parts) == 1 && r.Method == http.MethodDelete:
		switch row.Status {
		case "pending", "snapshotting", "materializing":
			http.Error(w, `{"error":"backup is snapshotting and cannot be deleted","code":"conflict"}`, http.StatusConflict)
			return
		}
		a.deletes++
		delete(a.backups, id)
		a.order = removeID(a.order, id)
		w.WriteHeader(http.StatusNoContent)
	case len(parts) == 2 && parts[1] == "restore-jobs":
		switch r.Method {
		case http.MethodPost:
			data, _ := io.ReadAll(r.Body)
			a.restoreBody = string(data)
			var body struct {
				DisplayName string            `json:"display_name"`
				Label       map[string]string `json:"label"`
			}
			if err := json.Unmarshal(data, &body); err != nil || body.DisplayName == "" || body.Label["team"] != "ai" {
				http.Error(w, `{"error":"display_name and label are required","code":"invalid_request"}`, http.StatusBadRequest)
				return
			}
			restore := &fakeRestoreRow{ID: "rs_1", Backup: id, Target: "tenant-new", DisplayName: body.DisplayName, APIKey: "target-owner-token", Status: "pending"}
			if _, exists := a.restores[restore.ID]; !exists {
				a.restoreOrder = append([]string{restore.ID}, a.restoreOrder...)
			}
			a.restores[restore.ID] = restore
			response := a.restoreResponse(restore)
			response["target"].(map[string]any)["api_key"] = restore.APIKey
			writeJSON(http.StatusAccepted, response)
		case http.MethodGet:
			items := []map[string]any{}
			for _, restoreID := range a.restoreOrder {
				restore := a.restores[restoreID]
				if restore.Backup == id {
					items = append(items, a.restoreResponse(restore))
				}
			}
			writeJSON(http.StatusOK, map[string]any{"items": items})
		default:
			http.NotFound(w, r)
		}
	case len(parts) == 3 && parts[1] == "restore-jobs":
		restore, ok := a.restores[parts[2]]
		if !ok || restore.Backup != id {
			http.Error(w, `{"error":"restore not found","code":"not_found"}`, http.StatusNotFound)
			return
		}
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if restore.Status == "pending" {
			restore.Status = "ready"
			restore.Phase = "verify"
		}
		writeJSON(http.StatusOK, a.restoreResponse(restore))
	default:
		http.NotFound(w, r)
	}
}

func (a *fakeBackupAdmin) backupResponse(row *fakeBackupRow) map[string]any {
	response := map[string]any{
		"backup_id": row.ID, "tenant_id": "tenant-src", "status": row.Status, "phase": row.Phase,
		"created_at": row.Created.UTC().Format(time.RFC3339), "updated_at": row.Created.UTC().Add(time.Minute).Format(time.RFC3339),
		"row_count": row.Rows, "object_count": row.Objects, "object_bytes": row.Bytes,
	}
	if row.ID != "bk_pending" {
		response["backup_name"] = row.Name
		response["expires_at"] = row.Created.UTC().AddDate(0, 0, row.RetentionDays).Format(time.RFC3339)
		response["snapshot_ts"] = row.Created.UTC().Format(time.RFC3339)
	}
	if row.LastErr != "" {
		response["last_error"] = row.LastErr
	}
	return response
}

func (a *fakeBackupAdmin) restoreResponse(restore *fakeRestoreRow) map[string]any {
	response := map[string]any{
		"restore_id": restore.ID, "backup_id": restore.Backup, "status": restore.Status,
		"source":     map[string]any{"tenant_id": "tenant-src", "display_name": "source-workspace"},
		"target":     map[string]any{"tenant_id": restore.Target, "display_name": restore.DisplayName},
		"created_at": "2026-12-02T00:00:00Z", "updated_at": "2026-12-02T00:10:00Z",
	}
	if restore.Phase != "" {
		response["phase"] = restore.Phase
	}
	if restore.Status == "ready" {
		response["completed_at"] = "2026-12-02T00:10:00Z"
	}
	if restore.Err != "" {
		response["last_error"] = restore.Err
	}
	return response
}

func (a *fakeBackupAdmin) settingResponse() map[string]any {
	return map[string]any{"tenant_id": "tenant-src", "retention": map[string]any{"days": a.settingDays}}
}

func removeID(ids []string, id string) []string {
	out := ids[:0]
	for _, value := range ids {
		if value != id {
			out = append(out, value)
		}
	}
	return out
}

func TestFSBackupRestoreThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	admin := newFakeBackupAdmin()
	adminServer := httptest.NewServer(admin)
	defer adminServer.Close()
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: adminServer.URL})
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=backup-public",
		"TIDB_CLOUD_PRIVATE_KEY=backup-private",
	}
	configured := runTIWithInput(t, bin, "", env, "configure", "--profile", "stage", "--non-interactive")
	configured.wantExitCode(0)
	env = append(env, "TI_REGION_CODE=")
	run := func(args ...string) commandResult {
		t.Helper()
		full := append([]string{"--profile", "stage"}, args...)
		return runTIWithInput(t, bin, "", env, full...)
	}

	// One archive is created and followed to a restorable state.
	created := run("fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--wait")
	created.wantExitCode(0)
	created.wantStdoutContains(`"file_system_id": "tenant-src"`)
	created.wantStdoutContains(`"backup_id": "bk_1"`)
	created.wantStdoutContains(`"backup_name": "backup-`)
	created.wantStdoutContains(`"status": "ready"`)
	created.wantStdoutContains(`"row_count": 12`)
	created.wantStdoutContains(`"object_count": 1`)
	created.wantStdoutContains(`"object_bytes": 2048`)

	described := run("fs", "describe-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_1", "--output", "text")
	described.wantExitCode(0)
	described.wantStdoutContains("Backup ID: bk_1")
	described.wantStdoutContains("Backup name: backup-")
	described.wantStdoutContains("Status: ready")
	described.wantStdoutContains("Rows: 12")

	// A second archive makes pagination observable.
	second := run("fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--backup-name", "  before upgrade  ", "--retention-days", "030", "--wait")
	second.wantExitCode(0)
	second.wantStdoutContains(`"backup_id": "bk_2"`)
	second.wantStdoutContains(`"backup_name": "before upgrade"`)
	admin.mu.Lock()
	firstDays, secondDays := admin.backups["bk_1"].RetentionDays, admin.backups["bk_2"].RetentionDays
	admin.mu.Unlock()
	if firstDays != 7 || secondDays != 30 {
		t.Fatalf("backup retention = %d, %d", firstDays, secondDays)
	}

	firstPage := run("fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--limit", "1")
	firstPage.wantExitCode(0)
	firstPage.wantStdoutContains(`"backup_id": "bk_2"`)
	firstPage.wantStdoutContains(`"next_before":`)
	firstPageText := run("fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--limit", "1", "--output", "text")
	firstPageText.wantExitCode(0)
	firstPageText.wantStdoutContains("BACKUP_ID")
	firstPageText.wantStdoutContains("before upgrade")
	firstPageText.wantStdoutContains("Next page: --before")
	// The printed cursor must be accepted back, including its fractional seconds.
	var firstPageResult struct {
		NextBefore string `json:"next_before"`
	}
	if err := json.Unmarshal([]byte(firstPage.stdout), &firstPageResult); err != nil || firstPageResult.NextBefore == "" {
		t.Fatalf("decode next_before: %v\n%s", err, firstPage.stdout)
	}
	secondPage := run("fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--limit", "1", "--before", firstPageResult.NextBefore)
	secondPage.wantExitCode(0)
	secondPage.wantStdoutContains(`"backup_id": "bk_1"`)

	all := run("fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--limit", "1", "--all")
	all.wantExitCode(0)
	all.wantStdoutContains(`"bk_2"`)
	all.wantStdoutContains(`"bk_1"`)
	all.wantStdoutContains(`"bk_pending"`)
	all.wantStdoutNotContains(`"next_before"`)

	// The delete gate is local: a wrong confirmation never reaches the backend.
	mismatchConfirm := run("fs", "delete-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_1", "--confirm-backup-id", "bk_2")
	mismatchConfirm.wantExitCode(2)
	mismatchConfirm.wantStderrContains("does not match")
	admin.mu.Lock()
	deletesAfterMismatch := admin.deletes
	admin.mu.Unlock()
	if deletesAfterMismatch != 0 {
		t.Fatalf("a mismatched confirmation reached the backend: deletes=%d", deletesAfterMismatch)
	}

	deleted := run("fs", "delete-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_1", "--confirm-backup-id", "bk_1")
	deleted.wantExitCode(0)
	deleted.wantStdoutContains(`"status": "deleted"`)

	// The backend creates the target file system; ti stores its one-time token.
	restored := run("fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2",
		"--display-name", "ti-e2e-restored", "--label", "team=ai", "--project-id", "9007199254740993", "--wait")
	restored.wantExitCode(0)
	restored.wantStdoutContains(`"restore_id": "rs_1"`)
	restored.wantStdoutContains(`"target_file_system_id": "tenant-new"`)
	restored.wantStdoutContains(`"target_credentials_stored": true`)
	restored.wantStdoutContains(`"target_display_name": "ti-e2e-restored"`)
	restored.wantStdoutContains(`"status": "ready"`)
	restored.wantStdoutContains(`"note": "If the original file system used its own AI provider, set it again. Until then, keyword search works, but semantic search may be unavailable or return incomplete results."`)
	restored.wantStdoutNotContains(`"target_fs_token"`)
	admin.mu.Lock()
	restoreBody, tenantPosts := admin.restoreBody, admin.tenantPosts
	admin.mu.Unlock()
	if !strings.Contains(restoreBody, `"project_id":9007199254740993`) || !strings.Contains(restoreBody, `"display_name":"ti-e2e-restored"`) || !strings.Contains(restoreBody, `"team":"ai"`) {
		t.Fatalf("restore body = %q", restoreBody)
	}
	if tenantPosts != 0 {
		t.Fatalf("the CLI provisioned the restore target itself: %d tenant create(s)", tenantPosts)
	}
	// The created target's owner token was stored locally: describing it needs no
	// token flag and reports local credentials.
	targetDescribe := run("fs", "describe-file-system", "--file-system-id", "tenant-new")
	targetDescribe.wantExitCode(0)
	targetDescribe.wantStdoutContains(`"has_local_token": true`)

	restores := run("fs", "list-file-system-restore-jobs", "--file-system-id", "tenant-src", "--backup-id", "bk_2")
	restores.wantExitCode(0)
	restores.wantStdoutContains(`"restore_id": "rs_1"`)
	restores.wantStdoutContains(`"target_file_system_id": "tenant-new"`)
	restoresText := run("fs", "list-file-system-restore-jobs", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--output", "text")
	restoresText.wantExitCode(0)
	restoresText.wantStdoutContains("RESTORE_ID")
	restoresText.wantStdoutContains("Shown 1 restore(s) of backup bk_2.")

	restoreDescribe := run("fs", "describe-file-system-restore-job", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--restore-id", "rs_1", "--output", "text")
	restoreDescribe.wantExitCode(0)
	restoreDescribe.wantStdoutContains("Restore ID: rs_1")
	restoreDescribe.wantStdoutContains("Target file system ID: tenant-new")
	restoreDescribe.wantStdoutContains("Status: ready")

	// An archive that is not restorable is refused before the backend is asked to
	// create anything.
	notReady := run("fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_pending", "--display-name", "ti-e2e-late")
	notReady.wantExitCode(1)
	notReady.wantStderrContains("cannot be restored")

	// Backup setting: default, set. The effective days are the whole document.
	setting := run("fs", "describe-file-system-backup-setting", "--file-system-id", "tenant-src")
	setting.wantExitCode(0)
	setting.wantStdoutContains(`"retention":`)
	setting.wantStdoutContains(`"days": 7`)

	updated := run("fs", "update-file-system-backup-setting", "--file-system-id", "tenant-src", "--retention-days", "021")
	updated.wantExitCode(0)
	updated.wantStdoutContains(`"days": 21`)
	updatedText := run("fs", "describe-file-system-backup-setting", "--file-system-id", "tenant-src", "--output", "text")
	updatedText.wantExitCode(0)
	updatedText.wantStdoutContains("Retention days: 21")
	for _, invalid := range []string{"0", "31", "031"} {
		bad := run("fs", "update-file-system-backup-setting", "--file-system-id", "tenant-src", "--retention-days", invalid)
		bad.wantExitCode(2)
		bad.wantStderrContains("--retention-days must be between 1 and 30")
	}

	// Usage errors never reach the backend.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--backup-name", "a\nb"}, "--backup-name"},
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--backup-name", strings.Repeat("备", 129)}, "--backup-name"},
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--retention-days", "031"}, "--retention-days must be between 1 and 30"},
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--retention-days", "0x1e"}, "--retention-days"},
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--retention-days", "0"}, "--retention-days must be between 1 and 30"},
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--retention-days", "31", "--dry-run"}, "--retention-days must be between 1 and 30"},
		{[]string{"fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--project-id", "18446744073709551616"}, "--project-id"},
		{[]string{"fs", "create-file-system-backup"}, "--file-system-id is required"},
		{[]string{"fs", "describe-file-system-backup", "--file-system-id", "tenant-src"}, "--backup-id is required"},
		{[]string{"fs", "delete-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2"}, "--confirm-backup-id is required"},
		{[]string{"fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--display-name", "x"}, "--display-name must be 4-64"},
		{[]string{"fs", "update-file-system-backup-setting", "--file-system-id", "tenant-src"}, "--retention-days must be between 1 and 30"},
		{[]string{"fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--before", "yesterday"}, "--before must be an RFC3339 timestamp"},
		{[]string{"fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--before", "2026-01-01T00:00:00+24:00"}, "--before must be an RFC3339 timestamp"},
		{[]string{"fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--limit", "101"}, "--limit must be between 1 and 100"},
		{[]string{"fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--limit", "0"}, "--limit must be between 1 and 100"},
	} {
		result := run(tc.args...)
		result.wantExitCode(2)
		result.wantStderrContains(tc.want)
	}

	backupPlan := run("fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--backup-name", "before upgrade", "--retention-days", "30", "--dry-run")
	backupPlan.wantExitCode(0)
	backupPlan.wantStdoutContains(`"backup_name": "before upgrade"`)
	backupPlan.wantStdoutContains(`"days": 30`)
	restorePlan := run("fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--project-id", "0", "--dry-run")
	restorePlan.wantExitCode(0)
	restorePlan.wantStdoutContains(`"project_id": 0`)
	targetArgs := []string{"fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--project-id", "9007199254740993", "--dry-run"}
	targetPlan := run(append(targetArgs, "--output", "text")...)
	targetPlan.wantExitCode(0)
	targetPlan.wantStdoutContains("9007199254740993")
	for _, query := range []string{"request.body.project_id", "(request.body.project_id)"} {
		for _, format := range []string{"json", "text"} {
			id := run(append(targetArgs, "--query", query, "--output", format)...)
			id.wantExitCode(0)
			if strings.TrimSpace(id.stdout) != "9007199254740993" {
				t.Errorf("%s query %q returned project ID %q", format, query, id.stdout)
			}
		}
	}
	body := run(append(targetArgs, "--query", "request.body")...)
	body.wantExitCode(0)
	body.wantStdoutContains(`"project_id": 9007199254740993`)
	aliased := run(append(targetArgs, "--query", `{"target?": request.body.project_id}`)...)
	aliased.wantExitCode(0)
	aliased.wantStdoutContains(`"target?": 9007199254740993`)

	// Read-only reads reject --dry-run; mutations plan without writing.
	readOnly := run("fs", "list-file-system-backups", "--file-system-id", "tenant-src", "--dry-run")
	readOnly.wantExitCode(2)
	readOnly.wantStderrContains("unknown flag: --dry-run")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"fs", "create-file-system-backup", "--file-system-id", "tenant-src", "--wait"}, "post_create_wait"},
		{[]string{"fs", "delete-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--confirm-backup-id", "bk_2"}, "delete_confirmation"},
		{[]string{"fs", "restore-file-system-backup", "--file-system-id", "tenant-src", "--backup-id", "bk_2", "--display-name", "ti-e2e-restored", "--wait"}, "target_file_system"},
		{[]string{"fs", "update-file-system-backup-setting", "--file-system-id", "tenant-src", "--retention-days", "30"}, "retention_window"},
	} {
		full := append(append([]string{}, tc.args...), "--dry-run", "--query", "checks[].name")
		plan := run(full...)
		plan.wantExitCode(0)
		plan.wantStdoutContains("config_and_credentials")
		plan.wantStdoutContains("endpoint_selection")
		plan.wantStdoutContains(tc.want)
	}
	admin.mu.Lock()
	if admin.nextBackup != 2 || admin.settingDays != 21 {
		t.Errorf("unexpected mutation after invalid inputs or dry runs: backups=%d setting=%d", admin.nextBackup, admin.settingDays)
	}
	if admin.deletes != 1 {
		t.Fatalf("dry-runs changed the delete count: %d", admin.deletes)
	}
	admin.mu.Unlock()
}

// TestFSBackupWaitPollFailureThroughBinary pins the black-box path the unit
// tests cannot see: a failed poll keeps the created archive and prints the
// inspection command, and the CLI does not queue a second backup.
func TestFSBackupWaitPollFailureThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	admin := newFakeBackupAdmin()
	admin.pollFailure = http.StatusInternalServerError
	adminServer := httptest.NewServer(admin)
	defer adminServer.Close()
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: adminServer.URL})
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=backup-public",
		"TIDB_CLOUD_PRIVATE_KEY=backup-private",
	}
	configured := runTIWithInput(t, bin, "", env, "configure", "--profile", "stage", "--non-interactive")
	configured.wantExitCode(0)
	env = append(env, "TI_REGION_CODE=")
	failed := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "create-file-system-backup",
		"--file-system-id", "tenant-src", "--wait")
	failed.wantExitCode(1)
	failed.wantStdoutContains(`"backup_id": "bk_1"`)
	failed.wantStdoutContains(`"status": "pending"`)
	failed.wantStderrContains("the job keeps running; inspect it with ti fs describe-file-system-backup --file-system-id tenant-src --backup-id bk_1")

	admin.mu.Lock()
	defer admin.mu.Unlock()
	if admin.nextBackup != 1 {
		t.Fatalf("backups created = %d, want the single accepted one", admin.nextBackup)
	}
}
