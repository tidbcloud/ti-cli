package fs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/config"
)

const drive9EventsJSON = `{"events":[{"id":44,"type":"EventGenerateFilesystemToken","created_at":"2026-11-17T10:05:00.000Z","status":"succeeded","author":"user@example.com","summary":"Filesystem token generated: ci-deploy.","resource":{"kind":"token","id":"token-1","name":"ci-deploy"},"detail":{"token_name":"ci-deploy"}},{"id":43,"type":"EventGenerateFilesystemToken","created_at":"2026-11-17T10:05:00.000Z","status":"started","summary":"Generating filesystem token: ci-deploy."}],"total":7,"next_before_id":43}`

// eventsService points one service at a fake admin endpoint whose catalog entry is
// the server itself, so the native control-plane path is exercised end to end.
func eventsService(t *testing.T, handler http.HandlerFunc) (Service, *config.Profile, *int) {
	t.Helper()
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	service := Service{Resolver: testFSRegionResolver(t, "aws-us-east-1", server.URL)}
	profile := testProfile()
	profile.HomeDir = t.TempDir()
	return service, profile, &requests
}

func TestListEventsForwardsTheFiltersAndDecodesTheLog(t *testing.T) {
	var gotQuery, gotPath, gotPublic, gotPrivate string
	service, profile, _ := eventsService(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotPublic = r.Header.Get("X-TiDBCloud-Public-Key")
		gotPrivate = r.Header.Get("X-TiDBCloud-Private-Key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(drive9EventsJSON))
	})

	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.FixedZone("+08", 8*60*60))
	end := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	result, err := service.ListEvents(context.Background(), ListEventsOptions{
		Profile:        profile,
		FileSystemID:   "tenant-1",
		Types:          []string{"EventGenerateFilesystemToken", "EventRevokeFilesystemToken"},
		Status:         "succeeded",
		Author:         "user@example.com",
		AuthorContains: "example",
		StartTime:      &start,
		EndTime:        &end,
		Limit:          2,
		BeforeID:       45,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/admin/tenants/tenant-1/events" {
		t.Fatalf("path = %q", gotPath)
	}
	for _, want := range []string{"type=EventGenerateFilesystemToken", "type=EventRevokeFilesystemToken", "status=succeeded", "author=user%40example.com", "author_contains=example", "start_time=2026-01-01T00%3A00%3A00Z", "end_time=2026-01-02T00%3A00%3A00Z", "limit=2", "before_id=45"} {
		if !strings.Contains(gotQuery, want) {
			t.Fatalf("query missing %q: %s", want, gotQuery)
		}
	}
	if gotPublic != "public" || gotPrivate != "private" {
		t.Fatalf("credential headers = %q/%q, want the profile's TiDB Cloud key pair", gotPublic, gotPrivate)
	}
	if result.FileSystemID != "tenant-1" || result.Total != 7 || result.NextBeforeID != 43 || len(result.Events) != 2 {
		t.Fatalf("result = %#v", result)
	}
	first := result.Events[0]
	if first.ID != 44 || first.Type != "EventGenerateFilesystemToken" || first.Status != "succeeded" || first.CreatedAt.IsZero() {
		t.Fatalf("event = %#v", first)
	}
	if first.Resource == nil || first.Resource.Kind != "token" || first.Resource.Name != "ci-deploy" {
		t.Fatalf("resource = %#v", first.Resource)
	}
	if len(first.Detail) == 0 {
		t.Fatal("event detail should be preserved")
	}
	if result.Events[1].Resource != nil || result.Events[1].Author != "" {
		t.Fatalf("optional fields should stay absent: %#v", result.Events[1])
	}
	human := result.Human()
	for _, want := range []string{"TIME", "TYPE", "STATUS", "AUTHOR", "SUMMARY", "2026-11-17T10:05:00Z", "Filesystem token generated: ci-deploy.", "Shown 2 of 7 events.", "--before-id 43"} {
		if !strings.Contains(human, want) {
			t.Fatalf("human output missing %q:\n%s", want, human)
		}
	}
}

func TestListEventsAllWalksTheCursor(t *testing.T) {
	var beforeIDs []string
	service, profile, _ := eventsService(t, func(w http.ResponseWriter, r *http.Request) {
		before := r.URL.Query().Get("before_id")
		beforeIDs = append(beforeIDs, before)
		w.Header().Set("Content-Type", "application/json")
		if before == "" {
			_, _ = w.Write([]byte(`{"events":[{"id":9,"type":"EventCreateFilesystem","created_at":"2026-11-17T10:00:00Z","status":"succeeded","summary":"Filesystem created: 9."}],"total":2,"next_before_id":9}`))
			return
		}
		_, _ = w.Write([]byte(`{"events":[{"id":8,"type":"EventCreateFilesystem","created_at":"2026-11-17T09:00:00Z","status":"succeeded","summary":"Filesystem created: 8."}],"total":2}`))
	})
	result, err := service.ListEvents(context.Background(), ListEventsOptions{Profile: profile, FileSystemID: "tenant-1", All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeIDs) != 2 || beforeIDs[0] != "" || beforeIDs[1] != "9" {
		t.Fatalf("before_id sequence = %v", beforeIDs)
	}
	if len(result.Events) != 2 || result.Total != 2 || result.NextBeforeID != 0 {
		t.Fatalf("result = %#v, want a drained merge without a cursor", result)
	}
}

func TestListEventsRejectsANonAdvancingCursor(t *testing.T) {
	service, profile, _ := eventsService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"events":[{"id":9,"type":"EventCreateFilesystem","created_at":"2026-11-17T10:00:00Z","status":"succeeded","summary":"x"}],"total":2,"next_before_id":9}`))
	})
	_, err := service.ListEvents(context.Background(), ListEventsOptions{Profile: profile, FileSystemID: "tenant-1", All: true})
	if apperr.CodeFor(err) != "fs.api_contract" && !strings.Contains(err.Error(), "did not advance") {
		t.Fatalf("error = %v, want the non-advancing cursor rejection", err)
	}
}

func TestListEventsRequiresAFileSystem(t *testing.T) {
	service, profile, requests := eventsService(t, func(w http.ResponseWriter, r *http.Request) {})
	_, err := service.ListEvents(context.Background(), ListEventsOptions{Profile: profile})
	if apperr.CodeFor(err) != "fs.missing_file_system_id" {
		t.Fatalf("error = %v, want the file system requirement", err)
	}
	if *requests != 0 {
		t.Fatalf("requests = %d, want no call without a file system", *requests)
	}
}

func TestListEventsEmptyLogRendersNoTable(t *testing.T) {
	service, profile, _ := eventsService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"events":[],"total":0}`))
	})
	result, err := service.ListEvents(context.Background(), ListEventsOptions{Profile: profile, FileSystemID: "tenant-1"})
	if err != nil {
		t.Fatal(err)
	}
	if human := result.Human(); !strings.Contains(human, "No events match this query") || strings.Contains(human, "TIME") {
		t.Fatalf("human output = %q", human)
	}
	encoded, err := json.Marshal(result)
	if err != nil || !strings.Contains(string(encoded), `"events":[]`) {
		t.Fatalf("encoded = %s, err = %v, want an empty array rather than null", encoded, err)
	}
}
