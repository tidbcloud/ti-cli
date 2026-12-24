package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/fs/fscred"
)

func TestHelpAndVersion(t *testing.T) {
	bin := tiBinary(t)

	missingCommand := runTI(t, bin)
	missingCommand.wantExitCode(2)
	if missingCommand.stdout != "" {
		missingCommand.fail("stdout should be empty")
	}
	missingCommand.wantStderrContains("ti [ERROR]: the following arguments are required: command")
	missingCommand.wantStderrContains("The TiDB Cloud Command Line Interface is a unified tool")
	missingCommand.wantStderrContains("usage: ti <command> [<subcommand>] [parameters]")
	missingCommand.wantStderrContains("ti <command> <subcommand> help")
	missingCommand.wantStderrNotContains("Commands:")
	if !strings.HasPrefix(missingCommand.stderr, "\nti [ERROR]:") {
		missingCommand.fail("stderr should start with a blank line followed by the error prefix")
	}

	root := runTI(t, bin, "help")
	root.wantExitCode(0)
	root.wantStdoutContains("Commands:")
	root.wantStdoutContains("db")
	root.wantStdoutNotContains("-h,")
	root.wantStdoutContains("--region <string>")

	db := runTI(t, bin, "db", "help")
	db.wantExitCode(0)
	db.wantStdoutContains("create-db-cluster")
	db.wantStdoutContains("create-db-sql-users")
	db.wantStdoutContains("format-db-connection-string")
	db.wantStdoutContains("list-export-tasks")
	db.wantStdoutContains("download-exported-data")

	subcommand := runTI(t, bin, "fs", "mount-file-system", "help")
	subcommand.wantExitCode(0)
	subcommand.wantStdoutContains("Mount a file system to a local path.")
	subcommand.wantStdoutContains("--mount-path")
	subcommand.wantStdoutNotContains("--foreground")
	subcommand.wantStdoutContains("--mount-profile")
	subcommand.wantStdoutContains("--local-root")
	subcommand.wantStdoutContains("--pack-path")
	vaultMount := runTI(t, bin, "fs-vault", "mount-vault", "help")
	vaultMount.wantExitCode(0)
	vaultMount.wantStdoutNotContains("--foreground")
	for _, args := range [][]string{
		{"fs", "mount-file-system", "--mount-path", "/tmp/ti-mount", "--foreground"},
		{"fs-vault", "mount-vault", "--mount-path", "/tmp/ti-vault", "--foreground"},
	} {
		removedForeground := runTI(t, bin, args...)
		removedForeground.wantExitCode(2)
		removedForeground.wantStderrContains("unknown flag: --foreground")
	}

	copyFile := runTI(t, bin, "fs", "copy-file", "help")
	copyFile.wantExitCode(0)
	copyFile.wantStdoutContains("--from-local")
	copyFile.wantStdoutContains("--to-remote")
	copyFile.wantStdoutContains("--from-stdin")
	copyFile.wantStdoutContains("--to-stdout")
	copyFile.wantStdoutContains("--description")

	chmodFile := runTI(t, bin, "fs", "chmod-file", "help")
	chmodFile.wantExitCode(0)
	chmodFile.wantStdoutContains("--mode")

	deleteFileSystem := runTI(t, bin, "fs", "delete-file-system", "help")
	deleteFileSystem.wantExitCode(0)
	deleteFileSystem.wantStdoutContains("--file-system-id <string> (required)")
	deleteFileSystem.wantStdoutContains("--confirm-file-system-name <string> (required)")
	deleteFileSystem.wantStdoutNotContains("--file-system-name")
	createFileSystem := runTI(t, bin, "fs", "create-file-system", "help")
	createFileSystem.wantExitCode(0)
	createFileSystem.wantStdoutContains("[--display-name <string>]")
	createFileSystem.wantStdoutContains("[--label <string>]")
	listFileSystems := runTI(t, bin, "fs", "list-file-systems", "help")
	listFileSystems.wantExitCode(0)
	listFileSystems.wantStdoutContains("[--display-name <string>]")
	listFileSystems.wantStdoutContains("[--label <string>]")
	updateEmbedding := runTI(t, bin, "fs", "update-file-system-embedding-configuration", "help")
	updateEmbedding.wantExitCode(0)
	updateEmbedding.wantStdoutContains("--enabled <boolean> (required)")
	updateEmbedding.wantStdoutContains("--file-system-id <string> (required)")
	updateEmbedding.wantStdoutNotContains("--fs-token")
	updateExtract := runTI(t, bin, "fs", "update-file-system-extract-configuration", "help")
	updateExtract.wantExitCode(0)
	updateExtract.wantStdoutContains("[--enabled <boolean>]")
	updateExtract.wantStdoutContains("--media-type <string> (required)")
	updateExtract.wantStdoutNotContains("--provider-api-key")

	createDBCluster := runTI(t, bin, "db", "create-db-cluster", "help")
	createDBCluster.wantExitCode(0)
	createDBCluster.wantStdoutContains("--db-cluster-name <string> (required)")
	createDBCluster.wantStdoutContains("--db-cluster-type <string> (required)")
	createDBCluster.wantStdoutNotContains("[--db-cluster-type <string>]")
	createDBCluster.wantStdoutNotContains("--project-id")
	listExports := runTI(t, bin, "db", "list-export-tasks", "help")
	listExports.wantExitCode(0)
	listExports.wantStdoutContains("--db-cluster-id <string> (required)")
	listExports.wantStdoutContains("[--page-size <int32>]")
	listExports.wantStdoutContains("[--page-token <string>]")
	listExports.wantStdoutContains("[--order-by <string>]")
	listExports.wantStdoutNotContains("[--dry-run]")
	listExports.wantStdoutNotContains("-c,")
	downloadExport := runTI(t, bin, "db", "download-exported-data", "help")
	downloadExport.wantExitCode(0)
	downloadExport.wantStdoutContains("--db-cluster-id <string> (required)")
	downloadExport.wantStdoutContains("--export-id <string> (required)")
	downloadExport.wantStdoutContains("[--output-path <string>]")
	downloadExport.wantStdoutContains("[--concurrency <int32>]")
	downloadExport.wantStdoutContains("[--dry-run]")
	downloadExport.wantStdoutNotContains("-c,")
	downloadExport.wantStdoutNotContains("-e,")
	removedProjectFlag := runTI(t, bin, "db", "create-db-cluster", "--db-cluster-type", "starter", "--db-cluster-name", "demo", "--project-id", "project-1", "--dry-run")
	removedProjectFlag.wantExitCode(2)
	removedProjectFlag.wantStderrContains("unknown flag: --project-id")
	removedOrganization := runTI(t, bin, "organization", "list-projects")
	removedOrganization.wantExitCode(2)
	removedOrganization.wantStderrContains(`unknown command "organization"`)

	configure := runTI(t, bin, "configure", "help")
	configure.wantExitCode(0)
	configure.wantStdoutContains("--region-code <string>")

	packFileSystem := runTI(t, bin, "fs", "pack-file-system", "help")
	packFileSystem.wantExitCode(0)
	packFileSystem.wantStdoutContains("--archive-path")
	packFileSystem.wantStdoutContains("--mount-profile")
	packFileSystem.wantStdoutContains("--path")

	gitClone := runTI(t, bin, "fs-git", "clone-git-workspace", "help")
	gitClone.wantExitCode(0)
	gitClone.wantStdoutContains("--repo-url")
	gitClone.wantStdoutContains("--target-path")
	gitClone.wantStdoutContains("--hydrate")

	version := runTI(t, bin, "fs", "mount-file-system", "--version")
	version.wantExitCode(0)
	version.wantStdoutContains("ti ")
}

func TestFSUnixAliasHelp(t *testing.T) {
	bin := tiBinary(t)

	tests := []struct {
		alias     string
		canonical string
		flag      string
	}{
		{alias: "cp", canonical: "copy-file", flag: "--from-local"},
		{alias: "cat", canonical: "read-file", flag: "--path"},
		{alias: "ls", canonical: "list-files", flag: "--path"},
		{alias: "stat", canonical: "describe-file", flag: "--path"},
		{alias: "mv", canonical: "move-file", flag: "--from-remote"},
		{alias: "rm", canonical: "delete-file", flag: "--recursive"},
		{alias: "mkdir", canonical: "create-directory", flag: "--mode"},
		{alias: "chmod", canonical: "chmod-file", flag: "--mode"},
		{alias: "symlink", canonical: "create-symlink", flag: "--link-path"},
		{alias: "hardlink", canonical: "create-hardlink", flag: "--source-path"},
		{alias: "grep", canonical: "search-file-content", flag: "--pattern"},
		{alias: "find", canonical: "find-files", flag: "--file-name-pattern"},
		{alias: "mount", canonical: "mount-file-system", flag: "--mount-path"},
		{alias: "drain", canonical: "drain-file-system", flag: "--timeout"},
		{alias: "umount", canonical: "unmount-file-system", flag: "--ignore-absent"},
	}

	for _, tt := range tests {
		t.Run(tt.alias, func(t *testing.T) {
			result := runTI(t, bin, "fs", tt.alias, "help")
			result.wantExitCode(0)
			result.wantStdoutContains("ti fs " + tt.canonical)
			result.wantStdoutContains("Aliases:")
			result.wantStdoutContains("  " + tt.alias)
			result.wantStdoutContains(tt.flag)
		})
	}
}

func TestErrorsAreRenderedAtCLIBoundary(t *testing.T) {
	bin := tiBinary(t)

	shortFlag := runTI(t, bin, "-h")
	shortFlag.wantExitCode(2)
	shortFlag.wantStderrContains("ti [ERROR]: short flags are not supported")

	unknown := runTI(t, bin, "db", "missing-command")
	unknown.wantExitCode(2)
	unknown.wantStderrContains(`ti [ERROR]: unknown command "missing-command" for "ti db"`)

	missingDeleteConfirmation := runTI(t, bin, "fs", "delete-file-system", "--file-system-id", "tenant-workspace")
	missingDeleteConfirmation.wantExitCode(2)
	missingDeleteConfirmation.wantStderrContains("--confirm-file-system-name is required")

	releaseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		artifact := artifactNameForRuntime(t)
		fmt.Fprintf(w, `{
			"tag_name": "v99.0.0",
			"html_url": "https://github.com/tidbcloud/ti-cli/releases/tag/v99.0.0",
			"assets": [
				{
					"name": %q,
					"browser_download_url": "https://github.com/tidbcloud/ti-cli/releases/download/v99.0.0/%s"
				}
			]
		}`, artifact, artifact)
	}))
	defer releaseServer.Close()

	checkUpdate := runTIWithInput(t, bin, "", []string{"TI_ALLOW_TEST_ENDPOINTS=1", "TI_RELEASE_API_BASE_URL=" + releaseServer.URL}, "update", "--check", "--query", "latest_version")
	checkUpdate.wantExitCode(0)
	checkUpdate.wantStdoutContains(`"99.0.0"`)

	update := runTI(t, bin, "update", "--dry-run")
	update.wantExitCode(1)
	update.wantStderrContains("ti [ERROR]: ti install source")

	directUpdate := runTI(t, bin, "update")
	directUpdate.wantExitCode(1)
	directUpdate.wantStderrContains("ti [ERROR]: ti install source")
	directUpdate.wantStderrNotContains("requires --yes")

	invalidQuery := runTIWithInput(t, bin, "", tiConfigEnv(), append(createClusterDryRunArgs(), "--query", "command[")...)
	invalidQuery.wantExitCode(2)
	invalidQuery.wantStderrContains("ti [ERROR]: invalid --query expression")
}

func TestMissingTiDBCloudCredentialsLinkToAPIKeysPage(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	writeE2EFile(t, filepath.Join(home, ".ti", "config"), "[default]\nregion_code = 'aws-us-east-1'\n", 0o600)
	env := []string{
		"HOME=" + home,
		"TIDB_CLOUD_PUBLIC_KEY=",
		"TIDB_CLOUD_PRIVATE_KEY=",
		"TDC_PUBLIC_KEY=",
		"TDC_PRIVATE_KEY=",
	}

	commands := [][]string{
		{"fs", "create-file-system", "--display-name", "agent-workspace", "--wait"},
		{"db", "create-db-cluster", "--db-cluster-type", "starter", "--db-cluster-name", "agent-database", "--wait"},
	}
	for _, args := range commands {
		result := runTIWithInput(t, bin, "", env, args...)
		result.wantExitCode(3)
		result.wantStderrContains("authentication required: missing tidb_cloud_public_key and tidb_cloud_private_key")
		result.wantStderrContains("Run `ti configure` or set TIDB_CLOUD_PUBLIC_KEY and TIDB_CLOUD_PRIVATE_KEY")
		result.wantStderrContains("https://tidbcloud.com/org-settings/api-keys")
		if result.stdout != "" {
			result.fail("stdout should be empty")
		}
	}
}

func TestHomeMigrationThroughRealBinary(t *testing.T) {
	bin := tiBinary(t)

	t.Run("lazy migration", func(t *testing.T) {
		home := t.TempDir()
		legacy := filepath.Join(home, ".tdc")
		writeE2EFile(t, filepath.Join(legacy, "config"), "[default]\nregion_code = 'aws-us-east-1'\n", 0o644)
		writeE2EFile(t, filepath.Join(legacy, "credentials"), "[default]\ntdc_public_key = 'public'\ntdc_private_key = 'private'\n", 0o600)
		writeE2EFile(t, filepath.Join(legacy, "logs", "tdc.jsonl"), "not migrated\n", 0o600)

		result := runTIWithInput(t, bin, "", []string{"HOME=" + home}, "help")
		result.wantExitCode(0)
		result.wantStdoutContains("The TiDB Cloud Command Line Interface")

		credentials, err := os.ReadFile(filepath.Join(home, ".ti", "credentials"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(credentials), "tidb_cloud_public_key") || strings.Contains(string(credentials), "tdc_public_key") {
			t.Fatalf("migrated credentials are not canonical:\n%s", credentials)
		}
		if _, err := os.Stat(filepath.Join(home, ".tdc", "credentials")); err != nil {
			t.Fatalf("legacy credentials changed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(home, ".ti", "logs")); !os.IsNotExist(err) {
			t.Fatalf("runtime logs were migrated: %v", err)
		}
	})

	t.Run("both homes conflict", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, ".tdc"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(home, ".ti"), 0o700); err != nil {
			t.Fatal(err)
		}
		result := runTIWithInput(t, bin, "", []string{"HOME=" + home}, "help")
		result.wantExitCode(2)
		result.wantStderrContains("both " + filepath.Join(home, ".tdc") + " and " + filepath.Join(home, ".ti") + " exist")
	})

	t.Run("update bypasses migration", func(t *testing.T) {
		home := t.TempDir()
		for _, name := range []string{".tdc", ".ti"} {
			if err := os.Mkdir(filepath.Join(home, name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		result := runTIWithInput(t, bin, "", []string{"HOME=" + home}, "update", "help")
		result.wantExitCode(0)
		result.wantStdoutContains("Update this tool.")
	})
}

func TestLegacyEnvironmentCompatibilityDoesNotPolluteOutput(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	result := runTIWithInput(t, bin, "", []string{
		"HOME=" + home,
		"TDC_PROFILE=legacy",
		"TDC_REGION_CODE=aws-us-east-1",
	}, "help")
	result.wantExitCode(0)
	result.wantStderrNotContains("deprecated")
	result.wantStdoutNotContains("deprecated")
	if _, err := os.Stat(filepath.Join(home, ".ti")); !os.IsNotExist(err) {
		t.Fatalf("help in a fresh home unexpectedly created state: %v", err)
	}

	conflictHome := t.TempDir()
	conflict := runTIWithInput(t, bin, "", []string{
		"HOME=" + conflictHome,
		"TI_REGION_CODE=aws-us-east-1",
		"TDC_REGION_CODE=aws-us-west-2",
	}, "help")
	conflict.wantExitCode(2)
	conflict.wantStderrContains("environment variables TI_REGION_CODE and TDC_REGION_CODE contain different values")
	if _, err := os.Stat(filepath.Join(conflictHome, ".ti")); !os.IsNotExist(err) {
		t.Fatalf("environment conflict mutated state: %v", err)
	}
}

func TestTelemetryUsesFakeIngestionServer(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	requests := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/telemetry/batch" {
			t.Errorf("unexpected telemetry request %s %s", request.Method, request.URL.Path)
		}
		body, _ := io.ReadAll(request.Body)
		requests <- body
		writer.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	secretName := "must-not-appear-in-telemetry"
	result := runTIWithInput(t, bin, "", []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_TELEMETRY_ENDPOINT=" + server.URL + "/v1/telemetry/batch",
		"TI_TELEMETRY=on",
		"TI_TELEMETRY_TAG=e2b-preview",
		`TI_TELEMETRY_EXTRA={"campaign":"launch","runtime":"e2b"}`,
		"TI_LOGGING=off",
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=must-not-appear-public-key",
		"TIDB_CLOUD_PRIVATE_KEY=must-not-appear-private-key",
	}, "db", "create-db-cluster", "--db-cluster-type", "starter", "--db-cluster-name", secretName, "--dry-run")
	result.wantExitCode(0)
	result.wantStdoutContains(`"dry_run": true`)

	var body []byte
	select {
	case body = <-requests:
	case <-time.After(2 * time.Second):
		t.Fatal("ti did not send telemetry to the fake ingestion server")
	}
	for _, prohibited := range []string{secretName, "must-not-appear-public-key", "must-not-appear-private-key"} {
		if strings.Contains(string(body), prohibited) {
			t.Fatalf("telemetry payload leaked %q: %s", prohibited, body)
		}
	}
	if !strings.Contains(string(body), `"schema_version":2`) ||
		!strings.Contains(string(body), `"command_path":"ti db create-db-cluster"`) ||
		!strings.Contains(string(body), `"db-cluster-name"`) ||
		!strings.Contains(string(body), `"db-cluster-type"`) ||
		!strings.Contains(string(body), `"tag":"e2b-preview"`) ||
		!strings.Contains(string(body), `"extra":{"campaign":"launch","runtime":"e2b"}`) {
		t.Fatalf("unexpected telemetry payload: %s", body)
	}
	idPath := filepath.Join(home, ".ti", ".telemetry-installation-id")
	id, err := os.ReadFile(idPath)
	if err != nil {
		t.Fatalf("read telemetry installation ID: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(id)), "ti_") {
		t.Fatalf("unexpected telemetry installation ID %q", id)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(idPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("telemetry installation ID mode = %o, want 0600", info.Mode().Perm())
		}
	}
}

func TestOutputQueryAndDryRun(t *testing.T) {
	bin := tiBinary(t)
	env := tiConfigEnv()

	dryRun := runTIWithInput(t, bin, "", env, createClusterDryRunArgs()...)
	dryRun.wantExitCode(0)
	dryRun.wantStdoutContains(`"dry_run": true`)
	dryRun.wantStdoutContains(`"would_send_request": true`)
	dryRun.wantStdoutContains(`"post_create_wait"`)

	regionOverride := runTIWithInput(t, bin, "", []string{
		"TIDB_CLOUD_PUBLIC_KEY=e2e-public",
		"TIDB_CLOUD_PRIVATE_KEY=e2e-private",
	}, append([]string{"--region", "aws-ap-southeast-1"}, createClusterDryRunArgs()...)...)
	regionOverride.wantExitCode(0)
	regionOverride.wantStdoutContains("aws ap-southeast-1")

	text := runTIWithInput(t, bin, "", env, append(createClusterDryRunArgs(), "--output", "text")...)
	text.wantExitCode(0)
	text.wantStdoutContains("Dry run: ti db create-db-cluster")

	query := runTIWithInput(t, bin, "", env, append(createClusterDryRunArgs(), "--query", "command")...)
	query.wantExitCode(0)
	query.wantStdoutContains(`"ti db create-db-cluster"`)

	readOnlyDryRun := runTI(t, bin, "db", "list-db-clusters", "--dry-run")
	readOnlyDryRun.wantExitCode(2)
	readOnlyDryRun.wantStderrContains("ti [ERROR]: invalid flag for ti db list-db-clusters: unknown flag: --dry-run")
}

func TestStarterOnlyDBGuardrailsThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	mutations := 0
	var listFilters []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta1/clusters":
			listFilters = append(listFilters, r.URL.Query().Get("filter"))
			_, _ = w.Write([]byte(`{
				"clusters":[
					{"clusterId":"starter-east","displayName":"starter-east","servicePlan":"Starter","region":{"name":"regions/aws-us-east-1"}},
					{"clusterId":"starter-west","displayName":"starter-west","servicePlan":"Starter","region":{"regionId":"us-west-2","cloudProvider":"aws"}},
					{"clusterId":"starter-ali","displayName":"starter-ali","servicePlan":"Starter","region":{"regionId":"ap-southeast-1","cloudProvider":"alicloud"}},
					{"clusterId":"starter-unknown","displayName":"starter-unknown","servicePlan":"Starter"},
					{"clusterId":"essential-1","displayName":"essential","servicePlan":"Essential","region":{"name":"regions/aws-us-east-1"}}
				],
				"nextPageToken":"token-2",
				"totalSize":5
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta1/clusters/essential-1":
			_, _ = w.Write([]byte(`{"clusterId":"essential-1","displayName":"essential","servicePlan":"Essential"}`))
		default:
			mutations++
			t.Errorf("unexpected request after Starter guard: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	writeE2EFile(t, filepath.Join(home, ".ti", "config"), "[default]\nregion_code = 'aws-us-east-1'\nproject_id = 'project-1'\n", 0o600)
	writeE2EFile(t, filepath.Join(home, ".ti", "credentials"), "[default]\ntidb_cloud_public_key = 'public'\ntidb_cloud_private_key = 'private'\n", 0o600)
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_STARTER_BASE_URL=" + server.URL,
		"TI_LOGGING=on",
	}

	list := runTIWithInput(t, bin, "", env, "db", "list-db-clusters", "--db-cluster-type", "starter", "--page-size", "1")
	list.wantExitCode(0)
	list.wantStdoutContains(`"id": "starter-east"`)
	list.wantStdoutContains(`"next_page_token"`)
	list.wantStdoutNotContains("starter-west")
	list.wantStdoutNotContains("starter-ali")
	list.wantStdoutNotContains("starter-unknown")
	list.wantStdoutNotContains("essential-1")
	list.wantStdoutNotContains("total_size")

	westList := runTIWithInput(t, bin, "", env, "--region", "aws-us-west-2", "db", "list-db-clusters", "--db-cluster-type", "starter", "--page-size", "1")
	westList.wantExitCode(0)
	westList.wantStdoutContains(`"id": "starter-west"`)
	westList.wantStdoutNotContains("starter-east")
	westList.wantStdoutNotContains("starter-ali")
	westList.wantStdoutNotContains("starter-unknown")

	wantFilters := []string{
		`region.provider="aws" AND region.name="regions/aws-us-east-1"`,
		`region.provider="aws" AND region.name="regions/aws-us-west-2"`,
	}
	if !reflect.DeepEqual(listFilters, wantFilters) {
		t.Fatalf("list filters = %#v, want %#v", listFilters, wantFilters)
	}

	describe := runTIWithInput(t, bin, "", env, "db", "describe-db-cluster", "--db-cluster-id", "essential-1")
	describe.wantExitCode(2)
	describe.wantStderrContains(`cluster "essential-1" uses database cluster type "essential"`)

	update := runTIWithInput(t, bin, "", env, "db", "update-db-cluster", "--db-cluster-id", "essential-1", "--db-cluster-name", "renamed")
	update.wantExitCode(2)
	update.wantStderrContains(`database cluster type "essential", which is not supported`)
	if mutations != 0 {
		t.Fatalf("non-Starter commands sent %d mutation requests", mutations)
	}

	logData, err := os.ReadFile(filepath.Join(home, ".ti", "logs", "ti.jsonl"))
	if err != nil {
		t.Fatalf("read operation log: %v", err)
	}
	if !strings.Contains(string(logData), `"error_code":"db.cluster_type_not_supported"`) {
		t.Fatalf("operation log does not contain stable guard error code:\n%s", logData)
	}
}

func TestCreateDBClusterUsesServerDefaultProjectThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	created := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta1/clusters" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode create request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if _, ok := body["labels"]; ok {
			t.Errorf("create request with no configured project must omit labels: %#v", body)
			http.Error(w, "unexpected labels", http.StatusBadRequest)
			return
		}
		created = true
		_, _ = w.Write([]byte(`{"clusterId":"starter-1","displayName":"server-default-project","servicePlan":"Starter","state":"CREATING","labels":{"tidb.cloud/project":"server-selected","custom":"preserved"}}`))
	}))
	defer server.Close()

	writeE2EFile(t, filepath.Join(home, ".ti", "config"), "[default]\nregion_code = 'aws-us-east-1'\nproject_id = 'legacy-must-not-be-sent'\n", 0o600)
	writeE2EFile(t, filepath.Join(home, ".ti", "credentials"), "[default]\ntidb_cloud_public_key = 'public'\ntidb_cloud_private_key = 'private'\n", 0o600)
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_STARTER_BASE_URL=" + server.URL,
	}

	result := runTIWithInput(t, bin, "", env, "db", "create-db-cluster", "--db-cluster-type", "starter", "--db-cluster-name", "server-default-project")
	result.wantExitCode(0)
	result.wantStdoutContains(`"id": "starter-1"`)
	result.wantStdoutContains(`"tidb.cloud/project": "server-selected"`)
	result.wantStdoutContains(`"custom": "preserved"`)
	if !created {
		t.Fatal("create request was not sent")
	}
}

func TestListExportTasksThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta1/clusters/cluster-1":
			_, _ = w.Write([]byte(`{"clusterId":"cluster-1","displayName":"demo","servicePlan":"Starter","state":"ACTIVE"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta1/clusters/cluster-1/exports":
			if r.URL.Query().Get("pageSize") != "1" {
				t.Errorf("pageSize = %q", r.URL.Query().Get("pageSize"))
			}
			_, _ = w.Write([]byte(`{"exports":[{"exportId":"export-1","displayName":"nightly","state":"SUCCEEDED","clusterId":"cluster-1","target":{"type":"LOCAL"},"exportOptions":{"fileType":"CSV"}}],"nextPageToken":"token-2"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()

	writeE2EFile(t, filepath.Join(home, ".ti", "config"), "[default]\nregion_code = 'aws-us-east-1'\n", 0o600)
	writeE2EFile(t, filepath.Join(home, ".ti", "credentials"), "[default]\ntidb_cloud_public_key = 'public'\ntidb_cloud_private_key = 'private'\n", 0o600)
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_STARTER_BASE_URL=" + server.URL,
	}

	result := runTIWithInput(t, bin, "", env, "db", "list-export-tasks", "--db-cluster-id", "cluster-1", "--page-size", "1")
	result.wantExitCode(0)
	result.wantStdoutContains(`"export_tasks"`)
	result.wantStdoutContains(`"id": "export-1"`)
	result.wantStdoutContains(`"next_page_token": "token-2"`)
	result.wantStdoutNotContains("accessKey")

	query := runTIWithInput(t, bin, "", env, "db", "list-export-tasks", "--db-cluster-id", "cluster-1", "--page-size", "1", "--query", "export_tasks[].id")
	query.wantExitCode(0)
	query.wantStdoutContains("export-1")

	text := runTIWithInput(t, bin, "", env, "db", "list-export-tasks", "--db-cluster-id", "cluster-1", "--page-size", "1", "--output", "text")
	text.wantExitCode(0)
	text.wantStdoutContains("nightly")

	rejected := runTIWithInput(t, bin, "", env, "db", "list-export-tasks", "--db-cluster-id", "cluster-1", "--dry-run")
	rejected.wantExitCode(2)
	rejected.wantStderrContains("unknown flag: --dry-run")
}

func TestDownloadExportedDataThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	var posts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta1/clusters/cluster-1":
			_, _ = w.Write([]byte(`{"clusterId":"cluster-1","displayName":"demo","servicePlan":"Starter","state":"ACTIVE"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta1/clusters/cluster-1/exports/export-1/files":
			_, _ = w.Write([]byte(`{"files":[{"name":"DUMP/hello.csv","size":5}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta1/clusters/cluster-1/exports/export-1/files:download":
			posts++
			_, _ = fmt.Fprintf(w, `{"files":[{"name":"DUMP/hello.csv","size":5,"url":%q}]}`, "http://"+r.Host+"/payload/hello.csv")
		case r.Method == http.MethodGet && r.URL.Path == "/payload/hello.csv":
			_, _ = w.Write([]byte("hello"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()

	writeE2EFile(t, filepath.Join(home, ".ti", "config"), "[default]\nregion_code = 'aws-us-east-1'\n", 0o600)
	writeE2EFile(t, filepath.Join(home, ".ti", "credentials"), "[default]\ntidb_cloud_public_key = 'public'\ntidb_cloud_private_key = 'private'\n", 0o600)
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_STARTER_BASE_URL=" + server.URL,
	}
	out := filepath.Join(home, "export-out")

	dryRun := runTIWithInput(t, bin, "", env, "db", "download-exported-data", "--db-cluster-id", "cluster-1", "--export-id", "export-1", "--output-path", out, "--dry-run")
	dryRun.wantExitCode(0)
	dryRun.wantStdoutContains(`"dry_run": true`)
	dryRun.wantStdoutContains("files:download")
	if posts != 0 {
		t.Fatalf("dry-run requested download URLs %d times", posts)
	}

	result := runTIWithInput(t, bin, "", env, "db", "download-exported-data", "--db-cluster-id", "cluster-1", "--export-id", "export-1", "--output-path", out)
	result.wantExitCode(0)
	result.wantStdoutContains(`"succeeded": 1`)
	result.wantStdoutNotContains("http://")
	got, err := os.ReadFile(filepath.Join(out, "DUMP", "hello.csv"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("downloaded file = %q, %v", got, err)
	}
}

func tiConfigEnv() []string {
	return []string{
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=e2e-public",
		"TIDB_CLOUD_PRIVATE_KEY=e2e-private",
	}
}

func createClusterDryRunArgs() []string {
	return []string{
		"db", "create-db-cluster",
		"--db-cluster-type", "starter",
		"--db-cluster-name", "demo-cluster",
		"--wait",
		"--dry-run",
	}
}

func artifactNameForRuntime(t *testing.T) string {
	t.Helper()
	switch runtime.GOOS {
	case "darwin", "linux":
		if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
			t.Skipf("unsupported release target %s/%s", runtime.GOOS, runtime.GOARCH)
		}
		return fmt.Sprintf("ti_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	case "windows":
		if runtime.GOARCH != "amd64" {
			t.Skipf("unsupported release target %s/%s", runtime.GOOS, runtime.GOARCH)
		}
		return "ti_windows_amd64.zip"
	default:
		t.Skipf("unsupported release target %s/%s", runtime.GOOS, runtime.GOARCH)
		return ""
	}
}

func TestConfigureWritesLocalProfile(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	env := []string{"HOME=" + home}

	result := runTIWithInput(t, bin, "aws-us-east-1\npublic-key\nprivate-key\n", env, "configure", "--profile", "stage")
	result.wantExitCode(0)
	result.wantStdoutNotContains("project")
	result.wantStdoutNotContains("private-key")

	configBytes, err := os.ReadFile(filepath.Join(home, ".ti", "config"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	credentialsPath := filepath.Join(home, ".ti", "credentials")
	credentialsBytes, err := os.ReadFile(credentialsPath)
	if err != nil {
		t.Fatalf("read credentials: %v", err)
	}

	if !strings.Contains(string(configBytes), `[stage]`) ||
		strings.Contains(string(configBytes), `cloud_provider`) ||
		!strings.Contains(string(configBytes), `region_code = 'aws-us-east-1'`) ||
		strings.Contains(string(configBytes), `project_id`) {
		t.Fatalf("config did not contain expected stage profile:\n%s", string(configBytes))
	}
	if !strings.Contains(string(credentialsBytes), `tidb_cloud_public_key = 'public-key'`) ||
		!strings.Contains(string(credentialsBytes), `tidb_cloud_private_key = 'private-key'`) {
		t.Fatalf("credentials did not contain expected keys:\n%s", string(credentialsBytes))
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(credentialsPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("credentials mode: want 0600, got %o", info.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".ti", ".preferences")); !os.IsNotExist(err) {
		t.Fatalf("configure created global settings: %v", err)
	}
}

func TestConfigureNonInteractiveFromEnvironment(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()

	env := []string{
		"HOME=" + home,
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=ci-public",
		"TIDB_CLOUD_PRIVATE_KEY=ci-private",
	}
	result := runTIWithInput(t, bin, "", env, "configure", "--profile", "ci", "--non-interactive")
	result.wantExitCode(0)
	result.wantStdoutNotContains("project")
	result.wantStdoutNotContains("ci-private")

	configBytes, err := os.ReadFile(filepath.Join(home, ".ti", "config"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	credentialsBytes, err := os.ReadFile(filepath.Join(home, ".ti", "credentials"))
	if err != nil {
		t.Fatalf("read credentials: %v", err)
	}
	if !strings.Contains(string(configBytes), `[ci]`) ||
		!strings.Contains(string(configBytes), `region_code = 'aws-us-east-1'`) ||
		strings.Contains(string(configBytes), `project_id`) ||
		strings.Contains(string(configBytes), `cloud_provider`) {
		t.Fatalf("config did not contain expected ci profile:\n%s", string(configBytes))
	}
	if !strings.Contains(string(credentialsBytes), `tidb_cloud_public_key = 'ci-public'`) ||
		!strings.Contains(string(credentialsBytes), `tidb_cloud_private_key = 'ci-private'`) {
		t.Fatalf("credentials did not contain expected ci keys:\n%s", string(credentialsBytes))
	}
}

func TestFSRemoteInventoryAndIDCredentialSelectionAcrossCommandFamilies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake companion build path is covered by unit tests on Windows")
	}
	bin := tiBinary(t)
	home := t.TempDir()
	companion := filepath.Join(t.TempDir(), "ti-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	build.Dir = "."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake Drive9 companion: %v\n%s", err, output)
	}
	recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
	eastControl := newFakeFSTenantControlPlane(t, "aws-us-east-1", "tenant-aws-us-east-1")
	defer eastControl.close()
	westControl := newFakeFSTenantControlPlane(t, "aws-us-west-2", "tenant-aws-us-west-2")
	defer westControl.close()
	regionsServer := newFakeFSRegions(t,
		fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: eastControl.URL()},
		fakeFSRegion{RegionCode: "aws-us-west-2", CloudProvider: "aws", ServiceAddress: westControl.URL()},
	)
	baseEnv := []string{
		"HOME=" + home,
		"TI_DRIVE9_BIN=" + companion,
		"TI_TEST_FAKE_MOUNT_READY=1",
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
	}
	configured := runTIWithInput(t, bin, "", append(baseEnv,
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=e2e-public",
		"TIDB_CLOUD_PRIVATE_KEY=e2e-private",
	), "configure", "--profile", "stage", "--non-interactive")
	configured.wantExitCode(0)
	invalidDisplayName := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "create-file-system", "--display-name", "bad name")
	invalidDisplayName.wantExitCode(2)
	invalidDisplayName.wantStderrContains("--display-name must be 4-64 characters")
	duplicateLabel := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "create-file-system", "--label", "team=ai", "--label", "team=data")
	duplicateLabel.wantExitCode(2)
	duplicateLabel.wantStderrContains("duplicate label key")
	multipleListLabels := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-file-systems", "--label", "team=ai", "--label", "environment=test")
	multipleListLabels.wantExitCode(2)
	multipleListLabels.wantStderrContains("--label can be provided at most once")
	missingWithZeroResources := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-files", "--path", "/")
	missingWithZeroResources.wantExitCode(2)
	missingWithZeroResources.wantStderrContains("file system ID is required")

	createWorkspace := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "create-file-system",
		"--display-name", "agent-workspace", "--label", "environment=production", "--label", "team=ai", "--wait")
	createWorkspace.wantExitCode(0)
	createWorkspace.wantStdoutContains(`"status": "ready"`)
	createWorkspace.wantStdoutContains(`"credentials_stored": true`)
	createWorkspace.wantStdoutContains(`"file_system_id": "tenant-aws-us-east-1"`)
	createWorkspace.wantStdoutContains(`"display_name": "agent-workspace"`)
	createWorkspace.wantStdoutContains(`"environment": "production"`)
	createWorkspace.wantStdoutContains(`"team": "ai"`)
	missingWithOneResource := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-files", "--path", "/")
	missingWithOneResource.wantExitCode(2)
	missingWithOneResource.wantStderrContains("file system ID is required")
	createScratch := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "create-file-system", "--wait")
	createScratch.wantExitCode(0)
	createScratch.wantStdoutContains(`"status": "ready"`)
	createScratch.wantStdoutContains(`"credentials_stored": true`)
	createScratch.wantStdoutContains(`"display_name": "tenant-aws-us-west-2"`)
	createScratch.wantStdoutContains(`"labels": {}`)

	list := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-file-systems")
	list.wantExitCode(0)
	list.wantStdoutContains(`"file_system_id": "tenant-aws-us-east-1"`)
	list.wantStdoutNotContains(`"file_system_id": "tenant-aws-us-west-2"`)
	list.wantStdoutContains(`"has_local_token": true`)
	list.wantStdoutContains(`"display_name": "agent-workspace"`)
	list.wantStdoutContains(`"labels": {`)
	list.wantStdoutNotContains("drive9_")
	list.wantStdoutNotContains("default_file_system_name")
	list.wantStdoutNotContains("is_default")
	textList := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-file-systems", "--output", "text")
	textList.wantExitCode(0)
	textList.wantStdoutContains("FILE_SYSTEM_ID")
	textList.wantStdoutContains("DISPLAY_NAME")
	textList.wantStdoutContains("agent-workspace")
	textList.wantStdoutContains("tenant-aws-us-east-1")
	textList.wantStdoutNotContains(`"file_system_id"`)
	filteredList := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-file-systems",
		"--display-name", "agent", "--label", "environment=production")
	filteredList.wantExitCode(0)
	filteredList.wantStdoutContains(`"file_system_id": "tenant-aws-us-east-1"`)
	filteredList.wantStdoutNotContains(`"file_system_id": "tenant-aws-us-west-2"`)
	queriedList := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-file-systems",
		"--label", "team=ai", "--query", "file_systems[0].display_name")
	queriedList.wantExitCode(0)
	queriedList.wantStdoutContains(`"agent-workspace"`)
	dryRunCreate := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "create-file-system",
		"--display-name", "dry-run-workspace", "--label", "environment=test", "--wait", "--dry-run")
	dryRunCreate.wantExitCode(0)
	dryRunCreate.wantStdoutContains(`"path": "/v1/admin/tenants"`)
	dryRunCreate.wantStdoutContains(`"display_name": "dry-run-workspace"`)
	dryRunCreate.wantStdoutContains(`"environment": "test"`)
	dryRunCreate.wantStdoutNotContains("e2e-public")
	dryRunCreate.wantStdoutNotContains("e2e-private")
	westList := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "list-file-systems")
	westList.wantExitCode(0)
	westList.wantStdoutContains(`"file_system_id": "tenant-aws-us-west-2"`)
	westList.wantStdoutNotContains(`"file_system_id": "tenant-aws-us-east-1"`)
	describe := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-file-system", "--file-system-id", "tenant-aws-us-west-2")
	describe.wantExitCode(0)
	describe.wantStdoutContains(`"file_system_id": "tenant-aws-us-west-2"`)
	describe.wantStdoutContains(`"display_name": "tenant-aws-us-west-2"`)
	describe.wantStdoutContains(`"labels": {}`)
	describe.wantStdoutContains(`"quota": {`)
	describe.wantStdoutContains(`"max_media_llm_files": 100`)
	describe.wantStdoutContains(`"max_video_llm_files": 30`)
	describe.wantStdoutContains(`"media_file_count": 0`)
	describe.wantStdoutContains(`"video_file_count": 0`)
	describe.wantStdoutContains(`"region_code": "aws-us-west-2"`)
	describe.wantStdoutNotContains("drive9_")
	textDescribe := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-file-system", "--file-system-id", "tenant-aws-us-west-2", "--output", "text")
	textDescribe.wantExitCode(0)
	textDescribe.wantStdoutContains("File system ID: tenant-aws-us-west-2")
	textDescribe.wantStdoutContains("Display name: tenant-aws-us-west-2")
	textDescribe.wantStdoutContains("Labels: none")
	textDescribe.wantStdoutContains("Quota max media LLM files: 100")
	textDescribe.wantStdoutContains("Usage video file count: 0")
	textDescribe.wantStdoutNotContains(`"file_system_id"`)

	describeExtract := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-file-system-extract-configuration", "--file-system-id", "tenant-aws-us-west-2", "--media-type", "image")
	describeExtract.wantExitCode(0)
	describeExtract.wantStdoutContains(`"file_system_id": "tenant-aws-us-west-2"`)
	describeExtract.wantStdoutContains(`"media_type": "image"`)
	describeExtract.wantStdoutContains(`"source": "none"`)
	describeExtractText := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-file-system-extract-configuration", "--file-system-id", "tenant-aws-us-west-2", "--media-type", "audio", "--output", "text")
	describeExtractText.wantExitCode(0)
	describeExtractText.wantStdoutContains("Provider API key: none")
	describeExtractQuery := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-file-system-extract-configuration", "--file-system-id", "tenant-aws-us-west-2", "--media-type", "video", "--query", "source", "--output", "text")
	describeExtractQuery.wantExitCode(0)
	if strings.TrimSpace(describeExtractQuery.stdout) != "none" {
		describeExtractQuery.fail("extract query output mismatch")
	}
	describeEmbedding := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-file-system-embedding-configuration", "--file-system-id", "tenant-aws-us-west-2")
	describeEmbedding.wantExitCode(0)
	describeEmbedding.wantStdoutContains(`"source": "none"`)

	requestsBeforeAIDryRun := westControl.requestCount()
	aiEnv := append(baseEnv, "TI_FS_AI_PROVIDER_API_KEY=provider-e2e-secret")
	dryRunExtract := runTIWithInput(t, bin, "", aiEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "update-file-system-extract-configuration",
		"--file-system-id", "tenant-aws-us-west-2", "--media-type", "audio", "--enabled", "true",
		"--provider-api-base", "https://provider.example/v1", "--provider-model", "audio-model", "--provider-protocol", "qwen-asr", "--dry-run")
	dryRunExtract.wantExitCode(0)
	dryRunExtract.wantStdoutContains(`"api_key": "[REDACTED]"`)
	dryRunExtract.wantStdoutContains(`"provider_api_key_supplied": true`)
	dryRunExtract.wantStdoutNotContains("provider-e2e-secret")
	if got := westControl.requestCount(); got != requestsBeforeAIDryRun {
		t.Fatalf("AI dry-run sent remote requests: before=%d after=%d", requestsBeforeAIDryRun, got)
	}
	updateExtract := runTIWithInput(t, bin, "", aiEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "update-file-system-extract-configuration",
		"--file-system-id", "tenant-aws-us-west-2", "--media-type", "image", "--enabled", "true",
		"--provider-api-base", "https://provider.example/v1", "--provider-model", "vision-model", "--debug")
	updateExtract.wantExitCode(0)
	updateExtract.wantStdoutContains(`"api_key": "pro********"`)
	updateExtract.wantStdoutNotContains("provider-e2e-secret")
	updateExtract.wantStderrNotContains("provider-e2e-secret")
	if err := filepath.Walk(filepath.Join(home, ".ti"), func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() {
			return walkErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), "provider-e2e-secret") {
			return fmt.Errorf("provider key persisted in %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	updateEmbedding := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "update-file-system-embedding-configuration",
		"--file-system-id", "tenant-aws-us-west-2", "--enabled", "false", "--query", "enabled")
	updateEmbedding.wantExitCode(0)
	updateEmbedding.wantStdoutContains("false")
	invalidMedia := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "describe-file-system-extract-configuration", "--file-system-id", "tenant-aws-us-east-1", "--media-type", "text")
	invalidMedia.wantExitCode(2)
	invalidMedia.wantStderrContains("image, audio, or video")
	missingEnabledValue := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "update-file-system-embedding-configuration", "--file-system-id", "tenant-aws-us-east-1", "--enabled")
	missingEnabledValue.wantExitCode(2)
	callsBeforeMissingSelectorCommands := len(readFakeDrive9Calls(t, recordPath))
	for _, args := range [][]string{
		{"fs", "list-files", "--path", "/"},
		{"fs-vault", "list-secrets"},
		{"fs-journal", "read-journal-entries", "--journal-id", "jrn-e2e"},
		{"fs-git", "hydrate-git-workspace", "--target-path", filepath.Join(home, "ambiguous-workspace")},
	} {
		missing := runTIWithInput(t, bin, "", baseEnv, append([]string{"--profile", "stage"}, args...)...)
		missing.wantExitCode(2)
		missing.wantStderrContains("file system ID is required")
	}
	if calls := readFakeDrive9Calls(t, recordPath); len(calls) != callsBeforeMissingSelectorCommands {
		t.Fatalf("missing resource selection must fail before invoking Drive9: calls before=%d after=%d", callsBeforeMissingSelectorCommands, len(calls))
	}
	missingDryRun := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "create-directory", "--path", "/tmp", "--dry-run")
	missingDryRun.wantExitCode(2)
	missingDryRun.wantStderrContains("file system ID is required")

	dataPlane := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-files", "--file-system-id", "tenant-aws-us-west-2", "--path", "/")
	dataPlane.wantExitCode(0)
	vault := runTIWithInput(t, bin, "", append(baseEnv, "TI_FS_FILE_SYSTEM_ID=tenant-aws-us-east-1"), "--profile", "stage", "fs-vault", "list-secrets")
	vault.wantExitCode(0)
	journal := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs-journal", "create-journal", "--file-system-id", "tenant-aws-us-west-2", "--journal-id", "jrn-e2e")
	journal.wantExitCode(0)
	git := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs-git", "hydrate-git-workspace", "--file-system-id", "tenant-aws-us-west-2", "--target-path", filepath.Join(home, "workspace"))
	git.wantExitCode(0)
	mount := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "mount-file-system", "--file-system-id", "tenant-aws-us-west-2", "--mount-path", filepath.Join(home, "mount"))
	mount.wantExitCode(0)
	profileFork := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "fork-layer", "--file-system-id", "tenant-aws-us-west-2", "--parent-layer-ref", "parent-id", "--layer-name", "profile-child")
	profileFork.wantExitCode(0)
	profileFork.wantStdoutContains(`"layer_id": "child-id"`)
	profileInspect := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "describe-layer", "--file-system-id", "tenant-aws-us-west-2", "--layer-ref", "profile-child")
	profileInspect.wantExitCode(0)
	profileInspect.wantStdoutContains(`"fence"`)
	profileDeleteLayer := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "delete-layer", "--file-system-id", "tenant-aws-us-west-2", "--layer-ref", "profile-child")
	profileDeleteLayer.wantExitCode(0)
	profileDeleteLayer.wantStdoutContains(`"status": "deleted"`)

	calls := readFakeDrive9Calls(t, recordPath)
	for _, call := range calls {
		if len(call.Args) > 0 && call.Args[0] == "create" || len(call.Args) >= 3 && call.Args[0] == "admin" && call.Args[1] == "tenant" {
			t.Fatalf("direct file system control plane unexpectedly invoked ti-drive9: %#v", call.Args)
		}
	}
	assertFakeDrive9Call(t, calls, []string{"fs", "ls"}, drive9TestToken("tenant-aws-us-west-2"), home, "stage", "tenant-aws-us-west-2", westControl.URL(), "aws-us-west-2")
	assertFakeDrive9Call(t, calls, []string{"vault", "ls"}, drive9TestToken("tenant-aws-us-east-1"), home, "stage", "tenant-aws-us-east-1", eastControl.URL(), "aws-us-east-1")
	assertFakeDrive9Call(t, calls, []string{"fs", "layer", "fork"}, drive9TestToken("tenant-aws-us-west-2"), home, "stage", "tenant-aws-us-west-2", westControl.URL(), "aws-us-west-2")
	assertFakeDrive9Call(t, calls, []string{"fs", "layer", "inspect"}, drive9TestToken("tenant-aws-us-west-2"), home, "stage", "tenant-aws-us-west-2", westControl.URL(), "aws-us-west-2")
	assertFakeDrive9Call(t, calls, []string{"fs", "layer", "rm"}, drive9TestToken("tenant-aws-us-west-2"), home, "stage", "tenant-aws-us-west-2", westControl.URL(), "aws-us-west-2")
	if !eastControl.hasRequest(http.MethodPost, "/v1/admin/tenants") ||
		!eastControl.hasRequest(http.MethodGet, "/v1/admin/tenants", "display_name=agent", "label=environment%3D%3Dproduction") ||
		!westControl.hasRequest(http.MethodGet, "/v1/admin/tenants/tenant-aws-us-west-2") {
		t.Fatalf("direct control-plane requests were incomplete: east=%#v west=%#v", eastControl.requests, westControl.requests)
	}

	requestsBeforeTokenOnlyDelete := westControl.requestCount()
	tokenOnlyDelete := runTIWithInput(t, bin, "", append(baseEnv, "TI_FS_TOKEN="+drive9TestToken("tenant-aws-us-west-2")), "--profile", "stage", "--region", "aws-us-west-2", "fs", "delete-file-system")
	tokenOnlyDelete.wantExitCode(2)
	tokenOnlyDelete.wantStderrContains("FS tokens cannot select or authorize file system deletion")
	if got := westControl.requestCount(); got != requestsBeforeTokenOnlyDelete {
		t.Fatalf("token-only delete sent a remote request: before=%d after=%d", requestsBeforeTokenOnlyDelete, got)
	}

	deleteScratch := runTIWithInput(t, bin, "", append(baseEnv, "TI_FS_TOKEN="+drive9TestToken("tenant-aws-us-west-2")), "--profile", "stage", "--region", "aws-us-west-2", "fs", "delete-file-system", "--file-system-id", "tenant-aws-us-west-2")
	deleteScratch.wantExitCode(2)
	deleteScratch.wantStderrContains("--confirm-file-system-name is required")
	if got := westControl.requestCount(); got != requestsBeforeTokenOnlyDelete {
		t.Fatalf("unconfirmed delete sent a remote request: before=%d after=%d", requestsBeforeTokenOnlyDelete, got)
	}

	mismatchedDelete := runTIWithInput(t, bin, "", append(baseEnv, "TI_FS_TOKEN="+drive9TestToken("tenant-aws-us-west-2")), "--profile", "stage", "--region", "aws-us-west-2", "fs", "delete-file-system", "--file-system-id", "tenant-aws-us-west-2", "--confirm-file-system-name", "agent-workspace")
	mismatchedDelete.wantExitCode(2)
	mismatchedDelete.wantStderrContains(`--confirm-file-system-name "agent-workspace" does not match the target file system display name "tenant-aws-us-west-2"`)
	if westControl.hasRequest(http.MethodDelete, "/v1/admin/tenants/tenant-aws-us-west-2") {
		t.Fatalf("mismatched confirmation deleted the file system: %#v", westControl.requests)
	}

	requestsBeforeDeleteDryRun := westControl.requestCount()
	deleteDryRun := runTIWithInput(t, bin, "", append(baseEnv, "TI_FS_TOKEN="+drive9TestToken("tenant-aws-us-west-2")), "--profile", "stage", "--region", "aws-us-west-2", "fs", "delete-file-system", "--file-system-id", "tenant-aws-us-west-2", "--confirm-file-system-name", "tenant-aws-us-west-2", "--dry-run")
	deleteDryRun.wantExitCode(0)
	deleteDryRun.wantStdoutContains(`"delete_confirmation"`)
	deleteDryRun.wantStdoutContains(`"dry_run": true`)
	if got := westControl.requestCount(); got != requestsBeforeDeleteDryRun {
		t.Fatalf("delete dry-run sent a remote request: before=%d after=%d", requestsBeforeDeleteDryRun, got)
	}

	confirmedDelete := runTIWithInput(t, bin, "", append(baseEnv, "TI_FS_TOKEN="+drive9TestToken("tenant-aws-us-west-2")), "--profile", "stage", "--region", "aws-us-west-2", "fs", "delete-file-system", "--file-system-id", "tenant-aws-us-west-2", "--confirm-file-system-name", "tenant-aws-us-west-2")
	confirmedDelete.wantExitCode(0)
	confirmedDelete.wantStdoutContains(`"status": "deleting"`)
	afterDelete := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-file-systems")
	afterDelete.wantExitCode(0)
	afterDelete.wantStdoutContains(`"file_system_id": "tenant-aws-us-east-1"`)
	afterDelete.wantStdoutNotContains(`"file_system_id": "tenant-aws-us-west-2"`)
	westAfterDelete := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "--region", "aws-us-west-2", "fs", "list-file-systems")
	westAfterDelete.wantExitCode(0)
	westAfterDelete.wantStdoutNotContains(`"file_system_id": "tenant-aws-us-west-2"`)
	stillMissingAfterDelete := runTIWithInput(t, bin, "", baseEnv, "--profile", "stage", "fs", "list-files", "--path", "/")
	stillMissingAfterDelete.wantExitCode(2)
	stillMissingAfterDelete.wantStderrContains("file system ID is required")
	if !westControl.hasRequest(http.MethodDelete, "/v1/admin/tenants/tenant-aws-us-west-2") {
		t.Fatalf("delete did not use the direct control plane: %#v", westControl.requests)
	}

	for _, args := range [][]string{
		{"--profile", "stage", "fs", "set-default-file-system"},
		{"--profile", "stage", "fs", "unset-default-file-system"},
		{"--profile", "stage", "fs", "create-file-system", "--set-default"},
	} {
		removed := runTIWithInput(t, bin, "", baseEnv, args...)
		removed.wantExitCode(2)
	}
}

func TestFSCloudRegionsUseRecordedServiceAddress(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake companion build path is covered by unit tests on Windows")
	}
	bin := tiBinary(t)
	companion := filepath.Join(t.TempDir(), "ti-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake companion: %v\n%s", err, output)
	}
	// The companion sits next to ti, as installers place it, so the test needs
	// no TI_DRIVE9_BIN and can leave every hidden test control off.
	bin = installedLayout(t, bin, companion)
	for _, regionCode := range []string{"gcp-us-east1", "azure-centralus"} {
		t.Run(regionCode, func(t *testing.T) {
			home := t.TempDir()
			recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
			const fileSystemID = "tenant-cloud-sandbox"
			token := drive9TestToken(fileSystemID)
			baseEnv := []string{
				"HOME=" + home,
				"TI_PROFILE=default",
				"TI_REGION_CODE=aws-us-east-1",
				"TI_FS_TOKEN=" + token,
				"TIDB_CLOUD_PUBLIC_KEY=",
				"TIDB_CLOUD_PRIVATE_KEY=",
				"TI_ALLOW_TEST_ENDPOINTS=",
				"TI_TEST_FS_REGIONS_URL=http://127.0.0.1:1/must-not-be-used",
				"FAKE_DRIVE9_RECORD=" + recordPath,
				"DRIVE9_SERVER=https://wrong.example.test",
				"DRIVE9_REGION_CODE=aws-us-west-2",
				"DRIVE9_API_KEY=wrong-credential",
			}

			// A File System token alone routes through the conventional regional
			// address derived from the canonical region code: no catalog request,
			// no compiled-in region table, and no local state.
			withoutCredential := runTIWithInput(t, bin, "", baseEnv, "--region", regionCode, "fs", "list-files", "--path", "/")
			withoutCredential.wantExitCode(0)
			assertFakeDrive9Call(t, readFakeDrive9Calls(t, recordPath), []string{"fs", "ls"}, token, home, "default", fileSystemID, "https://"+regionCode+".drive9.ai", regionCode)
			for _, name := range []string{"config", "credentials", "fs_credentials"} {
				if _, err := os.Stat(filepath.Join(home, ".ti", name)); !os.IsNotExist(err) {
					t.Fatalf("token-only access persisted %s: %v", name, err)
				}
			}

			// A recorded address always wins over the derived convention.
			if err := os.Remove(recordPath); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			recorded := "https://" + regionCode + ".recorded.test"
			seedFSCredential(t, home, "default", fileSystemID, regionCode, recorded, token)
			result := runTIWithInput(t, bin, "", baseEnv, "--region", regionCode, "fs", "list-files", "--path", "/")
			result.wantExitCode(0)
			assertFakeDrive9Call(t, readFakeDrive9Calls(t, recordPath), []string{"fs", "ls"}, token, home, "default", fileSystemID, recorded, regionCode)
		})
	}
}

func TestFSDataPlaneUsesRecordedCredentialWithoutConfiguration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake companion build path is covered by unit tests on Windows")
	}
	bin := tiBinary(t)
	home := t.TempDir()
	companion := filepath.Join(t.TempDir(), "ti-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	build.Dir = "."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake Drive9 companion: %v\n%s", err, output)
	}
	recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: "https://fs-east.test"})
	baseEnv := []string{
		"HOME=" + home,
		"TI_LOGGING=on",
		"TI_DRIVE9_BIN=" + companion,
		"TI_TEST_FAKE_MOUNT_READY=1",
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
	}
	seedFSCredential(t, home, "default", "tenant-sandbox", "aws-us-east-1", "https://fs-east.test", drive9TestToken("tenant-sandbox"))
	authEnv := append(append([]string{}, baseEnv...),
		"TDC_FS_TOKEN="+drive9TestToken("tenant-sandbox"),
		"TDC_REGION_CODE=aws-us-east-1",
		"TDC_PUBLIC_KEY=must-not-reach-data-plane",
	)

	remoteList := runTIWithInput(t, bin, "", baseEnv, "fs", "list-file-systems")
	remoteList.wantExitCode(2)
	remoteList.wantStderrContains("profile \"default\" not found")

	for _, args := range [][]string{
		{"fs", "check-file-system"},
		{"fs", "list-files", "--path", "/"},
		{"fs-journal", "create-journal", "--journal-id", "jrn-ephemeral"},
		{"fs-vault", "list-secrets"},
		{"fs-git", "hydrate-git-workspace", "--target-path", filepath.Join(home, "workspace")},
	} {
		result := runTIWithInput(t, bin, "", authEnv, args...)
		result.wantExitCode(0)
	}

	// Tokens without a recorded credential still work through the conventional
	// regional address derived from the canonical region code.
	flagsOnly := runTIWithInput(t, bin, "", baseEnv,
		"--region", "aws-us-east-1",
		"fs", "list-files",
		"--fs-token", drive9TestToken("tenant-flag"),
		"--path", "/",
	)
	flagsOnly.wantExitCode(0)

	mixed := runTIWithInput(t, bin, "", append(baseEnv, "TDC_FS_TOKEN="+drive9TestToken("tenant-mixed")),
		"--region", "aws-us-east-1",
		"fs", "list-files",
		"--path", "/",
	)
	mixed.wantExitCode(0)

	// FUSE is pinned wherever the test asserts a forwarded tier, so the
	// expectations do not depend on the host's automatic mode (auto is WebDAV on
	// macOS/Windows and FUSE elsewhere). The fake companion never touches real
	// FUSE, so this costs no coverage.
	mountPath := filepath.Join(home, "mount")
	mount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", mountPath,
		"--driver", "fuse",
	)
	mount.wantExitCode(0)
	mount.wantStdoutContains(`"durability": "interactive"`)
	mount.wantStdoutContains(`"driver": "fuse"`)
	mountText := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", filepath.Join(home, "mount-text"),
		"--driver", "fuse",
		"--output", "text",
	)
	mountText.wantExitCode(0)
	mountText.wantStdoutContains("Durability: interactive")
	autoMountPath := filepath.Join(home, "mount-auto")
	autoMount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", autoMountPath,
	)
	autoMount.wantExitCode(0)
	// auto resolves to WebDAV on macOS/Windows and FUSE elsewhere.
	wantAutoDurability := `"durability": "interactive"`
	wantAutoDriver := `"driver": "fuse"`
	wantAutoForwarded := "interactive"
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		wantAutoDurability = `"durability": "auto"`
		wantAutoDriver = `"driver": "webdav"`
		wantAutoForwarded = ""
	}
	autoMount.wantStdoutContains(wantAutoDurability)
	autoMount.wantStdoutContains(wantAutoDriver)
	strictMountPath := filepath.Join(home, "mount-close-sync")
	strictMount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", strictMountPath,
		"--driver", "fuse",
		"--durability", "close-sync",
	)
	strictMount.wantExitCode(0)
	strictMount.wantStdoutContains(`"durability": "close-sync"`)
	invalidDurability := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", filepath.Join(home, "mount-invalid"),
		"--durability", "turbo",
	)
	invalidDurability.wantExitCode(2)
	invalidDurability.wantStderrContains("auto, interactive, fsync, close-sync, write-sync")
	webdavDurability := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", filepath.Join(home, "mount-webdav-strict"),
		"--driver", "webdav",
		"--durability", "write-sync",
	)
	webdavDurability.wantExitCode(2)
	webdavDurability.wantStderrContains("is not supported for WebDAV mounts")
	webdavMountPath := filepath.Join(home, "mount-webdav")
	webdavMount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", webdavMountPath,
		"--driver", "webdav",
	)
	webdavMount.wantExitCode(0)
	webdavMount.wantStdoutContains(`"durability": "auto"`)
	// The drain dry-run predicts the drain command's own rule: a WebDAV mount
	// cannot be drained, so the check fails instead of claiming success.
	webdavDrainDryRun := runTIWithInput(t, bin, "", baseEnv,
		"fs", "drain-file-system",
		"--mount-path", webdavMountPath,
		"--dry-run",
	)
	webdavDrainDryRun.wantExitCode(0)
	webdavDrainDryRun.wantStdoutContains(`"name": "drain_support"`)
	webdavDrainDryRun.wantStdoutContains(`"status": "failed"`)
	webdavDrain := runTIWithInput(t, bin, "", baseEnv,
		"fs", "drain-file-system",
		"--mount-path", webdavMountPath,
	)
	webdavDrain.wantExitCode(2)
	webdavDrain.wantStderrContains("no mount control socket")
	for _, path := range []string{webdavMountPath, filepath.Join(home, "mount-text"), autoMountPath} {
		extraUnmount := runTIWithInput(t, bin, "", baseEnv,
			"fs", "unmount-file-system",
			"--mount-path", path,
		)
		extraUnmount.wantExitCode(0)
	}
	drain := runTIWithInput(t, bin, "", baseEnv,
		"fs", "drain-file-system",
		"--mount-path", mountPath,
	)
	drain.wantExitCode(0)
	// The drain result must carry the engine's report instead of dropping the
	// companion's --json output, and text output must show the counters.
	drain.wantStdoutContains(`"response"`)
	drain.wantStdoutContains(`"pending"`)
	drainText := runTIWithInput(t, bin, "", baseEnv,
		"fs", "drain-file-system",
		"--mount-path", mountPath,
		"--output", "text",
	)
	drainText.wantExitCode(0)
	drainText.wantStdoutContains("pending: none")
	unmount := runTIWithInput(t, bin, "", baseEnv,
		"fs", "unmount-file-system",
		"--mount-path", mountPath,
	)
	unmount.wantExitCode(0)
	unmount.wantStdoutContains(`"drain"`)
	unmount.wantStdoutContains(`"status": "drained"`)

	// A pending drain blocks the unmount, keeps the locator for retry, and
	// --force is the explicit way to accept the loss.
	pendingDrainEnv := append(append([]string{}, baseEnv...), "FAKE_DRIVE9_DRAIN_PENDING=1")
	pendingDrain := runTIWithInput(t, bin, "", pendingDrainEnv,
		"fs", "drain-file-system",
		"--mount-path", strictMountPath,
	)
	pendingDrain.wantExitCode(1)
	pendingDrain.wantStderrContains("error_kind=pending_work_remaining")
	pendingDrain.wantStderrContains("commit_queue_pending=2")
	pendingUnmount := runTIWithInput(t, bin, "", pendingDrainEnv,
		"fs", "unmount-file-system",
		"--mount-path", strictMountPath,
	)
	pendingUnmount.wantExitCode(1)
	pendingUnmount.wantStderrContains("error_kind=pending_work_remaining")
	pendingUnmount.wantStderrContains("--force is the only way past this on unmount")
	// --ignore-absent is the cleanup idempotency flag, not loss acceptance: it
	// must not swallow pending writes either.
	pendingIgnoreAbsent := runTIWithInput(t, bin, "", pendingDrainEnv,
		"fs", "unmount-file-system",
		"--mount-path", strictMountPath,
		"--ignore-absent",
	)
	pendingIgnoreAbsent.wantExitCode(1)
	pendingIgnoreAbsent.wantStderrContains("--ignore-absent does not skip this check")
	// A non-pending classification with queued work is still pending work.
	pendingKindEnv := append(append([]string{}, baseEnv...), "FAKE_DRIVE9_DRAIN_PENDING_KIND=deadline_exceeded")
	pendingKind := runTIWithInput(t, bin, "", pendingKindEnv,
		"fs", "unmount-file-system",
		"--mount-path", strictMountPath,
		"--ignore-absent",
	)
	pendingKind.wantExitCode(1)
	pendingKind.wantStderrContains("error_kind=deadline_exceeded")
	pendingKind.wantStderrContains("commit_queue_pending=3")
	forcedUnmount := runTIWithInput(t, bin, "", pendingDrainEnv,
		"fs", "unmount-file-system",
		"--mount-path", strictMountPath,
		"--force",
	)
	forcedUnmount.wantExitCode(0)
	forcedUnmount.wantStdoutContains(`"status": "skipped"`)
	forcedUnmount.wantStdoutContains("--force skips the pre-unmount drain")

	// A parsed failure with a non-pending classification and no queued counters
	// reports the failure but lets the cleanup flag continue.
	zeroMountPath := filepath.Join(home, "mount-zero")
	zeroMount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", zeroMountPath,
		"--driver", "fuse",
	)
	zeroMount.wantExitCode(0)
	zeroKindEnv := append(append([]string{}, baseEnv...), "FAKE_DRIVE9_DRAIN_ZERO_KIND=deadline_exceeded")
	zeroKind := runTIWithInput(t, bin, "", zeroKindEnv,
		"fs", "unmount-file-system",
		"--mount-path", zeroMountPath,
		"--ignore-absent",
	)
	zeroKind.wantExitCode(0)
	zeroKind.wantStdoutContains(`"status": "failed"`)

	// A drain that cannot reach the mount is not pending work, so the cleanup
	// flag may continue, but the outcome still reports the failed drain.
	goneMountPath := filepath.Join(home, "mount-gone")
	goneMount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", goneMountPath,
		"--driver", "fuse",
	)
	goneMount.wantExitCode(0)
	goneEnv := append(append([]string{}, baseEnv...), "FAKE_DRIVE9_DRAIN_FAIL=1")
	goneUnmount := runTIWithInput(t, bin, "", goneEnv,
		"fs", "unmount-file-system",
		"--mount-path", goneMountPath,
		"--ignore-absent",
	)
	goneUnmount.wantExitCode(0)
	goneUnmount.wantStdoutContains(`"status": "failed"`)

	for _, path := range []string{
		filepath.Join(home, ".tdc", "config"),
		filepath.Join(home, ".tdc", "credentials"),
		filepath.Join(home, ".tdc", "fs_resources"),
		filepath.Join(home, ".tdc", "fs_credentials"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("configuration-free command persisted ti configuration at %s: %v", path, err)
		}
	}
	logData, err := os.ReadFile(filepath.Join(home, ".ti", "logs", "ti.jsonl"))
	if err != nil {
		t.Fatalf("read configuration-free operation log: %v", err)
	}
	for _, secret := range []string{drive9TestToken("tenant-sandbox"), drive9TestToken("tenant-flag"), drive9TestToken("tenant-mixed"), "must-not-reach-data-plane"} {
		if strings.Contains(string(logData), secret) {
			t.Fatalf("configuration-free operation log leaked a credential")
		}
	}
	calls := readFakeDrive9Calls(t, recordPath)
	if len(calls) == 0 {
		t.Fatal("configuration-free commands did not invoke companion")
	}
	for _, call := range calls {
		if call.TiDBCloudPublicKey != "" || call.TiDBCloudPrivateKey != "" || call.TIFSToken != "" || call.Drive9Public != "" || call.Drive9Private != "" {
			t.Fatalf("data-plane companion inherited TiDB Cloud or raw ti secrets: %#v", call)
		}
	}
	assertFakeDrive9Call(t, calls, []string{"fs", "ls"}, drive9TestToken("tenant-sandbox"), home, "default", "tenant-sandbox", "https://fs-east.test", "aws-us-east-1")
	assertFakeDrive9Call(t, calls, []string{"mount", "drain"}, "", home, "default", "tenant-sandbox", "https://fs-east.test", "aws-us-east-1")
	assertFakeDrive9Call(t, calls, []string{"umount"}, "", home, "default", "tenant-sandbox", "https://fs-east.test", "aws-us-east-1")
	// The durability tier is forwarded verbatim, and a WebDAV mount forwards
	// none because the engine has no durability tiers there.
	assertFakeDrive9FlagValue(t, calls, "mount", mountPath, "--durability", "interactive")
	assertFakeDrive9FlagValue(t, calls, "mount", strictMountPath, "--durability", "close-sync")
	assertFakeDrive9FlagValue(t, calls, "mount", webdavMountPath, "--durability", "")
	assertFakeDrive9FlagValue(t, calls, "mount", autoMountPath, "--durability", wantAutoForwarded)
	// A FUSE unmount drains before detaching; a WebDAV unmount has no control
	// socket and must not try.
	for _, call := range calls {
		if len(call.Args) >= 2 && call.Args[0] == "mount" && call.Args[1] == "drain" && call.Args[len(call.Args)-1] == webdavMountPath {
			t.Fatalf("webdav unmount drained: %#v", call.Args)
		}
	}
}

func TestRuntimeExecCommandSurfaceAndFailureContract(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake companion process semantics are covered by unit tests on Windows")
	}
	bin := tiBinary(t)
	home := t.TempDir()
	companion := filepath.Join(t.TempDir(), "ti-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	build.Dir = "."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake Drive9 companion: %v\n%s", err, output)
	}
	recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
	token := drive9TestToken("tenant-runtime")
	baseEnv := []string{
		"HOME=" + home,
		"TI_LOGGING=on",
		"TI_PROFILE=private-runtime-profile",
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_DRIVE9_BIN=" + companion,
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"TI_FS_TOKEN=" + token,
		"TI_REGION_CODE=aws-us-east-1",
		"DRIVE9_API_KEY=ambient-must-not-win",
	}
	seedFSCredential(t, home, "private-runtime-profile", "tenant-runtime", "aws-us-east-1", "https://fs-east.test", token)

	helpRecord := filepath.Join(t.TempDir(), "help-calls.jsonl")
	helpEnv := []string{
		"HOME=" + t.TempDir(),
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_DRIVE9_BIN=" + companion,
		"FAKE_DRIVE9_RECORD=" + helpRecord,
	}
	for _, args := range [][]string{{"exec", "help"}, {"exec", "--help"}} {
		help := runTIWithInput(t, bin, "", helpEnv, args...)
		help.wantExitCode(0)
		help.wantStdoutContains("ti exec [flags] [--] command [arg...]")
		for _, flag := range []string{"-w, --workspace", "-C, --cwd", "-e, --env", "-t, --timeout", "--fresh", "--layer", "--read-only", "-v, --verbose", "--file-system-id", "--fs-token"} {
			help.wantStdoutContains(flag)
		}
		for _, unsupported := range []string{"--output", "--query", "--dry-run"} {
			help.wantStdoutNotContains(unsupported)
		}
	}
	if _, err := os.Stat(helpRecord); !os.IsNotExist(err) {
		t.Fatalf("Runtime help invoked the companion or touched its record file: %v", err)
	}

	success := runTIWithInput(t, bin, "", append(baseEnv, "SECRET_FROM_LOCAL=local-value"),
		"exec", "-w", "private/workspace", "-C", "web", "-e", "CI=1", "-e", "SECRET_FROM_LOCAL", "-t", "20m", "--fresh", "--layer", "private-layer", "--read-only", "-v", "--", "run-secret-command", "--output", "text")
	success.wantExitCode(0)
	if success.stdout != "runtime stdout\n" || success.stderr != "runtime stderr\n" {
		success.fail("Runtime streams changed or merged")
	}

	remoteFlags := runTIWithInput(t, bin, "", baseEnv, "exec", "echo", "-v", "--profile", "remote-profile", "--query", "remote-query", "--debug")
	remoteFlags.wantExitCode(0)
	if remoteFlags.stderr != "runtime stderr\n" {
		remoteFlags.fail("remote --debug unexpectedly enabled ti debug output")
	}
	shellLine := "printf 'private shell line'"
	shell := runTIWithInput(t, bin, "", baseEnv, "exec", shellLine)
	shell.wantExitCode(0)
	structured := runTIWithInput(t, bin, "", baseEnv, "exec", "--output", "text", "echo")
	structured.wantExitCode(2)
	structured.wantStderrContains("--output is not supported by `ti exec`")
	queried := runTIWithInput(t, bin, "", baseEnv, "exec", "--query", "value", "echo")
	queried.wantExitCode(2)
	queried.wantStderrContains("--query is not supported by `ti exec`")
	dryRun := runTIWithInput(t, bin, "", baseEnv, "exec", "--dry-run", "echo")
	dryRun.wantExitCode(2)
	dryRun.wantStderrContains("unknown flag: --dry-run")

	for _, test := range []struct {
		mode string
		code int
	}{
		{mode: "nonzero", code: 23},
		{mode: "timeout", code: 124},
		{mode: "canceled", code: 130},
		{mode: "unknown", code: 255},
	} {
		result := runTIWithInput(t, bin, "", append(baseEnv, "FAKE_DRIVE9_EXEC_MODE="+test.mode), "exec", "run-once-"+test.mode)
		result.wantExitCode(test.code)
		result.wantStderrContains("runtime stderr")
		result.wantStderrNotContains("ti [ERROR]")
	}

	incompatible := runTIWithInput(t, bin, "", append(baseEnv, "FAKE_DRIVE9_EXEC_MODE=incompatible"), "exec", "must-not-run")
	incompatible.wantExitCode(1)
	incompatible.wantStderrContains("installed Runtime companion does not support `ti exec`")
	incompatible.wantStdoutNotContains("runtime stdout")

	incompatibleWithoutSelectionRecord := filepath.Join(t.TempDir(), "incompatible-without-selection.jsonl")
	incompatibleWithoutSelection := runTIWithInput(t, bin, "", []string{
		"HOME=" + t.TempDir(), "TI_ALLOW_TEST_ENDPOINTS=1", "TI_DRIVE9_BIN=" + companion, "FAKE_DRIVE9_RECORD=" + incompatibleWithoutSelectionRecord,
		"FAKE_DRIVE9_EXEC_MODE=incompatible", "TI_REGION_CODE=aws-us-east-1",
	}, "exec", "must-not-resolve")
	incompatibleWithoutSelection.wantExitCode(1)
	incompatibleWithoutSelection.wantStderrContains("installed Runtime companion does not support `ti exec`")
	incompatibleWithoutSelection.wantStderrNotContains("file system ID is required")
	incompatibleWithoutSelectionCalls := readFakeDrive9Calls(t, incompatibleWithoutSelectionRecord)
	if len(incompatibleWithoutSelectionCalls) != 1 || strings.Join(incompatibleWithoutSelectionCalls[0].Args, "\x00") != "exec\x00--help" {
		t.Fatalf("incompatible companion passed preflight before resource resolution: %#v", incompatibleWithoutSelectionCalls)
	}

	missingRecord := filepath.Join(t.TempDir(), "missing.jsonl")
	missing := runTIWithInput(t, bin, "", []string{
		"HOME=" + t.TempDir(), "TI_ALLOW_TEST_ENDPOINTS=1", "TI_DRIVE9_BIN=" + companion, "FAKE_DRIVE9_RECORD=" + missingRecord, "TI_REGION_CODE=aws-us-east-1",
	}, "exec", "must-not-start")
	missing.wantExitCode(2)
	missing.wantStderrContains("file system ID is required")
	missingCalls := readFakeDrive9Calls(t, missingRecord)
	if len(missingCalls) != 1 || strings.Join(missingCalls[0].Args, "\x00") != "exec\x00--help" {
		t.Fatalf("missing selection passed the local capability gate: %#v", missingCalls)
	}
	if missingCalls[0].APIKey != "" || missingCalls[0].Server != "" || missingCalls[0].RegionCode != "" {
		t.Fatalf("capability gate received credentials or placement before selection: %#v", missingCalls[0])
	}

	calls := readFakeDrive9Calls(t, recordPath)
	assertFakeDrive9Args(t, calls, []string{"exec", "--workspace", "private/workspace", "--cwd", "web", "--env", "CI=1", "--env", "SECRET_FROM_LOCAL", "--timeout", "20m", "--fresh", "--layer", "private-layer", "--read-only", "--verbose", "--", "run-secret-command", "--output", "text"})
	assertFakeDrive9Args(t, calls, []string{"exec", "--", "echo", "-v", "--profile", "remote-profile", "--query", "remote-query", "--debug"})
	assertFakeDrive9Args(t, calls, []string{"exec", "--", shellLine})
	for _, call := range calls {
		if len(call.Args) < 1 || call.Args[0] != "exec" {
			continue
		}
		if len(call.Args) > 1 && call.Args[1] == "--help" {
			if call.APIKey != "" || call.Server != "" || call.RegionCode != "" || call.TIFSToken != "" || call.TiDBCloudPublicKey != "" || call.TiDBCloudPrivateKey != "" || call.Drive9Public != "" || call.Drive9Private != "" {
				t.Fatalf("Runtime capability gate received credentials or placement: %#v", call)
			}
			continue
		}
		if call.APIKey != token || call.TIFSToken != "" || call.TiDBCloudPublicKey != "" || call.TiDBCloudPrivateKey != "" || call.Drive9Public != "" || call.Drive9Private != "" {
			t.Fatalf("Runtime companion credential boundary failed: %#v", call)
		}
	}

	logData, err := os.ReadFile(filepath.Join(home, ".ti", "logs", "ti.jsonl"))
	if err != nil {
		t.Fatalf("read Runtime operation log: %v", err)
	}
	for _, forbidden := range []string{token, "private-runtime-profile", "private/workspace", "private-layer", "run-secret-command", shellLine, "SECRET_FROM_LOCAL", "local-value", "runtime stdout", "runtime stderr"} {
		if strings.Contains(string(logData), forbidden) {
			t.Fatalf("Runtime operation log leaked %q", forbidden)
		}
	}

	telemetryRequests := make(chan []byte, 1)
	telemetryServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		telemetryRequests <- body
		writer.WriteHeader(http.StatusAccepted)
	}))
	defer telemetryServer.Close()
	telemetryCommand := "runtime-secret-command"
	telemetryWorkspace := "private/telemetry-workspace"
	telemetryEnv := "RUNTIME_SECRET=secret-value"
	telemetry := runTIWithInput(t, bin, "", append(baseEnv,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_TELEMETRY_ENDPOINT="+telemetryServer.URL,
		"TI_TELEMETRY=on",
	), "exec", "-w", telemetryWorkspace, "-e", telemetryEnv, telemetryCommand, "--debug")
	telemetry.wantExitCode(0)
	var telemetryBody []byte
	select {
	case telemetryBody = <-telemetryRequests:
	case <-time.After(2 * time.Second):
		t.Fatal("ti exec did not send telemetry to the fake ingestion server")
	}
	for _, forbidden := range []string{token, telemetryCommand, telemetryWorkspace, telemetryEnv, "secret-value", "--debug", "runtime stdout", "runtime stderr"} {
		if strings.Contains(string(telemetryBody), forbidden) {
			t.Fatalf("Runtime telemetry leaked %q: %s", forbidden, telemetryBody)
		}
	}
	if !strings.Contains(string(telemetryBody), `"command_path":"ti exec"`) ||
		!strings.Contains(string(telemetryBody), `"flag_names":["env","workspace"]`) {
		t.Fatalf("unexpected Runtime telemetry payload: %s", telemetryBody)
	}
}

func TestFSLayerForkWorkflowCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake companion build path is covered by unit tests on Windows")
	}
	bin := tiBinary(t)
	home := t.TempDir()
	companion := filepath.Join(t.TempDir(), "ti-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	build.Dir = "."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake Drive9 companion: %v\n%s", err, output)
	}
	recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: "https://fs-east.test"})
	env := []string{
		"HOME=" + home,
		"TI_DRIVE9_BIN=" + companion,
		"TI_TEST_FAKE_MOUNT_READY=1",
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TI_FS_TOKEN=" + drive9TestToken("tenant-layer"),
		"TI_REGION_CODE=aws-us-east-1",
	}
	seedFSCredential(t, home, "default", "tenant-layer", "aws-us-east-1", "https://fs-east.test", drive9TestToken("tenant-layer"))

	run := func(args ...string) commandResult {
		return runTIWithInput(t, bin, "", env, append([]string{"fs"}, args...)...)
	}
	create := run("create-layer", "--base-root-path", "/workspace", "--layer-name", "child", "--ttl", "5m", "--tag", " k = v ")
	create.wantExitCode(0)
	fork := run("fork-layer", "--parent-layer-ref", "research-base", "--layer-name", "child", "--tag", "k=v", "--ttl", "1h", "--actor-id", "agent")
	fork.wantExitCode(0)
	fork.wantStdoutContains("parent-id")
	list := run("list-layers", "--output", "text")
	list.wantExitCode(0)
	list.wantStdoutContains("FENCE")
	for _, name := range []string{"merge-layer", "commit-layer"} {
		flag := "--layer-ref"
		if name == "commit-layer" {
			flag = "--layer-id"
		}
		dry := run(name, flag, "child", "--dry-run")
		dry.wantExitCode(0)
		dry.wantStdoutContains("merge_layer")
		r := run(name, flag, "child")
		r.wantExitCode(0)
		r.wantStdoutContains(`"applied_paths": 2`)
	}
	run("delete-layer", "--layer-ref", "child", "--force").wantExitCode(0)
	for _, operation := range [][]string{{"create-layer", "--base-root-path", "/workspace"}, {"fork-layer", "--parent-layer-ref", "base"}} {
		for _, bad := range [][]string{{"--ttl", "1.5s"}, {"--ttl", "-5"}, {"--ttl", "bogus"}, {"--tag", "missing-equals"}, {"--tag", "k=v", "--tag", " k =other"}} {
			for _, dry := range [][]string{nil, {"--dry-run"}} {
				args := append(append([]string{}, operation...), bad...)
				run(append(args, dry...)...).wantExitCode(2)
			}
		}
	}
	removed := [][]string{{"fork-layer", "--checkpoint-id", "v1"}, {"mount-file-system", "--checkpoint-id", "cp"}, {"find-files", "--layer-id", "child"}, {"search-file-content", "--layer-id", "child"}, {"create-layer", "--layer-id", "forced"}, {"delete-layer", "--cascade"}, {"create-layer", "--durability-mode", "durable"}, {"fork-layer", "--layer-id", "child"}}
	for _, args := range removed {
		res := run(args...)
		res.wantExitCode(2)
		res.wantStderrContains("unknown flag")
	}
	mountPath := filepath.Join(home, "mounted")
	mounted := run("mount-file-system", "--mount-path", mountPath, "--remote-path", "/workspace", "--driver", "fuse", "--layer-ref", "child", "--read-only")
	mounted.wantExitCode(0)
	mounted.wantStdoutContains(`"layer_id": "layer_01jz0123456789abcdefghjkmn"`)
	run("unmount-file-system", "--mount-path", mountPath).wantExitCode(0)
	calls := readFakeDrive9Calls(t, recordPath)
	assertFakeDrive9Args(t, calls, []string{"fs", "layer", "create", "--json", "--name", "child", "--ttl", "300", "--tag", "k=v", ":/workspace"})
	assertFakeDrive9Args(t, calls, []string{"fs", "layer", "fork", "--json", "--name", "child", "--ttl", "3600", "--tag", "k=v", "--actor", "agent", "research-base"})
	assertFakeDrive9Args(t, calls, []string{"fs", "layer", "merge", "--json", "child"})
	assertFakeDrive9Args(t, calls, []string{"fs", "layer", "rm", "--json", "--force", "child"})

}

func TestFSImportFileSystemToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX token-file permission checks are not available on Windows")
	}
	bin := tiBinary(t)
	home := t.TempDir()
	companion := filepath.Join(t.TempDir(), "tdc-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	build.Dir = "."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake Drive9 companion: %v\n%s", err, output)
	}
	token := drive9TestToken("tenant-imported")
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: "https://fs.test"})
	recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
	baseEnv := []string{
		"HOME=" + home,
		"TI_DRIVE9_BIN=" + companion,
		"TI_TEST_FAKE_MOUNT_READY=1",
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"FAKE_DRIVE9_EXPECT_API_KEY=" + token,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TIDB_CLOUD_PUBLIC_KEY=e2e-public",
		"TIDB_CLOUD_PRIVATE_KEY=e2e-private",
	}
	tokenPath := filepath.Join(t.TempDir(), "fs-token")
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dryHome := t.TempDir()
	dryRun := runTIWithInput(t, bin, "", append(append([]string{}, baseEnv...), "HOME="+dryHome),
		"--region", "aws-us-east-1", "fs", "import-file-system-token", "--from-file", tokenPath, "--dry-run")
	dryRun.wantExitCode(0)
	if _, err := fscred.GetCredential(dryHome, "default", "tenant-imported"); err == nil {
		t.Fatal("dry-run persisted imported credentials")
	}

	imported := runTIWithInput(t, bin, "", baseEnv,
		"--region", "aws-us-east-1", "fs", "import-file-system-token", "--from-file", tokenPath)
	imported.wantExitCode(0)
	imported.wantStdoutContains(`"file_system_id": "tenant-imported"`)
	imported.wantStdoutNotContains(token)
	credential, err := fscred.GetCredential(home, "default", "tenant-imported")
	if err != nil || credential.APIKey != token || credential.RegionCode != "aws-us-east-1" {
		t.Fatalf("imported credential=%#v err=%v", credential, err)
	}

	useStored := runTIWithInput(t, bin, "", baseEnv,
		"fs", "list-files", "--file-system-id", "tenant-imported", "--path", "/")
	useStored.wantExitCode(0)
	calls := readFakeDrive9Calls(t, recordPath)
	assertFakeDrive9Call(t, calls, []string{"fs", "ls"}, token, home, "default", "tenant-imported", "https://fs.test", "aws-us-east-1")

	multipleSources := runTIWithInput(t, bin, "", append(baseEnv, "TDC_FS_TOKEN="+token),
		"--region", "aws-us-east-1", "fs", "import-file-system-token", "--from-file", tokenPath)
	multipleSources.wantExitCode(2)
	multipleSources.wantStderrContains("provide exactly one")

	insecurePath := filepath.Join(t.TempDir(), "insecure-token")
	if err := os.WriteFile(insecurePath, []byte(token), 0o644); err != nil {
		t.Fatal(err)
	}
	insecure := runTIWithInput(t, bin, "", baseEnv,
		"--region", "aws-us-east-1", "fs", "import-file-system-token", "--from-file", insecurePath)
	insecure.wantExitCode(2)
	insecure.wantStderrContains("mode 0600 or stricter")

	stdinHome := t.TempDir()
	stdinImport := runTIWithInput(t, bin, token+"\n", append(append([]string{}, baseEnv...), "HOME="+stdinHome),
		"--region", "aws-us-east-1", "fs", "import-file-system-token", "--from-file", "-")
	stdinImport.wantExitCode(0)
	if _, err := fscred.GetCredential(stdinHome, "default", "tenant-imported"); err != nil {
		t.Fatalf("stdin import did not store credentials: %v", err)
	}

	// A token-only machine without TiDB Cloud API keys imports through the
	// conventional regional address, and the caller never needs the catalog.
	keylessHome := t.TempDir()
	keylessEnv := []string{
		"HOME=" + keylessHome,
		"TI_DRIVE9_BIN=" + companion,
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"FAKE_DRIVE9_EXPECT_API_KEY=" + token,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=http://127.0.0.1:1/must-not-be-used",
		"TIDB_CLOUD_PUBLIC_KEY=",
		"TIDB_CLOUD_PRIVATE_KEY=",
	}
	keyless := runTIWithInput(t, bin, "", keylessEnv,
		"--region", "aws-us-east-1", "fs", "import-file-system-token", "--from-file", tokenPath)
	keyless.wantExitCode(0)
	keylessCredential, err := fscred.GetCredential(keylessHome, "default", "tenant-imported")
	if err != nil {
		t.Fatalf("keyless import did not store credentials: %v", err)
	}
	// A keyless import validates through the derived address but must not freeze
	// it: data-plane routing keeps deriving until the catalog records one.
	if keylessCredential.ServiceAddress != "" {
		t.Fatalf("keyless import recorded a derived address: %#v", keylessCredential)
	}
	if err := os.Remove(recordPath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	keylessUse := runTIWithInput(t, bin, "", keylessEnv,
		"fs", "list-files", "--file-system-id", "tenant-imported", "--path", "/")
	keylessUse.wantExitCode(0)
	assertFakeDrive9Call(t, readFakeDrive9Calls(t, recordPath), []string{"fs", "ls"}, token, keylessHome, "default", "tenant-imported", "https://aws-us-east-1.drive9.ai", "aws-us-east-1")
}

func TestFSFileSystemTokenLifecycle(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	generatedToken := drive9TestTokenWithVersion("tenant-tokens", 1)
	refreshedToken := drive9TestTokenWithVersion("tenant-tokens", 2)
	scopedToken := drive9TestTokenWithVersion("tenant-tokens", 3)
	// The handler runs on the server goroutine; the test reads the counter after
	// the CLI exits, so it is atomic rather than plain (pre-existing race the
	// -race run surfaced, in the suite this PR extends).
	var remoteRequests atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/tokens/refresh" && !(r.Method == http.MethodPost && r.URL.Path == "/v1/tokens") && r.Header.Get("Authorization") == "" {
			if r.Header.Get("X-TiDBCloud-Public-Key") != "e2e-public" || r.Header.Get("X-TiDBCloud-Private-Key") != "e2e-private" || r.Header.Get("Authorization") != "" {
				t.Errorf("control-plane token authentication headers = %#v", r.Header)
			}
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens/generate":
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"token":%q,"token_id":"token-e2e","tenant_id":"tenant-tokens","key_name":"e2e-owner","scope_kind":"owner","status":"active","issued_at":"2026-08-12T00:00:00Z","expires_at":"2026-08-13T00:00:00Z"}`, generatedToken)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens":
			if r.Header.Get("Authorization") != "Bearer "+generatedToken || r.Header.Get("X-TiDBCloud-Public-Key") != "" {
				t.Errorf("scoped issue authentication headers = %#v", r.Header)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"token":%q,"token_id":"token-scoped","subject":"e2e-agent","scope_kind":"fs_scoped","expires_at":"2026-08-13T00:00:00Z","scopes":[{"prefix":"/workspace","ops":["read","list"]}]}`, scopedToken)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tokens":
			if r.URL.Query().Get("tenant_id") != "tenant-tokens" || r.URL.Query().Get("limit") != "50" {
				t.Errorf("list query = %s", r.URL.RawQuery)
			}
			_, _ = fmt.Fprint(w, `{"tokens":[{"token_id":"token-e2e","tenant_id":"tenant-tokens","key_name":"e2e-owner","scope_kind":"owner","status":"active","expired":false,"issued_at":"2026-08-12T00:00:00Z","expires_at":"2026-08-13T00:00:00Z","created_at":"2026-08-12T00:00:00Z","updated_at":"2026-08-12T00:00:00Z"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens/token-e2e/deactivate":
			_, _ = fmt.Fprint(w, `{"token_id":"token-e2e","tenant_id":"tenant-tokens","status":"disabled"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens/token-e2e/activate":
			_, _ = fmt.Fprint(w, `{"token_id":"token-e2e","tenant_id":"tenant-tokens","status":"active"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens/token-scoped/deactivate":
			if r.Header.Get("Authorization") != "Bearer "+generatedToken || r.Header.Get("X-TiDBCloud-Public-Key") != "" {
				t.Errorf("scoped deactivate authentication headers = %#v", r.Header)
			}
			_, _ = fmt.Fprint(w, `{"token_id":"token-scoped","tenant_id":"tenant-tokens","status":"disabled"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens/token-scoped/activate":
			if r.Header.Get("Authorization") != "Bearer "+generatedToken || r.Header.Get("X-TiDBCloud-Public-Key") != "" {
				t.Errorf("scoped activate authentication headers = %#v", r.Header)
			}
			_, _ = fmt.Fprint(w, `{"token_id":"token-scoped","tenant_id":"tenant-tokens","status":"active"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tokens/refresh":
			if r.Header.Get("Authorization") != "Bearer "+generatedToken || r.Header.Get("X-TiDBCloud-Public-Key") != "" {
				t.Errorf("refresh authentication headers = %#v", r.Header)
			}
			_, _ = fmt.Fprintf(w, `{"token":%q,"token_id":"token-e2e","tenant_id":"tenant-tokens","scope_kind":"owner","expires_at":"2026-08-14T00:00:00Z"}`, refreshedToken)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/tokens/token-e2e":
			_, _ = fmt.Fprint(w, `{"token_id":"token-e2e","tenant_id":"tenant-tokens","status":"revoked"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer tokenServer.Close()
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: tokenServer.URL})
	env := []string{
		"HOME=" + home, "TI_ALLOW_TEST_ENDPOINTS=1", "TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TI_REGION_CODE=aws-us-east-1", "TIDB_CLOUD_PUBLIC_KEY=e2e-public", "TIDB_CLOUD_PRIVATE_KEY=e2e-private",
	}
	configured := runTIWithInput(t, bin, "", env, "configure", "--profile", "stage", "--non-interactive")
	configured.wantExitCode(0)
	env = append(env, "TI_REGION_CODE=")

	missingLifetime := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "generate-file-system-token", "--file-system-id", "tenant-tokens", "--token-name", "e2e-owner")
	missingLifetime.wantExitCode(2)
	missingLifetime.wantStderrContains("exactly one of --ttl or --no-expiration")

	beforeDryRun := remoteRequests.Load()
	dryRun := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "generate-file-system-token", "--file-system-id", "tenant-tokens", "--token-name", "e2e-owner", "--ttl", "24h", "--dry-run")
	dryRun.wantExitCode(0)
	dryRun.wantStdoutNotContains("drive9_")
	if got := remoteRequests.Load(); got != beforeDryRun {
		t.Fatalf("dry-run sent a remote request: before=%d after=%d", beforeDryRun, got)
	}

	generated := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "generate-file-system-token", "--file-system-id", "tenant-tokens", "--token-name", "e2e-owner", "--ttl", "24h", "--store-locally", "--query", "fs_token", "--output", "text")
	generated.wantExitCode(0)
	if strings.TrimSpace(generated.stdout) != generatedToken {
		generated.fail("generate query did not return the one-time token")
	}
	credential, err := fscred.GetCredential(home, "stage", "tenant-tokens")
	if err != nil || credential.TokenID != "token-e2e" || credential.APIKey != generatedToken {
		t.Fatalf("generated credential = %#v, %v", credential, err)
	}

	scoped := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "generate-file-system-scoped-token", "--file-system-id", "tenant-tokens", "--fs-token", generatedToken, "--subject", "e2e-agent", "--ttl", "1h", "--allow", "/workspace:read,list")
	scoped.wantExitCode(0)
	scoped.wantStdoutContains(`"scope_kind": "fs_scoped"`)
	scoped.wantStdoutContains(`"prefix": "/workspace"`)
	scoped.wantStdoutContains(scopedToken)
	scopedText := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "generate-file-system-scoped-token", "--file-system-id", "tenant-tokens", "--fs-token", generatedToken, "--subject", "e2e-agent", "--ttl", "1h", "--allow", "/workspace:read,list", "--output", "text")
	scopedText.wantExitCode(0)
	scopedText.wantStdoutContains("File system ID: tenant-tokens")
	scopedText.wantStdoutContains("PREFIX")
	scopedText.wantStdoutNotContains(`"scope_kind"`)

	bearerListEnv := append(append([]string{}, env...), "TI_FS_TOKEN="+generatedToken)
	bearerListed := runTIWithInput(t, bin, "", bearerListEnv, "--profile", "stage", "fs", "list-file-system-tokens")
	bearerListed.wantExitCode(0)
	recordedBearerHome := t.TempDir()
	recordedBearerEnv := []string{
		"HOME=" + recordedBearerHome, "TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_REGION_CODE=aws-us-east-1", "TI_FS_TOKEN=" + generatedToken,
	}
	seedFSCredential(t, recordedBearerHome, "default", "tenant-tokens", "aws-us-east-1", tokenServer.URL, generatedToken)
	recordedBearerList := runTIWithInput(t, bin, "", recordedBearerEnv, "fs", "list-file-system-tokens")
	recordedBearerList.wantExitCode(0)
	bearerDisabled := runTIWithInput(t, bin, "", bearerListEnv, "--profile", "stage", "fs", "disable-file-system-token", "--token-id", "token-scoped")
	bearerDisabled.wantExitCode(0)
	bearerDisabled.wantStdoutContains(`"status": "disabled"`)
	bearerEnabled := runTIWithInput(t, bin, "", bearerListEnv, "--profile", "stage", "fs", "enable-file-system-token", "--token-id", "token-scoped")
	bearerEnabled.wantExitCode(0)
	bearerEnabled.wantStdoutContains(`"status": "active"`)

	listed := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-tokens", "--file-system-id", "tenant-tokens", "--output", "text")
	listed.wantExitCode(0)
	listed.wantStdoutContains("token-e2e")
	listed.wantStdoutContains("e2e-owner")
	listed.wantStdoutNotContains("drive9_")

	disabled := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "disable-file-system-token", "--file-system-id", "tenant-tokens", "--token-id", "token-e2e")
	disabled.wantExitCode(0)
	disabled.wantStdoutContains(`"status": "disabled"`)
	enabled := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "enable-file-system-token", "--file-system-id", "tenant-tokens", "--token-id", "token-e2e")
	enabled.wantExitCode(0)
	enabled.wantStdoutContains(`"status": "active"`)
	enabledText := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "enable-file-system-token", "--file-system-id", "tenant-tokens", "--token-id", "token-e2e", "--output", "text")
	enabledText.wantExitCode(0)
	enabledText.wantStdoutContains("Status: active")
	enabledText.wantStdoutNotContains(`"status"`)

	refreshed := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "refresh-file-system-token", "--file-system-id", "tenant-tokens", "--query", "fs_token", "--output", "text")
	refreshed.wantExitCode(0)
	if strings.TrimSpace(refreshed.stdout) != refreshedToken {
		refreshed.fail("refresh query did not return the rotated token")
	}
	credential, err = fscred.GetCredential(home, "stage", "tenant-tokens")
	if err != nil || credential.APIKey != refreshedToken {
		t.Fatalf("refreshed credential = %#v, %v", credential, err)
	}

	deleted := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "delete-file-system-token", "--file-system-id", "tenant-tokens", "--token-id", "token-e2e")
	deleted.wantExitCode(0)
	deleted.wantStdoutContains(`"local_credentials_updated": true`)
	if _, err := fscred.GetCredential(home, "stage", "tenant-tokens"); apperr.CodeFor(err) != "fs.credential_not_found" {
		t.Fatalf("deleted token left local credentials: %v", err)
	}
	logData, err := os.ReadFile(filepath.Join(home, ".ti", "logs", "ti.jsonl"))
	if err == nil && (strings.Contains(string(logData), generatedToken) || strings.Contains(string(logData), refreshedToken)) {
		t.Fatal("operation log leaked a file system token")
	}
}

func drive9TestToken(fileSystemID string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload, _ := json.Marshal(map[string]string{"tenant_id": fileSystemID})
	jwt := header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
	return "drive9_" + base64.RawURLEncoding.EncodeToString([]byte(jwt))
}

func drive9TestTokenWithVersion(fileSystemID string, version int) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload, _ := json.Marshal(map[string]any{"tenant_id": fileSystemID, "token_version": version})
	jwt := header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
	return "drive9_" + base64.RawURLEncoding.EncodeToString([]byte(jwt))
}

type fakeFSTenant struct {
	TenantID    string            `json:"tenant_id"`
	DisplayName string            `json:"display_name"`
	Labels      map[string]string `json:"label"`
	Status      string            `json:"status"`
	Kind        string            `json:"kind"`
	Quota       map[string]any    `json:"quota"`
}

type fakeFSTenantRequest struct {
	Method string
	Path   string
	Query  string
}

type fakeFSTenantControlPlane struct {
	t          *testing.T
	regionCode string
	tenantID   string
	server     *httptest.Server
	mu         sync.Mutex
	tenants    map[string]fakeFSTenant
	requests   []fakeFSTenantRequest
}

func newFakeFSTenantControlPlane(t *testing.T, regionCode, tenantID string) *fakeFSTenantControlPlane {
	t.Helper()
	fake := &fakeFSTenantControlPlane{t: t, regionCode: regionCode, tenantID: tenantID, tenants: map[string]fakeFSTenant{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serveHTTP))
	return fake
}

func (f *fakeFSTenantControlPlane) close() {
	f.server.Close()
}

func (f *fakeFSTenantControlPlane) URL() string {
	return f.server.URL
}

func (f *fakeFSTenantControlPlane) serveHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, fakeFSTenantRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery})
	if r.Header.Get("X-TiDBCloud-Public-Key") != "e2e-public" || r.Header.Get("X-TiDBCloud-Private-Key") != "e2e-private" || r.Header.Get("Authorization") != "" {
		http.Error(w, `{"error":"missing TiDB Cloud credentials"}`, http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/tenants":
		var body struct {
			DisplayName string            `json:"display_name"`
			Labels      map[string]string `json:"label"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		displayName := body.DisplayName
		if displayName == "" {
			displayName = f.tenantID
		}
		labels := map[string]string{}
		for key, value := range body.Labels {
			labels[key] = value
		}
		tenant := fakeFSTenant{
			TenantID: f.tenantID, DisplayName: displayName, Labels: labels, Status: "active", Kind: "live", Quota: fakeFSTenantQuota(),
		}
		f.tenants[tenant.TenantID] = tenant
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tenant_id": tenant.TenantID, "display_name": tenant.DisplayName, "label": tenant.Labels, "api_key": drive9TestToken(tenant.TenantID),
			"status": "provisioning", "cloud_provider": "aws", "region": strings.TrimPrefix(f.regionCode, "aws-"),
		})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/tenants":
		items := make([]fakeFSTenant, 0, len(f.tenants))
		displayFilter := r.URL.Query().Get("display_name")
		labelFilter := r.URL.Query().Get("label")
		labelKey, labelValue, hasLabelFilter := strings.Cut(labelFilter, "==")
		for _, tenant := range f.tenants {
			if displayFilter != "" && !strings.Contains(tenant.DisplayName, displayFilter) {
				continue
			}
			if hasLabelFilter && tenant.Labels[labelKey] != labelValue {
				continue
			}
			items = append(items, tenant)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].TenantID < items[j].TenantID })
		_ = json.NewEncoder(w).Encode(map[string]any{"tenants": items, "page": 1, "page_size": 100, "next_page": 0})
	case strings.Contains(r.URL.Path, "/extract-config/"):
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/admin/tenants/"), "/")
		if len(parts) != 3 || parts[1] != "extract-config" {
			http.NotFound(w, r)
			return
		}
		if _, ok := f.tenants[parts[0]]; !ok {
			http.Error(w, `{"error":"tenant not found"}`, http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false, "source": "none"})
		case http.MethodPut:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if key, ok := body["api_key"].(string); ok {
				if key != "provider-e2e-secret" {
					http.Error(w, `{"error":"unexpected provider key"}`, http.StatusBadRequest)
					return
				}
				body["api_key"] = "pro********"
			}
			body["source"] = "custom"
			_ = json.NewEncoder(w).Encode(body)
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	case strings.HasSuffix(r.URL.Path, "/embedding-config"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/admin/tenants/"), "/embedding-config")
		if _, ok := f.tenants[id]; !ok {
			http.Error(w, `{"error":"tenant not found"}`, http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false, "source": "none"})
		case http.MethodPut:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			body["source"] = "custom"
			_ = json.NewEncoder(w).Encode(body)
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	case strings.HasPrefix(r.URL.Path, "/v1/admin/tenants/"):
		id := strings.TrimPrefix(r.URL.Path, "/v1/admin/tenants/")
		tenant, ok := f.tenants[id]
		if !ok {
			http.Error(w, `{"error":"tenant not found"}`, http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(tenant)
		case http.MethodDelete:
			delete(f.tenants, id)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"tenant_id": id, "status": "deleting"})
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeFSTenantControlPlane) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeFSTenantControlPlane) hasRequest(method, path string, queryParts ...string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, request := range f.requests {
		if request.Method != method || request.Path != path {
			continue
		}
		matched := true
		for _, part := range queryParts {
			if !strings.Contains(request.Query, part) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func fakeFSTenantQuota() map[string]any {
	return map[string]any{
		"config": map[string]any{"max_storage_size": 1024, "max_file_size": 128, "max_file_count": 1000, "max_media_llm_files": 100, "max_video_llm_files": 30, "tidbcloud_spending_limit": nil},
		"usage":  map[string]any{"storage_bytes": 0, "reserved_bytes": 0, "file_count": 0, "media_file_count": 0, "video_file_count": 0},
	}
}

type fakeDrive9Call struct {
	Args                []string `json:"args"`
	Home                string   `json:"home"`
	APIKey              string   `json:"api_key"`
	Server              string   `json:"server"`
	RegionCode          string   `json:"region_code"`
	TiDBCloudPublicKey  string   `json:"tidb_cloud_public_key,omitempty"`
	TiDBCloudPrivateKey string   `json:"tidb_cloud_private_key,omitempty"`
	TIFSToken           string   `json:"ti_fs_token,omitempty"`
	Drive9Public        string   `json:"drive9_public_key,omitempty"`
	Drive9Private       string   `json:"drive9_private_key,omitempty"`
}

func readFakeDrive9Calls(t *testing.T, path string) []fakeDrive9Call {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var calls []fakeDrive9Call
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var call fakeDrive9Call
		if err := json.Unmarshal(line, &call); err != nil {
			t.Fatalf("decode fake Drive9 call: %v", err)
		}
		calls = append(calls, call)
	}
	return calls
}

func assertFakeDrive9Call(t *testing.T, calls []fakeDrive9Call, prefix []string, apiKey, home, profileName, resourceName, server, regionCode string) {
	t.Helper()
	wantHome, err := fscred.CompanionHome(home, profileName, resourceName)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		if len(call.Args) < len(prefix) {
			continue
		}
		matches := true
		for i := range prefix {
			if call.Args[i] != prefix[i] {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		if call.APIKey != apiKey || call.Home != wantHome || call.Server != server || call.RegionCode != regionCode {
			t.Fatalf("unexpected fake Drive9 environment for %v: %#v, want api_key=%q home=%q server=%q region=%q", prefix, call, apiKey, wantHome, server, regionCode)
		}
		return
	}
	t.Fatalf("missing fake Drive9 call with prefix %v in %#v", prefix, calls)
}

func assertFakeDrive9Args(t *testing.T, calls []fakeDrive9Call, want []string) {
	t.Helper()
	for _, call := range calls {
		if len(call.Args) != len(want) {
			continue
		}
		match := true
		for i := range want {
			if call.Args[i] != want[i] {
				match = false
				break
			}
		}
		if match {
			return
		}
	}
	t.Fatalf("missing exact fake Drive9 args %v in %#v", want, calls)
}

// assertFakeDrive9FlagValue finds the companion call for one mount path and
// asserts the flag/value pair it was invoked with. An empty value asserts the
// flag was not forwarded at all.
func assertFakeDrive9FlagValue(t *testing.T, calls []fakeDrive9Call, command, mountPath, flag, value string) {
	t.Helper()
	for _, call := range calls {
		if len(call.Args) == 0 || call.Args[0] != command || call.Args[len(call.Args)-1] != mountPath {
			continue
		}
		found := ""
		for i := 0; i < len(call.Args); i++ {
			if call.Args[i] != flag {
				continue
			}
			if i+1 < len(call.Args) {
				found = call.Args[i+1]
			}
		}
		if found == value {
			return
		}
		t.Fatalf("%s for %s used %s=%q, want %q in %#v", command, mountPath, flag, found, value, call.Args)
	}
	t.Fatalf("missing fake Drive9 %s call for mount path %s", command, mountPath)
}

func assertFakeDrive9TransientCall(t *testing.T, calls []fakeDrive9Call, prefix []string, apiKey, persistentHome, server, regionCode string) {
	t.Helper()
	for _, call := range calls {
		if len(call.Args) < len(prefix) {
			continue
		}
		matches := true
		for i := range prefix {
			if call.Args[i] != prefix[i] {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		if call.APIKey != apiKey || call.Server != server || call.RegionCode != regionCode {
			t.Fatalf("unexpected fake Drive9 environment for %v: %#v", prefix, call)
		}
		if call.Home == "" || strings.HasPrefix(call.Home, filepath.Join(persistentHome, ".tdc")) {
			t.Fatalf("fake Drive9 call %v used persistent HOME %q", prefix, call.Home)
		}
		if _, err := os.Stat(call.Home); !os.IsNotExist(err) {
			t.Fatalf("transient Drive9 HOME still exists: %q, err=%v", call.Home, err)
		}
		return
	}
	t.Fatalf("missing fake Drive9 call with prefix %v in %#v", prefix, calls)
}

// installedLayout copies ti and the companion into one directory as ti and
// ti-drive9, the layout the installers create, and returns the copied ti.
func installedLayout(t *testing.T, bin, companion string) string {
	t.Helper()
	dir := t.TempDir()
	copyExecutable(t, bin, filepath.Join(dir, "ti"))
	copyExecutable(t, companion, filepath.Join(dir, "ti-drive9"))
	return filepath.Join(dir, "ti")
}

func copyExecutable(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatalf("read %s: %v", from, err)
	}
	if err := os.WriteFile(to, data, 0o755); err != nil {
		t.Fatalf("write %s: %v", to, err)
	}
}

func tiBinary(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("TI_E2E_BIN")
	if bin == "" {
		t.Skip("TI_E2E_BIN is not set; run make e2e")
	}
	return bin
}

func TestOperationLogWritesSafeJSONL(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()

	env := []string{
		"HOME=" + home,
		"TI_LOGGING=on",
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=ci-public-secret",
		"TIDB_CLOUD_PRIVATE_KEY=ci-private-secret",
	}
	result := runTIWithInput(t, bin, "", env, "configure", "--profile", "ci", "--non-interactive")
	result.wantExitCode(0)

	logPath := filepath.Join(home, ".ti", "logs", "ti.jsonl")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read operation log: %v", err)
	}
	if strings.Contains(string(data), "ci-public-secret") || strings.Contains(string(data), "ci-private-secret") {
		t.Fatalf("operation log leaked secret values:\n%s", string(data))
	}
	var event map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var candidate map[string]any
		if err := json.Unmarshal(line, &candidate); err != nil {
			t.Fatalf("decode operation log: %v\n%s", err, string(data))
		}
		if candidate["type"] == "command" {
			event = candidate
		}
	}
	if event["type"] != "command" || event["command"] != "ti configure" || event["profile"] != "ci" {
		t.Fatalf("unexpected operation log event: %#v", event)
	}
}

func TestOperationLogCanBeDisabled(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()

	result := runTIWithInput(t, bin, "", []string{
		"HOME=" + home,
		"TI_LOGGING=off",
	}, "help")
	result.wantExitCode(0)
	if _, err := os.Stat(filepath.Join(home, ".ti", "logs", "ti.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("expected no operation log file, got err=%v", err)
	}
}

func TestGlobalSettingsControlOperationLogging(t *testing.T) {
	bin := tiBinary(t)

	t.Run("enabled", func(t *testing.T) {
		home := t.TempDir()
		writeE2EFile(t, filepath.Join(home, ".ti", ".preferences"), "schema_version = 1\n\n[logging]\nenabled = true\nmax_file_mb = 1\nmax_files = 2\n", 0o600)
		for _, profileName := range []string{"default", "stage"} {
			result := runTIUsingLoggingSettings(t, bin, []string{"HOME=" + home}, "--profile", profileName, "help")
			result.wantExitCode(0)
		}
		data, err := os.ReadFile(filepath.Join(home, ".ti", "logs", "ti.jsonl"))
		if err != nil {
			t.Fatalf("enabled settings did not create operation log: %v", err)
		}
		profiles := make(map[string]bool)
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			var event map[string]any
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatalf("decode operation log: %v", err)
			}
			if profileName, ok := event["profile"].(string); ok {
				profiles[profileName] = true
			}
		}
		if !profiles["default"] || !profiles["stage"] {
			t.Fatalf("global settings did not apply across profiles: %#v", profiles)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		home := t.TempDir()
		writeE2EFile(t, filepath.Join(home, ".ti", ".preferences"), "[logging]\nenabled = false\n", 0o600)
		result := runTIUsingLoggingSettings(t, bin, []string{"HOME=" + home}, "help")
		result.wantExitCode(0)
		if _, err := os.Stat(filepath.Join(home, ".ti", "logs", "ti.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("disabled settings created operation log: %v", err)
		}
	})
}

func TestLegacyLoggingConfigMigratesThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	configPath := filepath.Join(home, ".ti", "config")
	writeE2EFile(t, configPath, `[default]
region_code = "aws-us-east-1"
project_id = "virtual-e2e"

[logging]
enabled = false
max_file_mb = 3
max_files = 2
`, 0o644)
	credentialsPath := filepath.Join(home, ".ti", "credentials")
	credentials := "[default]\ntidb_cloud_public_key = \"public\"\ntidb_cloud_private_key = \"private\"\n"
	writeE2EFile(t, credentialsPath, credentials, 0o600)

	result := runTIUsingLoggingSettings(t, bin, []string{"HOME=" + home}, "help")
	result.wantExitCode(0)

	settingsPath := filepath.Join(home, ".ti", ".preferences")
	settingsData, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read migrated settings: %v", err)
	}
	if !strings.Contains(string(settingsData), "[logging]") || !strings.Contains(string(settingsData), "enabled = false") {
		t.Fatalf("legacy logging was not migrated:\n%s", settingsData)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("migrated settings mode = %o, want 0600", info.Mode().Perm())
		}
	}
	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(configData), "[logging]") || !strings.Contains(string(configData), "[default]") || !strings.Contains(string(configData), "virtual-e2e") {
		t.Fatalf("legacy migration changed profile config incorrectly:\n%s", configData)
	}
	afterCredentials, err := os.ReadFile(credentialsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterCredentials) != credentials {
		t.Fatalf("legacy migration changed credentials:\n%s", afterCredentials)
	}
}

func TestMalformedGlobalSettingsFailClosedThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	settingsPath := filepath.Join(home, ".ti", ".preferences")
	before := "[logging]\nenabled = \"not-a-boolean\"\n"
	writeE2EFile(t, settingsPath, before, 0o644)

	result := runTIUsingLoggingSettings(t, bin, []string{"HOME=" + home}, "--debug", "help")
	result.wantExitCode(0)
	result.wantStderrContains("operation logging disabled because global settings could not be loaded")
	if strings.Contains(result.stderr, "not-a-boolean") {
		result.fail("debug diagnostic leaked settings contents")
	}
	after, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatalf("malformed settings were rewritten: %q", after)
	}
	if _, err := os.Stat(filepath.Join(home, ".ti", "logs", "ti.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("malformed settings did not fail closed: %v", err)
	}
}

func TestUpdateAndReservedProfileGlobalSettingsBoundaries(t *testing.T) {
	bin := tiBinary(t)

	t.Run("update does not access ti home", func(t *testing.T) {
		home := t.TempDir()
		settingsPath := filepath.Join(home, ".ti", ".preferences")
		before := "not valid toml = ["
		writeE2EFile(t, settingsPath, before, 0o600)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			extension := "tar.gz"
			if runtime.GOOS == "windows" {
				extension = "zip"
			}
			assetName := fmt.Sprintf("ti_%s_%s.%s", runtime.GOOS, runtime.GOARCH, extension)
			_, _ = fmt.Fprintf(w, `{"tag_name":"v0.1.5","html_url":"https://example.test/v0.1.5","assets":[{"name":%q,"browser_download_url":"https://example.test/%s"}]}`, assetName, assetName)
		}))
		defer server.Close()
		result := runTIUsingLoggingSettings(t, bin, []string{
			"HOME=" + home,
			"TI_LOGGING=on",
			"TI_ALLOW_TEST_ENDPOINTS=1",
			"TI_RELEASE_API_BASE_URL=" + server.URL,
		}, "--debug", "update", "--check")
		result.wantExitCode(0)
		result.wantStderrNotContains("operation logging disabled")
		after, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != before {
			t.Fatalf("update changed settings: %q", after)
		}
		if _, err := os.Stat(filepath.Join(home, ".ti", "logs", "ti.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("update wrote operation log: %v", err)
		}
	})

	t.Run("logging profile is reserved", func(t *testing.T) {
		home := t.TempDir()
		result := runTIWithInput(t, bin, "", []string{
			"HOME=" + home,
			"TI_LOGGING=off",
		}, "configure", "--profile", "logging", "--region-code", "aws-us-east-1", "--tidb-cloud-public-key", "public", "--tidb-cloud-private-key", "private", "--non-interactive")
		result.wantExitCode(2)
		result.wantStderrContains(`profile name "logging" is reserved`)
		for _, name := range []string{"config", "credentials", ".preferences"} {
			if _, err := os.Stat(filepath.Join(home, ".ti", name)); !os.IsNotExist(err) {
				t.Fatalf("reserved profile wrote %s: %v", name, err)
			}
		}
	})
}

func writeE2EFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func runTI(t *testing.T, bin string, args ...string) commandResult {
	t.Helper()
	return runTIWithInput(t, bin, "", nil, args...)
}

func hasLiveFSCommandFamily(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "exec", "fs", "fs-git", "fs-journal", "fs-vault":
			return true
		}
	}
	return false
}

func runTIWithInput(t *testing.T, bin, stdin string, env []string, args ...string) commandResult {
	return runTIProcess(t, bin, stdin, env, true, args...)
}

func runTIUsingLoggingSettings(t *testing.T, bin string, env []string, args ...string) commandResult {
	t.Helper()
	return runTIProcess(t, bin, "", env, false, args...)
}

func runTIProcess(t *testing.T, bin, stdin string, env []string, disableLoggingByDefault bool, args ...string) commandResult {
	t.Helper()
	if os.Getenv("TI_LIVE") == "1" && hasLiveFSCommandFamily(args) && !envContains(env, "TI_FS_FILE_SYSTEM_ID") && !envContains(env, "TI_FS_TOKEN") && !envContains(env, "TDC_FS_TOKEN") {
		fileSystemID := strings.TrimSpace(os.Getenv("TI_LIVE_FS_ID"))
		if fileSystemID == "" {
			fileSystemID = liveFSSelectedID
		}
		if fileSystemID != "" {
			env = append(env, "TI_FS_FILE_SYSTEM_ID="+fileSystemID)
		}
	}

	cmd := exec.Command(bin, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Env = append([]string{}, os.Environ()...)
	if disableLoggingByDefault && !envContains(env, "TI_LOGGING") {
		cmd.Env = append(cmd.Env, "TI_LOGGING=off")
	}
	if len(env) > 0 {
		cmd.Env = append(cmd.Env, env...)
	}

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("failed to run %s %s: %v", bin, strings.Join(args, " "), err)
		}
		exitCode = exitErr.ExitCode()
	}

	return commandResult{
		t:        t,
		args:     args,
		exitCode: exitCode,
		stdout:   stdout.String(),
		stderr:   stderr.String(),
	}
}

func envContains(env []string, key string) bool {
	prefix := key + "="
	for _, value := range env {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

type commandResult struct {
	t        *testing.T
	args     []string
	exitCode int
	stdout   string
	stderr   string
}

func (r commandResult) wantExitCode(want int) {
	r.t.Helper()
	if r.exitCode != want {
		r.fail("exit code: want %d, got %d", want, r.exitCode)
	}
}

func (r commandResult) wantStdoutContains(want string) {
	r.t.Helper()
	if !strings.Contains(r.stdout, want) {
		r.fail("stdout should contain %q", want)
	}
}

func (r commandResult) wantStdoutNotContains(want string) {
	r.t.Helper()
	if strings.Contains(r.stdout, want) {
		r.fail("stdout should not contain %q", want)
	}
}

func (r commandResult) wantStderrContains(want string) {
	r.t.Helper()
	if !strings.Contains(r.stderr, want) {
		r.fail("stderr should contain %q", want)
	}
}

func (r commandResult) wantStderrNotContains(want string) {
	r.t.Helper()
	if strings.Contains(r.stderr, want) {
		r.fail("stderr should not contain %q", want)
	}
}

func (r commandResult) fail(format string, args ...any) {
	r.t.Helper()
	message := fmt.Sprintf(format, args...)
	r.t.Fatalf("%s", strings.Join([]string{
		"command: ti " + strings.Join(r.args, " "),
		message,
		"stdout:\n" + r.stdout,
		"stderr:\n" + r.stderr,
	}, "\n"))
}

func TestFSListRegionsThroughBinary(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	regionsServer := newFakeFSRegions(t,
		fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: "https://aws-us-east-1.drive9.ai"},
		fakeFSRegion{RegionCode: "aws-us-west-2", CloudProvider: "aws", ServiceAddress: "https://aws-us-west-2.drive9.ai", State: "PENDING"},
		fakeFSRegion{RegionCode: "gcp-us-east1", CloudProvider: "gcp", ServiceAddress: "https://gcp-us-east1.drive9.ai"},
		// Active, but for a cloud provider this ti release cannot map: listed, never routed.
		fakeFSRegion{RegionCode: "aws-us-west-3", CloudProvider: "tencent", ServiceAddress: "https://aws-us-west-3.drive9.ai"},
	)
	// A credential written before the region catalog has no recorded address; the
	// command must backfill it.
	seedFSCredential(t, home, "default", "fs-legacy", "aws-us-east-1", "", drive9TestToken("fs-legacy"))
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TIDB_CLOUD_PUBLIC_KEY=e2e-public",
		"TIDB_CLOUD_PRIVATE_KEY=e2e-private",
	}

	list := runTIWithInput(t, bin, "", env, "fs", "list-regions")
	list.wantExitCode(0)
	for _, want := range []string{`"region_count": 4`, `"region_code": "aws-us-east-1"`, `"region_code": "gcp-us-east1"`, `"state": "PENDING"`, `"eligible": false`, `"eligible": true`} {
		list.wantStdoutContains(want)
	}
	listed, err := fscred.GetCredential(home, "default", "fs-legacy")
	if err != nil {
		t.Fatal(err)
	}
	if listed.ServiceAddress != "https://aws-us-east-1.drive9.ai" {
		t.Fatalf("list-regions did not backfill the credential address: %#v", listed)
	}

	queried := runTIWithInput(t, bin, "", env, "fs", "list-regions", "--query", "regions[?eligible].region_code", "--output", "json")
	queried.wantExitCode(0)
	queried.wantStdoutContains("aws-us-east-1")
	queried.wantStdoutNotContains("aws-us-west-2")

	text := runTIWithInput(t, bin, "", env, "fs", "list-regions", "--output", "text")
	text.wantExitCode(0)
	for _, want := range []string{"REGION", "PROVIDER", "SERVICE ADDRESS", "aws-us-east-1", "https://gcp-us-east1.drive9.ai"} {
		text.wantStdoutContains(want)
	}

	dryRun := runTIWithInput(t, bin, "", env, "fs", "list-regions", "--dry-run")
	dryRun.wantExitCode(2)

	// An unmapped cloud provider stays visible but is never routable.
	list.wantStdoutContains(`"region_code": "aws-us-west-3"`)
	unmapped := runTIWithInput(t, bin, "", env, "--region", "aws-us-west-3", "fs", "list-file-systems")
	unmapped.wantExitCode(2)
	unmapped.wantStderrContains(`"tencent"`)
	unmapped.wantStderrContains("does not support")

	// A region the catalog does not publish fails locally with the contract code.
	unpublished := runTIWithInput(t, bin, "", env, "--region", "aws-eu-central-1", "fs", "list-file-systems")
	unpublished.wantExitCode(2)
	unpublished.wantStderrContains("ti fs is not available for region aws-eu-central-1")

	noKeys := []string{
		"HOME=" + t.TempDir(),
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TIDB_CLOUD_PUBLIC_KEY=",
		"TIDB_CLOUD_PRIVATE_KEY=",
	}
	withoutKeys := runTIWithInput(t, bin, "", noKeys, "fs", "list-regions")
	withoutKeys.wantExitCode(3)
}

// TestFSMountPackPathReachesUmount covers the flag -> locator -> umount path
// with the real ti binary: the companion's mount has no pack-path flag, so the
// value must reach `umount --pack-path`, and a WebDAV mount must refuse it
// before anything runs.
func TestFSMountPackPathReachesUmount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake companion build path is covered by unit tests on Windows")
	}
	bin := tiBinary(t)
	home := t.TempDir()
	companion := filepath.Join(t.TempDir(), "ti-drive9")
	build := exec.Command("go", "build", "-o", companion, "./testdata/fake-drive9.go")
	build.Dir = "."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake Drive9 companion: %v\n%s", err, output)
	}
	// Mounts resolve their companion from the installed layout, like installers
	// place it, so the test does not depend on TI_DRIVE9_BIN for mounts.
	bin = installedLayout(t, bin, companion)
	recordPath := filepath.Join(t.TempDir(), "calls.jsonl")
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: "https://fs-east.test"})
	baseEnv := []string{
		"HOME=" + home,
		"TI_TEST_FAKE_MOUNT_READY=1",
		"FAKE_DRIVE9_RECORD=" + recordPath,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
	}
	seedFSCredential(t, home, "default", "tenant-sandbox", "aws-us-east-1", "https://fs-east.test", drive9TestToken("tenant-sandbox"))
	authEnv := append(append([]string{}, baseEnv...), "TDC_FS_TOKEN="+drive9TestToken("tenant-sandbox"), "TDC_REGION_CODE=aws-us-east-1")

	localRoot := filepath.Join(home, "local")
	if err := os.MkdirAll(filepath.Join(localRoot, "overlay", "src"), 0o755); err != nil {
		t.Fatalf("seed overlay: %v", err)
	}
	mountPath := filepath.Join(home, "mnt")
	mount := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", mountPath,
		"--driver", "fuse",
		"--mount-profile", "portable",
		"--local-root", localRoot,
		"--pack-path", "/src",
	)
	mount.wantExitCode(0)

	unmount := runTIWithInput(t, bin, "", authEnv, "fs", "unmount-file-system", "--mount-path", mountPath)
	unmount.wantExitCode(0)

	umountArgs := []string(nil)
	for _, call := range readFakeDrive9Calls(t, recordPath) {
		if len(call.Args) > 0 && call.Args[0] == "umount" {
			umountArgs = call.Args
		}
	}
	if umountArgs == nil {
		t.Fatalf("no umount call recorded")
	}
	found := false
	for i, arg := range umountArgs {
		if arg == "--pack-path" && i+1 < len(umountArgs) && umountArgs[i+1] == "/src" {
			found = true
		}
	}
	if !found {
		t.Fatalf("umount argv did not replay --pack-path /src: %#v", umountArgs)
	}

	webdav := runTIWithInput(t, bin, "", authEnv,
		"fs", "mount-file-system",
		"--mount-path", filepath.Join(home, "mnt-webdav"),
		"--driver", "webdav",
		"--mount-profile", "portable",
		"--pack-path", "/src",
	)
	webdav.wantExitCode(2)
	webdav.wantStderrContains("needs a FUSE mount")
}

// TestFSListFileSystemEventsReadsTheAdminChangeLog proves the change log is an
// admin read: the TiDB Cloud key pair authorizes it, the filters travel as query
// parameters, and the result renders on the shared output path.
func TestFSListFileSystemEventsReadsTheAdminChangeLog(t *testing.T) {
	bin := tiBinary(t)
	home := t.TempDir()
	// The handler runs on the server goroutine; the test reads what it captured
	// after the CLI exits, so the capture is mutex-guarded instead of shared
	// unsynchronized.
	var eventMu sync.Mutex
	var eventQuery string
	var eventAuth [2]string
	eventServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/admin/tenants/tenant-events/events" {
			http.NotFound(w, r)
			return
		}
		eventMu.Lock()
		eventQuery = r.URL.RawQuery
		eventAuth = [2]string{r.Header.Get("X-TiDBCloud-Public-Key"), r.Header.Get("X-TiDBCloud-Private-Key")}
		eventMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"events":[{"id":9007199254740992,"type":"EventGenerateFilesystemToken","created_at":"2026-11-17T10:05:00.000Z","status":"succeeded","author":"user@example.com","summary":"Filesystem token generated: ci-deploy.","resource":{"kind":"token","id":"token-1","name":"ci-deploy"}},{"id":43,"type":"EventGenerateFilesystemToken","created_at":"2026-11-17T10:05:00.000Z","status":"started","author":"user@example.com","summary":"Generating filesystem token: ci-deploy."}],"total":7,"next_before_id":43}`))
	}))
	defer eventServer.Close()
	regionsServer := newFakeFSRegions(t, fakeFSRegion{RegionCode: "aws-us-east-1", CloudProvider: "aws", ServiceAddress: eventServer.URL})
	env := []string{
		"HOME=" + home,
		"TI_ALLOW_TEST_ENDPOINTS=1",
		"TI_TEST_FS_REGIONS_URL=" + regionsServer.URL,
		"TI_REGION_CODE=aws-us-east-1",
		"TIDB_CLOUD_PUBLIC_KEY=events-public",
		"TIDB_CLOUD_PRIVATE_KEY=events-private",
	}
	configured := runTIWithInput(t, bin, "", env, "configure", "--profile", "stage", "--non-interactive")
	configured.wantExitCode(0)
	env = append(env, "TI_REGION_CODE=")

	events := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events",
		"--type", "EventGenerateFilesystemToken,EventRevokeFilesystemToken",
		"--status", "succeeded",
		"--author", "user@example.com",
		"--start-time", "2026-01-01T08:00:00+08:00",
		"--end-time", "2026-01-02T00:00:00Z",
		"--limit", "2",
		"--before-id", "9007199254740993")
	events.wantExitCode(0)
	events.wantStdoutContains(`"file_system_id": "tenant-events"`)
	events.wantStdoutContains(`"summary": "Filesystem token generated: ci-deploy."`)
	events.wantStdoutContains(`"total": 7`)
	events.wantStdoutContains(`"next_before_id": 43`)
	eventMu.Lock()
	capturedQuery, capturedAuth := eventQuery, eventAuth
	eventMu.Unlock()
	for _, want := range []string{
		"type=EventGenerateFilesystemToken",
		"type=EventRevokeFilesystemToken",
		"status=succeeded",
		"author=user%40example.com",
		"start_time=2026-01-01T00%3A00%3A00Z",
		"end_time=2026-01-02T00%3A00%3A00Z",
		"limit=2",
		"before_id=9007199254740993",
	} {
		if !strings.Contains(capturedQuery, want) {
			t.Fatalf("event query missing %q: %s", want, capturedQuery)
		}
	}
	if capturedAuth != [2]string{"events-public", "events-private"} {
		t.Fatalf("event credential headers = %v, want the profile's TiDB Cloud key pair", capturedAuth)
	}

	eventsText := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--output", "text")
	eventsText.wantExitCode(0)
	eventsText.wantStdoutContains("Filesystem token generated: ci-deploy.")
	eventsText.wantStdoutContains("Shown 2 of 7 events.")

	filtered := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--query", "events[?id > `0`].id")
	filtered.wantExitCode(0)
	var ids []uint64
	if err := json.Unmarshal([]byte(filtered.stdout), &ids); err != nil || !reflect.DeepEqual(ids, []uint64{9007199254740992, 43}) {
		t.Fatalf("filtered IDs = %s, err = %v", filtered.stdout, err)
	}

	invalidStatus := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--status", "done")
	invalidStatus.wantExitCode(2)
	invalidStatus.wantStderrContains("--status must be one of started, succeeded, failed, cancelled, skipped")

	missingID := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events")
	missingID.wantExitCode(2)
	missingID.wantStderrContains("--file-system-id")

	// An explicitly empty filter is a script bug, not "no filter": it must fail
	// rather than widen the query to every author.
	emptyAuthor := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--author", "")
	emptyAuthor.wantExitCode(2)
	emptyAuthor.wantStderrContains("--author must not be empty")
	emptyAuthorContains := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--author-contains", "   ")
	emptyAuthorContains.wantExitCode(2)
	emptyAuthorContains.wantStderrContains("--author-contains must not be empty")

	invalidStartTime := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--start-time", "yesterday")
	invalidStartTime.wantExitCode(2)
	invalidStartTime.wantStderrContains("--start-time must be an RFC3339 timestamp")

	invalidStartOffset := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--start-time", "2026-01-01T00:00:00+24:00")
	invalidStartOffset.wantExitCode(2)
	invalidStartOffset.wantStderrContains("--start-time must be an RFC3339 timestamp")

	invalidEndOffset := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--end-time", "2026-01-01T00:00:00+00:60")
	invalidEndOffset.wantExitCode(2)
	invalidEndOffset.wantStderrContains("--end-time must be an RFC3339 timestamp")

	emptyEndTime := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--end-time", " ")
	emptyEndTime.wantExitCode(2)
	emptyEndTime.wantStderrContains("--end-time must not be empty")

	reversedWindow := runTIWithInput(t, bin, "", env, "--profile", "stage", "fs", "list-file-system-events",
		"--file-system-id", "tenant-events", "--start-time", "2026-01-02T00:00:00Z", "--end-time", "2026-01-01T00:00:00Z")
	reversedWindow.wantExitCode(2)
	reversedWindow.wantStderrContains("--start-time must not be after --end-time")

	// A rotation plan names the grace window only when one is planned; an explicit
	// zero window is immediate revocation, which is not a grace plan.
	refreshEnv := append(append([]string{}, env...), "TI_FS_TOKEN="+drive9TestToken("tenant-events"))
	gracePlan := runTIWithInput(t, bin, "", refreshEnv, "--profile", "stage", "fs", "refresh-file-system-token",
		"--file-system-id", "tenant-events", "--grace", "10s", "--dry-run", "--query", "checks[].name")
	gracePlan.wantExitCode(0)
	gracePlan.wantStdoutContains("rotation_grace")
	noGracePlan := runTIWithInput(t, bin, "", refreshEnv, "--profile", "stage", "fs", "refresh-file-system-token",
		"--file-system-id", "tenant-events", "--grace", "0s", "--dry-run", "--query", "checks[].name")
	noGracePlan.wantExitCode(0)
	noGracePlan.wantStdoutNotContains("rotation_grace")
}
