package fs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAdminBackupClientContracts(t *testing.T) {
	const publicKey = "backup-public"
	const privateKey = "backup-private"
	creds := TiDBCloudCredentials{PublicKey: publicKey, PrivateKey: privateKey}
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		if r.Header.Get(tidbCloudPublicKeyHeader) != publicKey || r.Header.Get(tidbCloudPrivateKeyHeader) != privateKey {
			t.Errorf("credential headers = %q/%q", r.Header.Get(tidbCloudPublicKeyHeader), r.Header.Get(tidbCloudPrivateKeyHeader))
		}
		if strings.Contains(r.Header.Get("Authorization"), "Bearer") {
			t.Errorf("admin backup calls must not send a tenant bearer token: %q", r.Header.Get("Authorization"))
		}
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
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"backup_id":"bk_1","tenant_id":"tenant-1","status":"pending","phase":"queued","created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z","row_count":0,"object_count":0,"object_bytes":0,"future":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups":
			query := r.URL.Query()
			if query.Get("limit") != "2" {
				t.Errorf("limit = %q", query.Get("limit"))
			}
			if got := query.Get("before"); got != "2026-12-01T00:00:00.123456789Z" {
				t.Errorf("before = %q", got)
			}
			_, _ = w.Write([]byte(`{"items":[{"backup_id":"bk_2","tenant_id":"tenant-1","status":"ready","created_at":"2026-11-30T00:00:00Z","updated_at":"2026-11-30T00:05:00Z","row_count":12,"object_count":1,"object_bytes":2048,"expires_at":"2026-12-31T00:00:00Z","snapshot_ts":"2026-11-30T00:00:01Z"}],"next_before":"2026-11-30T00:00:00.5Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_2":
			_, _ = w.Write([]byte(`{"backup_id":"bk_2","tenant_id":"tenant-1","status":"ready","created_at":"2026-11-30T00:00:00Z","updated_at":"2026-11-30T00:05:00Z","row_count":12,"object_count":1,"object_bytes":2048,"last_error":""}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_2":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_2/restores":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode restore body: %v", err)
				return
			}
			label, _ := body["label"].(map[string]any)
			if body["display_name"] != "restored-workspace" || label["team"] != "ai" || len(body) != 2 {
				t.Errorf("restore body = %#v", body)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"restore_id":"rs_1","backup_id":"bk_2","source_tenant_id":"tenant-1","target_tenant_id":"tenant-2","target_display_name":"restored-workspace","target_api_key":"target-owner-token","status":"pending","created_at":"2026-12-02T00:00:00Z","updated_at":"2026-12-02T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_2/restores":
			_, _ = w.Write([]byte(`{"items":[{"restore_id":"rs_1","backup_id":"bk_2","source_tenant_id":"tenant-1","target_tenant_id":"tenant-2","status":"ready","created_at":"2026-12-02T00:00:00Z","updated_at":"2026-12-02T00:10:00Z","completed_at":"2026-12-02T00:10:00Z"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backups/bk_2/restores/rs_1":
			_, _ = w.Write([]byte(`{"restore_id":"rs_1","backup_id":"bk_2","source_tenant_id":"tenant-1","target_tenant_id":"tenant-2","status":"failed","last_error":"restore target is not empty","created_at":"2026-12-02T00:00:00Z","updated_at":"2026-12-02T00:10:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants/tenant-1/backup-setting":
			_, _ = w.Write([]byte(`{"tenant_id":"tenant-1","retention":{"days":30,"source":"tenant","tenant_days":30,"default_days":7}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/admin/tenants/tenant-1/backup-setting":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode setting body: %v", err)
				return
			}
			retention, ok := body["retention"].(map[string]any)
			if len(body) != 1 || !ok || len(retention) != 1 || retention["days"] != float64(14) {
				t.Errorf("setting body = %#v", body)
			}
			_, _ = w.Write([]byte(`{"tenant_id":"tenant-1","retention":{"days":14,"source":"tenant","tenant_days":14,"default_days":7}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/admin/tenants/tenant-1/backup-setting":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := testClient(t, server.URL)
	ctx := context.Background()

	created, err := client.CreateAdminBackup(ctx, creds, "tenant-1")
	if err != nil {
		t.Fatal(err)
	}
	if created.BackupID != "bk_1" || created.Status != "pending" {
		t.Fatalf("create response = %#v", created)
	}
	before := time.Date(2026, 12, 1, 0, 0, 0, 123456789, time.UTC)
	listed, err := client.ListAdminBackups(ctx, creds, "tenant-1", ListAdminBackupsOptions{Limit: 2, Before: before})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].BackupID != "bk_2" || listed.Items[0].RowCount != 12 || listed.Items[0].ObjectBytes != 2048 {
		t.Fatalf("list response = %#v", listed)
	}
	if listed.NextBefore == nil || !listed.NextBefore.Equal(time.Date(2026, 11, 30, 0, 0, 0, 500000000, time.UTC)) {
		t.Fatalf("next_before = %v", listed.NextBefore)
	}
	if listed.Items[0].SnapshotTS == nil || listed.Items[0].ExpiresAt == nil {
		t.Fatalf("optional timestamps were dropped: %#v", listed.Items[0])
	}
	described, err := client.GetAdminBackup(ctx, creds, "tenant-1", "bk_2")
	if err != nil {
		t.Fatal(err)
	}
	if described.Status != "ready" || described.ObjectCount != 1 {
		t.Fatalf("describe response = %#v", described)
	}
	if err := client.DeleteAdminBackup(ctx, creds, "tenant-1", "bk_2"); err != nil {
		t.Fatalf("delete backup: %v", err)
	}
	restored, err := client.CreateAdminRestore(ctx, creds, "tenant-1", "bk_2", AdminRestoreCreateRequest{DisplayName: "restored-workspace", Label: map[string]string{"team": "ai"}})
	if err != nil {
		t.Fatal(err)
	}
	if restored.RestoreID != "rs_1" || restored.TargetTenantID != "tenant-2" {
		t.Fatalf("create restore response = %#v", restored)
	}
	if restored.TargetDisplayName != "restored-workspace" || restored.TargetAPIKey != "target-owner-token" {
		t.Fatalf("create restore target fields = %#v", restored)
	}
	restores, err := client.ListAdminRestores(ctx, creds, "tenant-1", "bk_2")
	if err != nil {
		t.Fatal(err)
	}
	if len(restores.Items) != 1 || restores.Items[0].Status != "ready" || restores.Items[0].CompletedAt == nil {
		t.Fatalf("list restores response = %#v", restores)
	}
	failed, err := client.GetAdminRestore(ctx, creds, "tenant-1", "bk_2", "rs_1")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != "failed" || failed.LastError != "restore target is not empty" {
		t.Fatalf("get restore response = %#v", failed)
	}
	setting, err := client.GetAdminBackupSetting(ctx, creds, "tenant-1")
	if err != nil {
		t.Fatal(err)
	}
	if setting.Retention.Days != 30 || setting.Retention.Source != "tenant" || setting.Retention.TenantDays == nil || *setting.Retention.TenantDays != 30 || setting.Retention.DefaultDays != 7 {
		t.Fatalf("setting response = %#v", setting)
	}
	updated, err := client.UpdateAdminBackupSetting(ctx, creds, "tenant-1", 14)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Retention.Days != 14 {
		t.Fatalf("updated setting = %#v", updated)
	}
	if err := client.ClearAdminBackupSetting(ctx, creds, "tenant-1"); err != nil {
		t.Fatalf("clear setting: %v", err)
	}
	wantPaths := []string{
		"POST /v1/admin/tenants/tenant-1/backups",
		"GET /v1/admin/tenants/tenant-1/backups?before=2026-12-01T00%3A00%3A00.123456789Z&limit=2",
		"GET /v1/admin/tenants/tenant-1/backups/bk_2",
		"DELETE /v1/admin/tenants/tenant-1/backups/bk_2",
		"POST /v1/admin/tenants/tenant-1/backups/bk_2/restores",
		"GET /v1/admin/tenants/tenant-1/backups/bk_2/restores",
		"GET /v1/admin/tenants/tenant-1/backups/bk_2/restores/rs_1",
		"GET /v1/admin/tenants/tenant-1/backup-setting",
		"PUT /v1/admin/tenants/tenant-1/backup-setting",
		"DELETE /v1/admin/tenants/tenant-1/backup-setting",
	}
	if len(paths) != len(wantPaths) {
		t.Fatalf("requests = %#v", paths)
	}
	for i, want := range wantPaths {
		if paths[i] != want {
			t.Fatalf("request %d = %q, want %q", i, paths[i], want)
		}
	}
}

// A caller-supplied ID is a path segment. The shared client resolves a request
// path through its decoded form, so escaping a separator would not keep it
// inside the collection; such values are refused before any request is made.
func TestAdminBackupIDsAreRejectedBeforeTheRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := testClient(t, server.URL)
	creds := TiDBCloudCredentials{PublicKey: "p", PrivateKey: "s"}
	for _, backupID := range []string{"", "  ", ".", "..", "bk_1/../2", "bk_1\\..\\2", "bk 1", "bk\n1"} {
		if err := client.DeleteAdminBackup(context.Background(), creds, "tenant-1", backupID); err == nil {
			t.Fatalf("backup ID %q was accepted", backupID)
		}
	}
	if err := client.DeleteAdminBackup(context.Background(), creds, "tenant 1", "bk_1"); err == nil {
		t.Fatal("a file system ID with a space was accepted")
	}
	if requests != 0 {
		t.Fatalf("requests = %d, want none", requests)
	}
}

func TestAdminBackupListOmitsEmptyQuery(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()

	listed, err := testClient(t, server.URL).ListAdminBackups(context.Background(), TiDBCloudCredentials{PublicKey: "p", PrivateKey: "s"}, "tenant-1", ListAdminBackupsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if query != "" {
		t.Fatalf("query = %q, want no parameters", query)
	}
	if listed.Items == nil {
		t.Fatal("items must be normalized to an empty array")
	}
}
