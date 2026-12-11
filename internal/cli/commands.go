package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/tidbcloud/ti-cli/internal/apperr"
	"github.com/tidbcloud/ti-cli/internal/authz"
	"github.com/tidbcloud/ti-cli/internal/config"
	cfgconfigure "github.com/tidbcloud/ti-cli/internal/config/configure"
	"github.com/tidbcloud/ti-cli/internal/config/envcompat"
	"github.com/tidbcloud/ti-cli/internal/db"
	"github.com/tidbcloud/ti-cli/internal/db/connectionstring"
	dbstarter "github.com/tidbcloud/ti-cli/internal/db/product/starter"
	"github.com/tidbcloud/ti-cli/internal/dryrun"
	tifs "github.com/tidbcloud/ti-cli/internal/fs"
	"github.com/tidbcloud/ti-cli/internal/fs/aiconfig"
	"github.com/tidbcloud/ti-cli/internal/fs/fscred"
	"github.com/tidbcloud/ti-cli/internal/fs/tokenmgmt"
	outputpkg "github.com/tidbcloud/ti-cli/internal/output"
	"github.com/tidbcloud/ti-cli/internal/update"
	"github.com/tidbcloud/ti-cli/internal/version"
)

func newConfigureCommand(info version.Info) *cobra.Command {
	cmd := newCommand(commandSpec{
		Use:   "configure",
		Short: "Configure TiDB Cloud CLI (ti) options. If this command runs with no arguments, you will be prompted for configuration values.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			profile, err := cmd.Flags().GetString("profile")
			if err != nil {
				return err
			}
			profileFlag := cmd.Flag("profile")
			if profileFlag != nil && profileFlag.Changed {
				if strings.TrimSpace(profile) == "" {
					return apperr.New("config.empty_profile", "usage", 2, "--profile cannot be empty")
				}
			} else {
				envProfile, _, _, err := envcompat.ResolveNames(nil, "TI_PROFILE", envcompat.LegacyNameFor("TI_PROFILE"))
				if err != nil {
					return err
				}
				if strings.TrimSpace(envProfile) != "" {
					profile = strings.TrimSpace(envProfile)
				}
			}
			regionCode, err := cmd.Flags().GetString("region-code")
			if err != nil {
				return err
			}
			publicKey, err := cmd.Flags().GetString("tidb-cloud-public-key")
			if err != nil {
				return err
			}
			privateKey, err := cmd.Flags().GetString("tidb-cloud-private-key")
			if err != nil {
				return err
			}
			nonInteractive, err := cmd.Flags().GetBool("non-interactive")
			if err != nil {
				return err
			}
			result, err := cfgconfigure.Run(cmd.Context(), cfgconfigure.Options{
				Profile:             profile,
				RegionCode:          regionCode,
				TiDBCloudPublicKey:  publicKey,
				TiDBCloudPrivateKey: privateKey,
				NonInteractive:      nonInteractive,
				In:                  cmd.InOrStdin(),
				Out:                 cmd.OutOrStdout(),
			})
			if err != nil {
				return err
			}
			return renderStructured(cmd, result)
		},
	}, info)
	cmd.Flags().String("region-code", "", "Default TiDB Cloud region code for the profile, for example aws-us-east-1 or aws-ap-southeast-1.")
	cmd.Flags().String("tidb-cloud-public-key", "", "TiDB Cloud API public key.")
	cmd.Flags().String("tidb-cloud-private-key", "", "TiDB Cloud API private key.")
	cmd.Flags().Bool("non-interactive", false, "Use this option to avoid being prompted for configuration values. You must provide at least three configuration values (--tidb-cloud-public-key, --tidb-cloud-private-key, and --region-code) when using this option. This is useful when running ti in a script or automated environment.")
	return cmd
}

func newUpdateCommand(info version.Info) *cobra.Command {
	cmd := newCommand(commandSpec{
		Use:   "update",
		Short: "Update this tool.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			check, err := cmd.Flags().GetBool("check")
			if err != nil {
				return err
			}
			if check {
				if err := rejectCheckUpdateFlagCombinations(cmd); err != nil {
					return err
				}
				result, err := update.Check(cmd.Context(), info, update.CheckOptions{})
				if err != nil {
					return err
				}
				if err := renderStructured(cmd, result); err != nil {
					return err
				}
				failIfAvailable, err := cmd.Flags().GetBool("fail-if-update-available")
				if err != nil {
					return err
				}
				if failIfAvailable && result.UpdateAvailable {
					return apperr.New("update.available", "runtime", 1, "a newer ti release is available")
				}
				return nil
			}

			if cmd.Flags().Changed("fail-if-update-available") {
				return apperr.New(
					"update.incompatible_flag",
					"usage",
					2,
					"--fail-if-update-available requires --check",
				)
			}
			targetVersion, err := cmd.Flags().GetString("target-version")
			if err != nil {
				return err
			}
			dryRun, err := cmd.Flags().GetBool("dry-run")
			if err != nil {
				return err
			}
			result, err := update.Apply(cmd.Context(), info, update.ApplyOptions{
				Version: targetVersion,
				DryRun:  dryRun,
			})
			if err != nil {
				return err
			}
			return renderStructured(cmd, result)
		},
	}, info)
	cmd.Flags().Bool("check", false, "Check whether a newer TiDB Cloud CLI (ti) release is available without updating.")
	cmd.Flags().Bool("fail-if-update-available", false, "With --check, exit with code 1 when an update is available.")
	cmd.Flags().String("target-version", "latest", "Target TiDB Cloud CLI (ti) version, such as latest or v0.1.0.")
	cmd.Flags().Bool("dry-run", false, "Show the update plan without changing the local binary.")
	return cmd
}

func rejectCheckUpdateFlagCombinations(cmd *cobra.Command) error {
	for _, flagName := range []string{"target-version", "dry-run"} {
		if cmd.Flags().Changed(flagName) {
			return apperr.New(
				"update.incompatible_flag",
				"usage",
				2,
				fmt.Sprintf("--%s cannot be used with --check", flagName),
			)
		}
	}
	return nil
}

func newDBCommand(info version.Info) *cobra.Command {
	cmd := newParentCommand("db", "Manage TiDB Cloud database clusters.", info)
	cmd.AddCommand(
		newDBCreateClusterCommand(info),
		newDBListClustersCommand(info),
		newDBDescribeClusterCommand(info),
		newDBUpdateClusterCommand(info),
		newDBDeleteClusterCommand(info),
		newDBCreateBranchCommand(info),
		newDBListBranchesCommand(info),
		newDBDescribeBranchCommand(info),
		newDBDeleteBranchCommand(info),
		newDBPrepareQueryAccessCommand(info),
		newDBCreateConnectionStringCommand(info),
		newDBExecuteSQLCommand(info),
		newDBListExportTasksCommand(info),
		newDBDownloadExportedDataCommand(info),
	)
	return cmd
}

func newDBCreateClusterCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "create-db-cluster",
		Short:       "Create a Starter database cluster (MySQL-compatible serverless database).",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationClusterCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := createClusterOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.CreateCluster(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := createClusterOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunCreateCluster(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("db-cluster-name", "", "Starter database cluster display name.")
	cmd.Flags().String("db-cluster-type", "", "Database cluster type; must be starter.")
	cmd.Flags().Int32("monthly-spending-limit-usd-cents", -1, "The monthly spending limit in USD cents; omit to use the default.")
	cmd.Flags().Bool("wait", false, "Wait until the created cluster becomes ACTIVE before returning")
	markUsageRequired(cmd, "db-cluster-type", "db-cluster-name")
	return cmd
}

func newDBListClustersCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "list-db-clusters",
		Short:       "List Starter DB clusters.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationClusterList,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			clusterType, err := ctx.StringFlag("db-cluster-type")
			if err != nil {
				return nil, err
			}
			pageSize, err := ctx.Int32Flag("page-size")
			if err != nil {
				return nil, err
			}
			pageToken, err := ctx.StringFlag("page-token")
			if err != nil {
				return nil, err
			}
			filter, err := ctx.StringFlag("filter")
			if err != nil {
				return nil, err
			}
			orderBy, err := ctx.StringFlag("order-by")
			if err != nil {
				return nil, err
			}
			return service.ListClusters(ctx.cmd.Context(), db.ListClustersOptions{
				Profile:     profile,
				ClusterType: clusterType,
				PageSize:    pageSize,
				PageToken:   pageToken,
				Filter:      filter,
				OrderBy:     orderBy,
			})
		},
	}, info)
	cmd.Flags().String("db-cluster-type", "", "Database cluster type; must be starter.")
	cmd.Flags().Int32("page-size", 0, "The number of verified database clusters to return; 0 returns 10 and the maximum is 1000.")
	cmd.Flags().String("page-token", "", "For pagination, the page token returned by a previous list-db-clusters call.")
	cmd.Flags().String("filter", "", "The filter expression for the database clusters.")
	cmd.Flags().String("order-by", "", "The orderBy expression for the database clusters.")
	markUsageRequired(cmd, "db-cluster-type")
	return cmd
}

func newDBDescribeClusterCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "describe-db-cluster",
		Short:       "Describe a specified Starter database cluster.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationClusterDescribe,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			clusterID, err := ctx.StringFlag("db-cluster-id")
			if err != nil {
				return nil, err
			}
			view, err := ctx.StringFlag("view")
			if err != nil {
				return nil, err
			}
			return service.DescribeCluster(ctx.cmd.Context(), db.DescribeClusterOptions{
				Profile:   profile,
				ClusterID: clusterID,
				View:      view,
			})
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().String("view", "", "Detail level for the view: BASIC or FULL.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBUpdateClusterCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "update-db-cluster",
		Short:       "Update a Starter DB cluster.",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationClusterUpdate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := updateClusterOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.UpdateCluster(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := updateClusterOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunUpdateCluster(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().String("db-cluster-name", "", "The new display name.")
	cmd.Flags().Int32("monthly-spending-limit-usd-cents", -1, "The new monthly spending limit in USD cents; omit to leave unchanged.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBDeleteClusterCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "delete-db-cluster",
		Short:       "Delete a Starter DB cluster.",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationClusterDelete,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := deleteClusterOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.DeleteCluster(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := deleteClusterOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunDeleteCluster(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().Bool("wait", false, "Wait until the cluster is deleted and is no longer accessible.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBCreateBranchCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "create-db-cluster-branch",
		Short:       "Create a Starter database cluster branch.",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationBranchCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := createBranchOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.CreateBranch(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := createBranchOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunCreateBranch(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().String("db-cluster-branch-name", "", "Branch display name.")
	cmd.Flags().Bool("wait", false, "Wait until the created branch becomes ACTIVE before returning.")
	markUsageRequired(cmd, "db-cluster-id", "db-cluster-branch-name")
	return cmd
}

func newDBListBranchesCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "list-db-cluster-branches",
		Short:       "List Starter DB cluster branches.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationBranchList,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			clusterID, err := ctx.StringFlag("db-cluster-id")
			if err != nil {
				return nil, err
			}
			pageSize, err := ctx.Int32Flag("page-size")
			if err != nil {
				return nil, err
			}
			pageToken, err := ctx.StringFlag("page-token")
			if err != nil {
				return nil, err
			}
			return service.ListBranches(ctx.cmd.Context(), db.ListBranchesOptions{
				Profile:   profile,
				ClusterID: clusterID,
				PageSize:  pageSize,
				PageToken: pageToken,
			})
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().Int32("page-size", 0, "The number of branches to request; 0 uses the default.")
	cmd.Flags().String("page-token", "", "For pagination, the page token returned by a previous list-db-cluster-branches call.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBDescribeBranchCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "describe-db-cluster-branch",
		Short:       "Describe a specified Starter database cluster branch.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationBranchDescribe,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			clusterID, err := ctx.StringFlag("db-cluster-id")
			if err != nil {
				return nil, err
			}
			branchID, err := ctx.StringFlag("db-cluster-branch-id")
			if err != nil {
				return nil, err
			}
			view, err := ctx.StringFlag("view")
			if err != nil {
				return nil, err
			}
			return service.DescribeBranch(ctx.cmd.Context(), db.DescribeBranchOptions{
				Profile:   profile,
				ClusterID: clusterID,
				BranchID:  branchID,
				View:      view,
			})
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().String("db-cluster-branch-id", "", "Starter database cluster branch ID.")
	cmd.Flags().String("view", "", "Detail level for the view: BASIC or FULL.")
	markUsageRequired(cmd, "db-cluster-id", "db-cluster-branch-id")
	return cmd
}

func newDBDeleteBranchCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "delete-db-cluster-branch",
		Short:       "Delete a Starter DB cluster branch.",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationBranchDelete,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := deleteBranchOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.DeleteBranch(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := deleteBranchOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunDeleteBranch(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().String("db-cluster-branch-id", "", "Starter database cluster branch ID.")
	markUsageRequired(cmd, "db-cluster-id", "db-cluster-branch-id")
	return cmd
}

func newDBPrepareQueryAccessCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "create-db-sql-users",
		Short:       "Provision a group of database users managed by ti locally, with roles (admin, read-only, and read-write) for developer and agent access. And then, you can call format-db-connection-string to get the connection string for the users selectively.",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationSQLUserCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			clusterID, err := ctx.StringFlag("db-cluster-id")
			if err != nil {
				return nil, err
			}
			return service.PrepareQueryAccess(ctx.cmd.Context(), db.PrepareQueryAccessOptions{
				Profile:   profile,
				ClusterID: clusterID,
			})
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			clusterID, err := ctx.StringFlag("db-cluster-id")
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunPrepareQueryAccess(ctx.cmd.Context(), ctx.CommandPath(), db.PrepareQueryAccessOptions{
				Profile:   profile,
				ClusterID: clusterID,
			})
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBCreateConnectionStringCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "format-db-connection-string",
		Short:       "Generate a database connection string for ti-managed database user.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationConnectionStringFormat,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := connectionStringOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			result, err := service.CreateConnectionString(ctx.cmd.Context(), opts)
			if err != nil {
				return nil, err
			}
			if result.Format == connectionstring.FormatEnv {
				return outputpkg.Raw{Bytes: []byte(result.ConnectionString)}, nil
			}
			return result, nil
		},
	}, info)
	addSQLCredentialFlags(cmd)
	cmd.Flags().String("database", "", "Default database (aka. schema) name.")
	cmd.Flags().String("format", connectionstring.FormatMySQLURI, "Connection string format: mysql-uri, jdbc, go-sql-driver, sqlalchemy, or env.")
	cmd.Flags().String("env-prefix", "TIDB_", "Use with --format env, the prefix for the environment variables.")
	cmd.Flags().Bool("env-include-database-url", false, "Use with --format env, include an additional database URL variable.")
	cmd.Flags().String("env-database-url-name", "DATABASE_URL", "Use with --format env, the name for the database URL variable.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBExecuteSQLCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "execute-sql-statement",
		Short:       "Execute single SQL statement. You need to call create-db-sql-users at least once to prepare the credentials.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationSQLExecute,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := executeSQLOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.ExecuteSQL(ctx.cmd.Context(), opts)
		},
	}, info)
	addSQLCredentialFlags(cmd)
	cmd.Flags().String("database", "", "Default database (aka. schema) name.")
	cmd.Flags().String("sql", "", "The SQL statement to execute.")
	cmd.Flags().String("transport", "https", "SQL execution transport protocol: https or mysql.")
	markUsageRequired(cmd, "db-cluster-id", "sql")
	return cmd
}

func newDBListExportTasksCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "list-export-tasks",
		Short:       "List Starter export tasks for a database cluster.",
		Mutation:    readOnlyCommand,
		DBOperation: db.OperationExportList,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			clusterID, err := ctx.StringFlag("db-cluster-id")
			if err != nil {
				return nil, err
			}
			pageSize, err := ctx.Int32Flag("page-size")
			if err != nil {
				return nil, err
			}
			pageToken, err := ctx.StringFlag("page-token")
			if err != nil {
				return nil, err
			}
			orderBy, err := ctx.StringFlag("order-by")
			if err != nil {
				return nil, err
			}
			return service.ListExportTasks(ctx.cmd.Context(), db.ListExportTasksOptions{
				Profile:   profile,
				ClusterID: clusterID,
				PageSize:  pageSize,
				PageToken: pageToken,
				OrderBy:   orderBy,
			})
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().Int32("page-size", 0, "The number of export tasks to request; 0 uses the default.")
	cmd.Flags().String("page-token", "", "For pagination, the page token returned by a previous list-export-tasks call.")
	cmd.Flags().String("order-by", "", "Optional API order expression, for example create_time desc.")
	markUsageRequired(cmd, "db-cluster-id")
	return cmd
}

func newDBDownloadExportedDataCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:         "download-exported-data",
		Short:       "Download files from a completed local-target Starter export.",
		Mutation:    mutatingCommand,
		DBOperation: db.OperationExportDownload,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := downloadExportedDataOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.DownloadExportedData(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := dbServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := downloadExportedDataOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunDownloadExportedData(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID that owns the export.")
	cmd.Flags().String("export-id", "", "Completed export ID to download.")
	cmd.Flags().String("output-path", "", "Local directory to write export files. Default: the current directory.")
	cmd.Flags().Int32("concurrency", 3, "Number of files to download at once (1-32).")
	markUsageRequired(cmd, "db-cluster-id", "export-id")
	return cmd
}

func addSQLCredentialFlags(cmd *cobra.Command) {
	cmd.Flags().String("db-cluster-id", "", "Starter database cluster ID.")
	cmd.Flags().Bool("read-only", false, "Use the prepared read_only role for credentials.")
	cmd.Flags().Bool("read-write", false, "Use the prepared read_write role for credentials.")
	cmd.Flags().Bool("admin", false, "Use the prepared admin role for credentials.")
}

func dbServiceAndProfile(ctx commandContext) (*db.Dispatcher, *config.Profile, error) {
	profile, err := ctx.LoadProfile()
	if err != nil {
		return nil, nil, err
	}
	debug, err := ctx.BoolFlag("debug")
	if err != nil {
		return nil, nil, err
	}
	starterService := dbstarter.Service{
		Timeout:     30 * time.Second,
		Debug:       debug,
		DebugWriter: ctx.cmd.ErrOrStderr(),
	}
	dispatcher, err := db.NewDispatcher([]db.ClusterResolver{starterService}, starterService)
	if err != nil {
		return nil, nil, err
	}
	return dispatcher, profile, nil
}

func createClusterOptions(ctx commandContext, profile *config.Profile) (db.CreateClusterOptions, error) {
	name, err := ctx.StringFlag("db-cluster-name")
	if err != nil {
		return db.CreateClusterOptions{}, err
	}
	clusterType, err := ctx.StringFlag("db-cluster-type")
	if err != nil {
		return db.CreateClusterOptions{}, err
	}
	spendingLimit, err := ctx.Int32Flag("monthly-spending-limit-usd-cents")
	if err != nil {
		return db.CreateClusterOptions{}, err
	}
	waitUntilActive, err := ctx.BoolFlag("wait")
	if err != nil {
		return db.CreateClusterOptions{}, err
	}
	return db.CreateClusterOptions{
		Profile:         profile,
		DisplayName:     name,
		ClusterType:     clusterType,
		WaitUntilActive: waitUntilActive,
		Product: dbstarter.CreateOptions{
			MonthlySpendingLimitUSDCents: spendingLimit,
		},
	}, nil
}

func updateClusterOptions(ctx commandContext, profile *config.Profile) (db.UpdateClusterOptions, error) {
	clusterID, err := ctx.StringFlag("db-cluster-id")
	if err != nil {
		return db.UpdateClusterOptions{}, err
	}
	name, err := ctx.StringFlag("db-cluster-name")
	if err != nil {
		return db.UpdateClusterOptions{}, err
	}
	spendingLimit, err := ctx.Int32Flag("monthly-spending-limit-usd-cents")
	if err != nil {
		return db.UpdateClusterOptions{}, err
	}
	return db.UpdateClusterOptions{
		Profile:     profile,
		ClusterID:   clusterID,
		DisplayName: name,
		Product: dbstarter.UpdateOptions{
			MonthlySpendingLimitUSDCents: spendingLimit,
		},
	}, nil
}

func deleteClusterOptions(ctx commandContext, profile *config.Profile) (db.DeleteClusterOptions, error) {
	clusterID, err := ctx.StringFlag("db-cluster-id")
	if err != nil {
		return db.DeleteClusterOptions{}, err
	}
	waitUntilDeleted, err := ctx.BoolFlag("wait")
	if err != nil {
		return db.DeleteClusterOptions{}, err
	}
	return db.DeleteClusterOptions{
		Profile:          profile,
		ClusterID:        clusterID,
		WaitUntilDeleted: waitUntilDeleted,
	}, nil
}

func createBranchOptions(ctx commandContext, profile *config.Profile) (db.CreateBranchOptions, error) {
	clusterID, err := ctx.StringFlag("db-cluster-id")
	if err != nil {
		return db.CreateBranchOptions{}, err
	}
	name, err := ctx.StringFlag("db-cluster-branch-name")
	if err != nil {
		return db.CreateBranchOptions{}, err
	}
	waitUntilActive, err := ctx.BoolFlag("wait")
	if err != nil {
		return db.CreateBranchOptions{}, err
	}
	return db.CreateBranchOptions{
		Profile:         profile,
		ClusterID:       clusterID,
		DisplayName:     name,
		WaitUntilActive: waitUntilActive,
	}, nil
}

func deleteBranchOptions(ctx commandContext, profile *config.Profile) (db.DeleteBranchOptions, error) {
	clusterID, err := ctx.StringFlag("db-cluster-id")
	if err != nil {
		return db.DeleteBranchOptions{}, err
	}
	branchID, err := ctx.StringFlag("db-cluster-branch-id")
	if err != nil {
		return db.DeleteBranchOptions{}, err
	}
	return db.DeleteBranchOptions{
		Profile:   profile,
		ClusterID: clusterID,
		BranchID:  branchID,
	}, nil
}

func connectionStringOptions(ctx commandContext, profile *config.Profile) (db.CreateConnectionStringOptions, error) {
	common, err := sqlCommonOptions(ctx)
	if err != nil {
		return db.CreateConnectionStringOptions{}, err
	}
	format, err := ctx.StringFlag("format")
	if err != nil {
		return db.CreateConnectionStringOptions{}, err
	}
	envPrefix, err := ctx.StringFlag("env-prefix")
	if err != nil {
		return db.CreateConnectionStringOptions{}, err
	}
	envIncludeURL, err := ctx.BoolFlag("env-include-database-url")
	if err != nil {
		return db.CreateConnectionStringOptions{}, err
	}
	envURLName, err := ctx.StringFlag("env-database-url-name")
	if err != nil {
		return db.CreateConnectionStringOptions{}, err
	}
	return db.CreateConnectionStringOptions{
		Profile:                profile,
		ClusterID:              common.clusterID,
		Database:               common.database,
		ReadOnly:               common.readOnly,
		ReadWrite:              common.readWrite,
		Admin:                  common.admin,
		Format:                 format,
		EnvPrefix:              envPrefix,
		EnvIncludeDatabaseURL:  envIncludeURL,
		EnvDatabaseURLVariable: envURLName,
	}, nil
}

func executeSQLOptions(ctx commandContext, profile *config.Profile) (db.ExecuteSQLOptions, error) {
	common, err := sqlCommonOptions(ctx)
	if err != nil {
		return db.ExecuteSQLOptions{}, err
	}
	sql, err := ctx.StringFlag("sql")
	if err != nil {
		return db.ExecuteSQLOptions{}, err
	}
	transport, err := ctx.StringFlag("transport")
	if err != nil {
		return db.ExecuteSQLOptions{}, err
	}
	return db.ExecuteSQLOptions{
		Profile:   profile,
		ClusterID: common.clusterID,
		Database:  common.database,
		SQL:       sql,
		ReadOnly:  common.readOnly,
		ReadWrite: common.readWrite,
		Admin:     common.admin,
		Transport: transport,
	}, nil
}

func downloadExportedDataOptions(ctx commandContext, profile *config.Profile) (db.DownloadExportedDataOptions, error) {
	clusterID, err := ctx.StringFlag("db-cluster-id")
	if err != nil {
		return db.DownloadExportedDataOptions{}, err
	}
	exportID, err := ctx.StringFlag("export-id")
	if err != nil {
		return db.DownloadExportedDataOptions{}, err
	}
	outputPath, err := ctx.StringFlag("output-path")
	if err != nil {
		return db.DownloadExportedDataOptions{}, err
	}
	concurrency, err := ctx.Int32Flag("concurrency")
	if err != nil {
		return db.DownloadExportedDataOptions{}, err
	}
	return db.DownloadExportedDataOptions{
		Profile:     profile,
		ClusterID:   clusterID,
		ExportID:    exportID,
		OutputPath:  outputPath,
		Concurrency: concurrency,
	}, nil
}

type sqlCommon struct {
	clusterID string
	database  string
	readOnly  bool
	readWrite bool
	admin     bool
}

func sqlCommonOptions(ctx commandContext) (sqlCommon, error) {
	clusterID, err := ctx.StringFlag("db-cluster-id")
	if err != nil {
		return sqlCommon{}, err
	}
	database, err := ctx.StringFlag("database")
	if err != nil {
		return sqlCommon{}, err
	}
	readOnly, err := ctx.BoolFlag("read-only")
	if err != nil {
		return sqlCommon{}, err
	}
	readWrite, err := ctx.BoolFlag("read-write")
	if err != nil {
		return sqlCommon{}, err
	}
	admin, err := ctx.BoolFlag("admin")
	if err != nil {
		return sqlCommon{}, err
	}
	return sqlCommon{
		clusterID: clusterID,
		database:  database,
		readOnly:  readOnly,
		readWrite: readWrite,
		admin:     admin,
	}, nil
}

func newFSCommand(info version.Info) *cobra.Command {
	cmd := newParentCommand("fs", "Manage TiDB Cloud Filesystem — serverless, distributed POSIX-compatible file systems.", info)
	commands := []*cobra.Command{
		newFSCreateFileSystemCommand(info),
		newFSDeleteFileSystemCommand(info),
		newFSListFileSystemsCommand(info),
		newFSListRegionsCommand(info),
		newFSDescribeFileSystemCommand(info),
		newFSDescribeFileSystemExtractConfigurationCommand(info),
		newFSUpdateFileSystemExtractConfigurationCommand(info),
		newFSDescribeFileSystemEmbeddingConfigurationCommand(info),
		newFSUpdateFileSystemEmbeddingConfigurationCommand(info),
		newFSImportFileSystemTokenCommand(info),
		newFSGenerateFileSystemTokenCommand(info),
		newFSGenerateFileSystemScopedTokenCommand(info),
		newFSListFileSystemTokensCommand(info),
		newFSListFileSystemEventsCommand(info),
		newFSCreateFileSystemBackupCommand(info),
		newFSListFileSystemBackupsCommand(info),
		newFSDescribeFileSystemBackupCommand(info),
		newFSDeleteFileSystemBackupCommand(info),
		newFSRestoreFileSystemBackupCommand(info),
		newFSListFileSystemRestoresCommand(info),
		newFSDescribeFileSystemRestoreCommand(info),
		newFSDescribeFileSystemBackupSettingCommand(info),
		newFSUpdateFileSystemBackupSettingCommand(info),
		newFSClearFileSystemBackupSettingCommand(info),
		newFSEnableFileSystemTokenCommand(info),
		newFSDisableFileSystemTokenCommand(info),
		newFSDeleteFileSystemTokenCommand(info),
		newFSRefreshFileSystemTokenCommand(info),
		newFSCheckFileSystemCommand(info),
		newFSCopyFileCommand(info),
		newFSReadFileCommand(info),
		newFSListFilesCommand(info),
		newFSDescribeFileCommand(info),
		newFSMoveFileCommand(info),
		newFSDeleteFileCommand(info),
		newFSCreateDirectoryCommand(info),
		newFSChmodFileCommand(info),
		newFSSymlinkFileCommand(info),
		newFSHardlinkFileCommand(info),
		newFSSearchFileContentCommand(info),
		newFSFindFilesCommand(info),
		newFSCreateLayerCommand(info),
		newFSListLayersCommand(info),
		newFSForkLayerCommand(info),
		newFSDescribeLayerCommand(info),
		newFSDeleteLayerCommand(info),
		newFSMergeLayerCommand(info),
		newFSPackFileSystemCommand(info),
		newFSUnpackFileSystemCommand(info),
		newFSMountFileSystemCommand(info),
		newFSDrainFileSystemCommand(info),
		newFSUnmountFileSystemCommand(info),
	}
	tokenCommands := []string{"generate-file-system-token", "generate-file-system-scoped-token", "list-file-system-tokens", "enable-file-system-token", "disable-file-system-token", "delete-file-system-token", "refresh-file-system-token"}
	selectorExclusions := append([]string{
		"create-file-system", "list-file-systems", "list-regions", "describe-file-system", "delete-file-system", "import-file-system-token", "drain-file-system", "unmount-file-system",
		"describe-file-system-extract-configuration", "update-file-system-extract-configuration",
		"describe-file-system-embedding-configuration", "update-file-system-embedding-configuration",
		"list-file-system-events",
		"create-file-system-backup", "list-file-system-backups", "describe-file-system-backup", "delete-file-system-backup",
		"restore-file-system-backup", "list-file-system-restores", "describe-file-system-restore",
		"describe-file-system-backup-setting", "update-file-system-backup-setting", "clear-file-system-backup-setting",
	}, tokenCommands...)
	addFSSelectorFlags(commands, selectorExclusions...)
	addFSAuthFlags(commands,
		"create-file-system",
		"list-regions",
		"list-file-systems",
		"describe-file-system",
		"delete-file-system",
		"import-file-system-token",
		"drain-file-system",
		"unmount-file-system",
		"generate-file-system-token",
		"generate-file-system-scoped-token",
		"list-file-system-tokens",
		"enable-file-system-token",
		"disable-file-system-token",
		"delete-file-system-token",
		"refresh-file-system-token",
		"describe-file-system-extract-configuration",
		"update-file-system-extract-configuration",
		"describe-file-system-embedding-configuration",
		"update-file-system-embedding-configuration",
		"list-file-system-events",
		"create-file-system-backup",
		"list-file-system-backups",
		"describe-file-system-backup",
		"delete-file-system-backup",
		"restore-file-system-backup",
		"list-file-system-restores",
		"describe-file-system-restore",
		"describe-file-system-backup-setting",
		"update-file-system-backup-setting",
		"clear-file-system-backup-setting",
	)
	cmd.AddCommand(commands...)
	return cmd
}

func newFSGenerateFileSystemTokenCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use: "generate-file-system-token", Short: "Generate an owner token for one file system.", Mutation: mutatingCommand, Permission: authz.FSTokenGenerate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsTokenTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsGenerateTokenOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.Generate(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsTokenTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsGenerateTokenOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunGenerate(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID that owns the generated token. Owner token generation requires TiDB Cloud API credentials.")
	cmd.Flags().String("token-name", "", "An operational name for the token (maximum 64 bytes).")
	cmd.Flags().Duration("ttl", 0, "Token lifetime as a positive duration of whole seconds, up to 365 days.")
	cmd.Flags().Bool("no-expiration", false, "Generate an owner token without an expiry.")
	cmd.Flags().Bool("store-locally", false, "Select and store the generated token in this profile's local credentials.")
	cmd.Flags().Bool("replace", false, "Replace the selected local token; the previous remote token remains active.")
	markUsageRequired(cmd, "file-system-id", "token-name")
	return cmd
}

func newFSGenerateFileSystemScopedTokenCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use: "generate-file-system-scoped-token", Short: "Generate a path-and-operation-limited token using an owner token.", Mutation: mutatingCommand, Permission: authz.FSTokenIssueScoped,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsTokenLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsGenerateScopedTokenOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.GenerateScoped(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsTokenLocalServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsGenerateScopedTokenOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunGenerateScoped(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "Optional file system ID assertion; required when using a locally stored owner token.")
	cmd.Flags().String("fs-token", "", "Owner file system token. Default: TI_FS_TOKEN, then the selected local credential.")
	cmd.Flags().String("subject", "", "Optional server-side audit label (maximum 64 bytes).")
	cmd.Flags().Duration("ttl", 0, "Scoped token lifetime as a positive duration of whole seconds.")
	cmd.Flags().StringArray("allow", nil, "Allowed path prefix and operations as <prefix>:<ops>; repeatable. Operations: read,list,search,write,delete.")
	cmd.Flags().Bool("store-locally", false, "Select and store the generated scoped token in this profile's local credentials.")
	cmd.Flags().Bool("replace", false, "Replace the selected local token; the previous remote token remains active.")
	markUsageRequired(cmd, "ttl", "allow")
	return cmd
}

func newFSListFileSystemTokensCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use: "list-file-system-tokens", Short: "List token metadata for one file system.", Mutation: readOnlyCommand, Permission: authz.FSTokenList,
		Run: func(ctx commandContext) (any, error) {
			token, err := ctx.StringFlag("fs-token")
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTokenManagementServiceAndProfile(ctx, token, ctx.FlagChanged("fs-token"))
			if err != nil {
				return nil, err
			}
			fileSystemID, err := ctx.StringFlag("file-system-id")
			if err != nil {
				return nil, err
			}
			offset, err := ctx.Int32Flag("offset")
			if err != nil {
				return nil, err
			}
			limit, err := ctx.Int32Flag("limit")
			if err != nil {
				return nil, err
			}
			includeExpired, err := ctx.BoolFlag("include-expired")
			if err != nil {
				return nil, err
			}
			regionOverride, err := fsExplicitRegionOverride(ctx)
			if err != nil {
				return nil, err
			}
			return service.List(ctx.cmd.Context(), tokenmgmt.ListOptions{Profile: profile, FileSystemID: fileSystemID, Token: token, TokenExplicit: ctx.FlagChanged("fs-token"), Offset: int(offset), Limit: int(limit), IncludeExpired: includeExpired, RegionOverride: regionOverride})
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID whose tokens are listed. Required with TiDB Cloud API credentials; optional with an owner FS token.")
	cmd.Flags().String("fs-token", "", "Optional owner FS token. Default: TI_FS_TOKEN; otherwise TiDB Cloud API keys are used.")
	cmd.Flags().Bool("include-expired", false, "Include expired token metadata.")
	cmd.Flags().Int32("offset", 0, "The zero-based token offset.")
	cmd.Flags().Int32("limit", tokenmgmt.DefaultListLimit, "The maximum number of tokens to return (maximum 200).")
	return cmd
}

func newFSListFileSystemEventsCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-file-system-events",
		Short:      "List change events for one file system, newest first.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVolumeEventRead,
		Run: func(ctx commandContext) (any, error) {
			// The change log authorizes on the TiDB Cloud key pair, not on a file
			// system token, so this is a control-plane read from ti's point of view.
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsListEventsOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.ListEvents(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID whose change log is read. Requires TiDB Cloud API credentials.")
	cmd.Flags().StringArray("type", nil, "Event type filter; repeat the flag or separate values with commas. Default: every type.")
	cmd.Flags().String("status", "", "Outcome filter: started, succeeded, failed, cancelled or skipped.")
	cmd.Flags().String("author", "", "Exact recorded author, for example user@example.com.")
	cmd.Flags().String("author-contains", "", "Case-insensitive substring of the recorded author.")
	cmd.Flags().Int32("limit", 0, "Page size (maximum 200). Default: the server's 50.")
	cmd.Flags().Int64("before-id", 0, "Read the page older than this event ID.")
	cmd.Flags().Bool("all", false, "Follow next_before_id and return the whole matching log.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
}

func fsListEventsOptions(ctx commandContext, profile *config.Profile) (tifs.ListEventsOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	rawTypes, err := ctx.StringArrayFlag("type")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	var types []string
	for _, raw := range rawTypes {
		for _, part := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				types = append(types, trimmed)
			}
		}
	}
	if ctx.FlagChanged("type") && len(types) == 0 {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_filter_invalid", "usage", 2, "--type must name at least one event type")
	}
	status, err := ctx.StringFlag("status")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	status = strings.TrimSpace(status)
	if ctx.FlagChanged("status") && status == "" {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_filter_invalid", "usage", 2, "--status must not be empty")
	}
	if status != "" && !fsEventStatusKnown(status) {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_filter_invalid", "usage", 2, "--status must be one of started, succeeded, failed, cancelled, skipped")
	}
	author, err := ctx.StringFlag("author")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	author = strings.TrimSpace(author)
	if ctx.FlagChanged("author") && author == "" {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_filter_invalid", "usage", 2, "--author must not be empty")
	}
	authorContains, err := ctx.StringFlag("author-contains")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	authorContains = strings.TrimSpace(authorContains)
	if ctx.FlagChanged("author-contains") && authorContains == "" {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_filter_invalid", "usage", 2, "--author-contains must not be empty")
	}
	limit, err := ctx.Int32Flag("limit")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	if limit < 0 || int(limit) > tifs.MaxEventPageSize {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_limit_invalid", "usage", 2, "--limit must be between 0 and 200")
	}
	beforeID, err := ctx.Int64Flag("before-id")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	if beforeID < 0 {
		return tifs.ListEventsOptions{}, apperr.New("fs.event_cursor_invalid", "usage", 2, "--before-id must be a non-negative event ID")
	}
	all, err := ctx.BoolFlag("all")
	if err != nil {
		return tifs.ListEventsOptions{}, err
	}
	return tifs.ListEventsOptions{
		Profile:        profile,
		FileSystemID:   strings.TrimSpace(fileSystemID),
		Types:          types,
		Status:         status,
		Author:         author,
		AuthorContains: authorContains,
		Limit:          int(limit),
		BeforeID:       uint64(beforeID),
		All:            all,
	}, nil
}

func fsEventStatusKnown(status string) bool {
	switch status {
	case "started", "succeeded", "failed", "cancelled", "skipped":
		return true
	default:
		return false
	}
}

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
	cmd.Flags().Int32("limit", 0, "Page size (1-100). Default: the server's 20.")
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
			"Use --display-name and --label to name it; without them the backend assigns a display name. Do not write to the restored file system until the restore reports ready: the target is active before the worker fences it, and an early write can fail the job. A restore never merges an archive into live data, and a deleted source file system's backup stays restorable. " +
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
	cmd.Flags().String("display-name", "", "Display name for the file system the restore creates. Default: the backend-assigned name.")
	cmd.Flags().StringArray("label", nil, "Organization-visible metadata label for the created file system, in key=value form. Repeat up to 30 times.")
	cmd.Flags().Bool("wait", false, "Wait until the restore is ready, failed or rolled back (up to 30 minutes) before returning.")
	markUsageRequired(cmd, "file-system-id", "backup-id")
	return cmd
}

func newFSListFileSystemRestoresCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-file-system-restores",
		Short:      "List the restores of one file system backup, newest first.",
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
	cmd.Flags().String("backup-id", "", "The backup whose restores are listed.")
	markUsageRequired(cmd, "file-system-id", "backup-id")
	return cmd
}

func newFSDescribeFileSystemRestoreCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system-restore",
		Short:      "Describe one restore of a file system backup.",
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
	cmd.Flags().String("backup-id", "", "The backup that owns the restore.")
	cmd.Flags().String("restore-id", "", "The restore ID, as reported by restore-file-system-backup or list-file-system-restores.")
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
	cmd.Flags().Int32("retention-days", 0, "How many days a backup created after this call is kept (1-180).")
	markUsageRequired(cmd, "file-system-id", "retention-days")
	return cmd
}

func newFSClearFileSystemBackupSettingCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:   "clear-file-system-backup-setting",
		Short: "Clear the stored backup setting of one file system.",
		Long: "Clear the stored backup setting of one file system, so every group falls back to its built-in default. Clearing is not the same as storing the current default: " +
			"a default that changes later does not change a stored value, and is exactly what a cleared setting follows again.",
		Mutation:   mutatingCommand,
		Permission: authz.FSBackupSettingDelete,
		Run: func(ctx commandContext) (any, error) {
			opts, err := fsClearFileSystemBackupSettingOptions(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts.Profile = profile
			return service.ClearFileSystemBackupSetting(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			opts, err := fsClearFileSystemBackupSettingOptions(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts.Profile = profile
			return service.DryRunClearFileSystemBackupSetting(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system whose backup setting is cleared. Requires TiDB Cloud API credentials.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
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
	return tifs.CreateFileSystemBackupOptions{FileSystemID: fileSystemID, Wait: wait}, nil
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
	if limit < 0 || limit > 100 || (limit == 0 && ctx.FlagChanged("limit")) {
		return tifs.ListFileSystemBackupsOptions{}, apperr.New("fs.backup_limit_invalid", "usage", 2, "--limit must be between 1 and 100; omit it for the server default of 20")
	}
	beforeRaw, err := ctx.StringFlag("before")
	if err != nil {
		return tifs.ListFileSystemBackupsOptions{}, err
	}
	var before time.Time
	if trimmed := strings.TrimSpace(beforeRaw); trimmed != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, trimmed)
		if parseErr != nil {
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
	if strings.TrimSpace(confirm) == "" {
		return tifs.DeleteFileSystemBackupOptions{}, apperr.New("fs.missing_backup_confirmation", "usage", 2, "--confirm-backup-id is required for delete-file-system-backup; repeat the backup ID exactly, because a deleted archive has no recovery period")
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

func fsClearFileSystemBackupSettingOptions(ctx commandContext) (tifs.ClearFileSystemBackupSettingOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.ClearFileSystemBackupSettingOptions{}, err
	}
	return tifs.ClearFileSystemBackupSettingOptions{FileSystemID: fileSystemID}, nil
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
	retentionDays, err := ctx.Int32Flag("retention-days")
	if err != nil {
		return tifs.UpdateFileSystemBackupSettingOptions{}, err
	}
	if retentionDays < 1 || retentionDays > 180 {
		return tifs.UpdateFileSystemBackupSettingOptions{}, apperr.New("fs.backup_retention_invalid", "usage", 2, "--retention-days must be between 1 and 180")
	}
	return tifs.UpdateFileSystemBackupSettingOptions{FileSystemID: fileSystemID, RetentionDays: int(retentionDays)}, nil
}

func newFSEnableFileSystemTokenCommand(info version.Info) *cobra.Command {
	return newFSTokenMutationCommand("enable-file-system-token", "Enable a disabled file system token.", "enable_file_system_token", http.MethodPost, "/v1/tokens/<token-id>/activate", authz.FSTokenEnable, false, info)
}

func newFSDisableFileSystemTokenCommand(info version.Info) *cobra.Command {
	return newFSTokenMutationCommand("disable-file-system-token", "Disable an active file system token.", "disable_file_system_token", http.MethodPost, "/v1/tokens/<token-id>/deactivate", authz.FSTokenDisable, true, info)
}

func newFSDeleteFileSystemTokenCommand(info version.Info) *cobra.Command {
	return newFSTokenMutationCommand("delete-file-system-token", "Permanently revoke a file system token.", "delete_file_system_token", http.MethodDelete, "/v1/tokens/<token-id>", authz.FSTokenDelete, true, info)
}

func newFSTokenMutationCommand(use, short, operation, method, path string, permission authz.Permission, mountGuard bool, info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use: use, Short: short, Mutation: mutatingCommand, Permission: permission,
		Run: func(ctx commandContext) (any, error) {
			token, err := ctx.StringFlag("fs-token")
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTokenManagementServiceAndProfile(ctx, token, ctx.FlagChanged("fs-token"))
			if err != nil {
				return nil, err
			}
			opts, err := fsTokenMutationOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			switch permission {
			case authz.FSTokenEnable:
				return service.Enable(ctx.cmd.Context(), opts)
			case authz.FSTokenDisable:
				return service.Disable(ctx.cmd.Context(), opts)
			case authz.FSTokenDelete:
				return service.Delete(ctx.cmd.Context(), opts)
			default:
				panic("unsupported FS token mutation")
			}
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			token, err := ctx.StringFlag("fs-token")
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTokenManagementServiceAndProfile(ctx, token, ctx.FlagChanged("fs-token"))
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsTokenMutationOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunMutation(ctx.cmd.Context(), ctx.CommandPath(), operation, method, path, opts, permission, mountGuard)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID that owns the token. Required with TiDB Cloud API credentials; optional with an owner FS token.")
	cmd.Flags().String("token-id", "", "The immutable token ID.")
	cmd.Flags().String("fs-token", "", "Optional owner FS token. Default: TI_FS_TOKEN; otherwise TiDB Cloud API keys are used.")
	markUsageRequired(cmd, "token-id")
	return cmd
}

func newFSRefreshFileSystemTokenCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use: "refresh-file-system-token", Short: "Rotate the supplied file system token and return its new plaintext once.", Mutation: mutatingCommand, Permission: authz.FSTokenRefresh,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsTokenLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsRefreshTokenOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.Refresh(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsTokenLocalServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsRefreshTokenOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts.DryRun = true
			return service.DryRunRefresh(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "Optional file system ID assertion; required when using a locally stored token.")
	cmd.Flags().String("fs-token", "", "Current file system token. Default: TI_FS_TOKEN, then the selected local credential.")
	cmd.Flags().Duration("ttl", 0, "Optional new lifetime as a positive duration of whole seconds, up to 365 days.")
	cmd.Flags().Duration("grace", 0, "Optional rotation grace window: keep the superseded token valid for this long, up to 24h. Clamped by the server to the replaced token's own remaining lifetime.")
	return cmd
}

func fsGenerateTokenOptions(ctx commandContext, profile *config.Profile) (tokenmgmt.GenerateOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tokenmgmt.GenerateOptions{}, err
	}
	tokenName, err := ctx.StringFlag("token-name")
	if err != nil {
		return tokenmgmt.GenerateOptions{}, err
	}
	noExpiration, err := ctx.BoolFlag("no-expiration")
	if err != nil {
		return tokenmgmt.GenerateOptions{}, err
	}
	storeLocally, err := ctx.BoolFlag("store-locally")
	if err != nil {
		return tokenmgmt.GenerateOptions{}, err
	}
	replace, err := ctx.BoolFlag("replace")
	if err != nil {
		return tokenmgmt.GenerateOptions{}, err
	}
	var ttl *time.Duration
	if ctx.FlagChanged("ttl") {
		value, err := ctx.DurationFlag("ttl")
		if err != nil {
			return tokenmgmt.GenerateOptions{}, err
		}
		ttl = &value
	}
	regionOverride, err := fsExplicitRegionOverride(ctx)
	if err != nil {
		return tokenmgmt.GenerateOptions{}, err
	}
	return tokenmgmt.GenerateOptions{Profile: profile, FileSystemID: fileSystemID, TokenName: tokenName, TTL: ttl, NoExpiration: noExpiration, StoreLocally: storeLocally, Replace: replace, RegionOverride: regionOverride}, nil
}

func fsRefreshTokenGrace(ctx commandContext) (*time.Duration, error) {
	if !ctx.FlagChanged("grace") {
		return nil, nil
	}
	grace, err := ctx.DurationFlag("grace")
	if err != nil {
		return nil, err
	}
	return &grace, nil
}

func fsGenerateScopedTokenOptions(ctx commandContext, profile *config.Profile) (tokenmgmt.GenerateScopedOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	token, err := ctx.StringFlag("fs-token")
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	subject, err := ctx.StringFlag("subject")
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	allows, err := ctx.StringArrayFlag("allow")
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	storeLocally, err := ctx.BoolFlag("store-locally")
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	replace, err := ctx.BoolFlag("replace")
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	var ttl *time.Duration
	if ctx.FlagChanged("ttl") {
		value, err := ctx.DurationFlag("ttl")
		if err != nil {
			return tokenmgmt.GenerateScopedOptions{}, err
		}
		ttl = &value
	}
	regionOverride, err := fsExplicitRegionOverride(ctx)
	if err != nil {
		return tokenmgmt.GenerateScopedOptions{}, err
	}
	return tokenmgmt.GenerateScopedOptions{Profile: profile, FileSystemID: fileSystemID, Token: token, TokenExplicit: ctx.FlagChanged("fs-token"), Subject: subject, TTL: ttl, Allows: allows, StoreLocally: storeLocally, Replace: replace, RegionOverride: regionOverride}, nil
}

func fsTokenMutationOptions(ctx commandContext, profile *config.Profile) (tokenmgmt.MutationOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tokenmgmt.MutationOptions{}, err
	}
	tokenID, err := ctx.StringFlag("token-id")
	if err != nil {
		return tokenmgmt.MutationOptions{}, err
	}
	token, err := ctx.StringFlag("fs-token")
	if err != nil {
		return tokenmgmt.MutationOptions{}, err
	}
	regionOverride, err := fsExplicitRegionOverride(ctx)
	if err != nil {
		return tokenmgmt.MutationOptions{}, err
	}
	return tokenmgmt.MutationOptions{Profile: profile, FileSystemID: fileSystemID, TokenID: tokenID, Token: token, TokenExplicit: ctx.FlagChanged("fs-token"), RegionOverride: regionOverride}, nil
}

func fsRefreshTokenOptions(ctx commandContext, profile *config.Profile) (tokenmgmt.RefreshOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tokenmgmt.RefreshOptions{}, err
	}
	token, err := ctx.StringFlag("fs-token")
	if err != nil {
		return tokenmgmt.RefreshOptions{}, err
	}
	var ttl *time.Duration
	if ctx.FlagChanged("ttl") {
		value, err := ctx.DurationFlag("ttl")
		if err != nil {
			return tokenmgmt.RefreshOptions{}, err
		}
		ttl = &value
	}
	grace, err := fsRefreshTokenGrace(ctx)
	if err != nil {
		return tokenmgmt.RefreshOptions{}, err
	}
	regionOverride, err := fsExplicitRegionOverride(ctx)
	if err != nil {
		return tokenmgmt.RefreshOptions{}, err
	}
	return tokenmgmt.RefreshOptions{Profile: profile, FileSystemID: fileSystemID, Token: token, TokenExplicit: ctx.FlagChanged("fs-token"), RegionOverride: regionOverride, TTL: ttl, Grace: grace}, nil
}

func fsExplicitRegionOverride(ctx commandContext) (string, error) {
	if flag := ctx.cmd.Flag("region"); flag != nil && flag.Changed {
		return strings.TrimSpace(flag.Value.String()), nil
	}
	value, _, _, err := envcompat.ResolveNames(nil, "TI_REGION_CODE", envcompat.LegacyNameFor("TI_REGION_CODE"))
	return strings.TrimSpace(value), err
}

func addFSSelectorFlags(commands []*cobra.Command, excluded ...string) {
	skip := make(map[string]struct{}, len(excluded))
	for _, name := range excluded {
		skip[name] = struct{}{}
	}
	for _, command := range commands {
		if _, ok := skip[command.Name()]; ok {
			continue
		}
		if command.Flags().Lookup("file-system-id") == nil {
			command.Flags().String("file-system-id", "", "The file system ID. Can also be supplied through TI_FS_FILE_SYSTEM_ID or derived from an explicitly supplied FS token.")
		}
	}
}

func addFSAuthFlags(commands []*cobra.Command, excluded ...string) {
	skip := make(map[string]struct{}, len(excluded))
	for _, name := range excluded {
		skip[name] = struct{}{}
	}
	for _, command := range commands {
		if _, ok := skip[command.Name()]; ok {
			continue
		}
		if command.Flags().Lookup("fs-token") == nil {
			command.Flags().String("fs-token", "", "File system user token. Default: value taken from the TI_FS_TOKEN environment variable if not provided.")
		}
	}
}

func newFSCreateFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-file-system",
		Short:      "Create a TiDB Cloud Filesystem.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVolumeCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			if err := fscred.MigrateNameRegistry(profile.HomeDir, profile); err != nil {
				return nil, err
			}
			opts, err := fsCreateFileSystemOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.CreateFileSystem(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsCreateFileSystemOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunCreateFileSystem(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("display-name", "", "Organization-visible file system display name. It is metadata, not a resource selector.")
	cmd.Flags().StringArray("label", nil, "Organization-visible metadata label in key=value form. Repeat up to 30 times; do not store secrets.")
	cmd.Flags().Bool("wait", false, "Wait until the created file system is active.")
	return cmd
}

func newFSListFileSystemsCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-file-systems",
		Short:      "List remote file systems in the selected region. (preview)",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVolumeRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			displayName, label, err := fsListFileSystemFilters(ctx)
			if err != nil {
				return nil, err
			}
			return service.ListFileSystems(ctx.cmd.Context(), tifs.ListFileSystemsOptions{Profile: profile, DisplayName: displayName, Label: label})
		},
	}, info)
	cmd.Flags().String("display-name", "", "Filter by a substring of the effective display name.")
	cmd.Flags().StringArray("label", nil, "Filter by one exact organization-visible label in key=value form.")
	return cmd
}

func newFSListRegionsCommand(info version.Info) *cobra.Command {
	return newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-regions",
		Short:      "List the TiDB Cloud Filesystem regions published by the backend.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSRegionRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			return service.ListRegions(ctx.cmd.Context(), profile)
		},
	}, info)
}

func newFSDescribeFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system",
		Short:      "Describe an existing file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVolumeRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			fileSystemID, err := ctx.StringFlag("file-system-id")
			if err != nil {
				return nil, err
			}
			return service.DescribeFileSystem(ctx.cmd.Context(), profile, fileSystemID)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. Describing a file system requires TiDB Cloud API credentials.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
}

func newFSDescribeFileSystemExtractConfigurationCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system-extract-configuration",
		Short:      "Describe media extraction configuration for a file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSExtractConfigRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAIConfigurationServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsDescribeExtractConfigurationOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.DescribeExtract(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. This command requires TiDB Cloud API credentials.")
	cmd.Flags().String("media-type", "", "Media type: image, audio, or video.")
	markUsageRequired(cmd, "file-system-id", "media-type")
	return cmd
}

func newFSUpdateFileSystemExtractConfigurationCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "update-file-system-extract-configuration",
		Short:      "Update media extraction configuration for a file system.",
		Long:       "Update media extraction configuration for a file system. Enabling or replacing a provider performs a real provider validation request that can incur a charge. If an update outcome is ambiguous, describe the configuration before retrying.",
		Mutation:   mutatingCommand,
		Permission: authz.FSExtractConfigUpdate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAIConfigurationServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsUpdateExtractConfigurationOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.UpdateExtract(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsAIConfigurationServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsUpdateExtractConfigurationOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunUpdateExtract(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. This command requires TiDB Cloud API credentials.")
	cmd.Flags().String("media-type", "", "Media type: image, audio, or video.")
	cmd.Flags().Bool("enabled", false, "Enable or disable extraction. An explicit true or false value is required when this option is used.")
	requireExplicitBoolValue(cmd, "enabled")
	cmd.Flags().String("provider-api-base", "", "HTTPS base URL for the extraction provider API.")
	cmd.Flags().String("provider-model", "", "Model name accepted by the extraction provider.")
	cmd.Flags().String("provider-protocol", "", "Provider protocol: openai, or qwen-asr for audio.")
	cmd.Flags().String("prompt", "", "Extraction prompt. Pass an empty value to restore the backend default prompt.")
	markUsageRequired(cmd, "file-system-id", "media-type")
	return cmd
}

func newFSDescribeFileSystemEmbeddingConfigurationCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file-system-embedding-configuration",
		Short:      "Describe embedding configuration for a file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSEmbeddingConfigRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAIConfigurationServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsDescribeEmbeddingConfigurationOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.DescribeEmbedding(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. This command requires TiDB Cloud API credentials.")
	markUsageRequired(cmd, "file-system-id")
	return cmd
}

func newFSUpdateFileSystemEmbeddingConfigurationCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "update-file-system-embedding-configuration",
		Short:      "Replace embedding configuration for a file system.",
		Long:       "Replace embedding configuration for a file system. Enabling a provider performs a real provider validation request that can incur a charge. If an update outcome is ambiguous, describe the configuration before retrying.",
		Mutation:   mutatingCommand,
		Permission: authz.FSEmbeddingConfigUpdate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAIConfigurationServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsUpdateEmbeddingConfigurationOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.UpdateEmbedding(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsAIConfigurationServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsUpdateEmbeddingConfigurationOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunUpdateEmbedding(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. This command requires TiDB Cloud API credentials.")
	cmd.Flags().Bool("enabled", false, "Enable or disable app-managed embedding. An explicit true or false value is required.")
	requireExplicitBoolValue(cmd, "enabled")
	cmd.Flags().String("provider-api-base", "", "HTTPS base URL for an OpenAI-compatible embedding API.")
	cmd.Flags().String("provider-model", "", "Embedding model name. The provider must return 1024 dimensions.")
	markUsageRequired(cmd, "file-system-id", "enabled")
	return cmd
}

func newFSDeleteFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:   "delete-file-system",
		Short: "Delete a file system from TiDB Cloud.",
		Long: "Delete a file system from TiDB Cloud. Deletion is asynchronous and irreversible: the backend keeps no recovery period, so the command requires " +
			"--confirm-file-system-name to repeat the target file system display name exactly. Read it with ti fs describe-file-system first.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVolumeDelete,
		Run: func(ctx commandContext) (any, error) {
			confirmName, err := fsDeleteFileSystemConfirmation(ctx)
			if err != nil {
				return nil, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			fileSystemID, err := ctx.StringFlag("file-system-id")
			if err != nil {
				return nil, err
			}
			return service.DeleteFileSystem(ctx.cmd.Context(), tifs.DeleteFileSystemOptions{
				Profile:               profile,
				FileSystemID:          fileSystemID,
				ConfirmFileSystemName: confirmName,
			})
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			confirmName, err := fsDeleteFileSystemConfirmation(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			service, profile, err := fsTIServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			fileSystemID, err := ctx.StringFlag("file-system-id")
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunDeleteFileSystem(ctx.cmd.Context(), ctx.CommandPath(), tifs.DeleteFileSystemOptions{
				Profile:               profile,
				FileSystemID:          fileSystemID,
				ConfirmFileSystemName: confirmName,
			})
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. FS tokens cannot select or authorize file system deletion.")
	cmd.Flags().String("confirm-file-system-name", "", "The target file system display name. The value must match the remote display name exactly; deletion is irreversible.")
	markUsageRequired(cmd, "file-system-id", "confirm-file-system-name")
	return cmd
}

// fsDeleteFileSystemConfirmation enforces the explicit ID and confirmation
// requirements before profile and credential loading, so missing flags are
// usage errors instead of authentication errors.
func fsDeleteFileSystemConfirmation(ctx commandContext) (string, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return "", err
	}
	confirmName, err := ctx.StringFlag("confirm-file-system-name")
	if err != nil {
		return "", err
	}
	if err := tifs.ValidateDeleteFileSystemInputs(fileSystemID, confirmName); err != nil {
		return "", err
	}
	return confirmName, nil
}

func newFSImportFileSystemTokenCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "import-file-system-token",
		Short:      "Import an existing file system token into local credentials.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVolumeRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsImportTokenOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.ImportFileSystemToken(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsImportTokenOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunImportFileSystemToken(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "Optional file system ID assertion; it must match the verified token.")
	cmd.Flags().String("fs-token", "", "File system token. Prefer TI_FS_TOKEN or --from-file to avoid exposing it in process arguments.")
	cmd.Flags().String("from-file", "", "Read the file system token from an owner-only file, or use - for stdin.")
	cmd.Flags().Bool("replace", false, "Replace an existing local token for the same file system after validation.")
	return cmd
}

func newFSCheckFileSystemCommand(info version.Info) *cobra.Command {
	return newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "check-file-system",
		Short:      "Check file system health.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVolumeRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			return service.CheckFileSystem(ctx.cmd.Context(), tifs.CheckFileSystemOptions{
				Profile: profile,
			})
		},
	}, info)
}

func newFSCopyFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "copy-file",
		Aliases:    []string{"cp"},
		Short:      "Copy files.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsCopyFileOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			if opts.ToStdout {
				if opts.FromRemote == "" {
					return nil, apperr.New("fs.invalid_copy_flags", "usage", 2, "--to-stdout requires --from-remote")
				}
				// The stdout path returns before CopyFile, so the shared route
				// validation has to run here too: otherwise a second destination or
				// a second source is silently ignored on this path.
				if err := tifs.ValidateDrive9CopyRoute(opts); err != nil {
					return nil, err
				}
				data, err := service.ReadFile(ctx.cmd.Context(), tifs.ReadFileOptions{Profile: profile, Path: opts.FromRemote})
				if err != nil {
					return nil, err
				}
				return outputpkg.Raw{Bytes: data}, nil
			}
			return service.CopyFile(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("from-local", "", "The local source path.")
	cmd.Flags().String("from-remote", "", "The source path in the TiDB Cloud file system.")
	cmd.Flags().String("to-local", "", "The local destination path.")
	cmd.Flags().String("to-remote", "", "The destination path in the TiDB Cloud file system.")
	cmd.Flags().Bool("from-stdin", false, "Read from stdin and write to --to-remote.")
	cmd.Flags().Bool("to-stdout", false, "Write --from-remote to stdout.")
	cmd.Flags().Bool("overwrite", false, "Replace an existing destination: an upload or a download overwrites it, and a server-side copy replaces it by moving a completed copy onto it.")
	cmd.Flags().Bool("create-parents", false, "Create missing local parent directories when copying from a TiDB Cloud file system.")
	cmd.Flags().Bool("append", false, "Append a local file content to a file in the TiDB Cloud file system.")
	cmd.Flags().Bool("recursive", false, "Copy a directory tree recursively.")
	cmd.Flags().Bool("resume", false, "Resume an active copy operation.")
	cmd.Flags().String("layer-id", "", "Copy within the selected layer, including recursive copies. Incompatible with --append and --description.")
	cmd.Flags().StringArray("tag", nil, "Create tag(s) key=value for --to-remote operation; repeatable.")
	cmd.Flags().String("description", "", "The file description for --to-remote operation.")
	return cmd
}

func newFSReadFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "read-file",
		Aliases:    []string{"cat"},
		Short:      "Read a file from a specific file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			offset, err := ctx.Int64Flag("offset")
			if err != nil {
				return nil, err
			}
			length, err := ctx.Int64Flag("length")
			if err != nil {
				return nil, err
			}
			rangeSet := ctx.FlagChanged("offset") || ctx.FlagChanged("length")
			if ctx.FlagChanged("offset") != ctx.FlagChanged("length") {
				return nil, apperr.New("fs.invalid_range", "usage", 2, "--offset and --length must be provided together")
			}
			data, err := service.ReadFile(ctx.cmd.Context(), tifs.ReadFileOptions{
				Profile: profile,
				Path:    path,
				Range:   rangeSet,
				Offset:  offset,
				Length:  length,
			})
			if err != nil {
				return nil, err
			}
			return outputpkg.Raw{Bytes: data}, nil
		},
	}, info)
	cmd.Flags().String("path", "", "ti fs file path")
	cmd.Flags().Int64("offset", 0, "zero-based byte offset for a ranged read")
	cmd.Flags().Int64("length", 0, "byte length for a ranged read")
	markUsageRequired(cmd, "path")
	return cmd
}

func newFSListFilesCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-files",
		Aliases:    []string{"ls"},
		Short:      "List files in a specific file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			return service.ListFiles(ctx.cmd.Context(), tifs.ListFilesOptions{
				Profile: profile,
				Path:    path,
			})
		},
	}, info)
	cmd.Flags().String("path", "/", "File system directory path.")
	return cmd
}

func newFSDescribeFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-file",
		Aliases:    []string{"stat"},
		Short:      "Describe a file.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			return service.DescribeFile(ctx.cmd.Context(), tifs.DescribeFileOptions{
				Profile: profile,
				Path:    path,
			})
		},
	}, info)
	cmd.Flags().String("path", "", "File or directory path in the TiDB Cloud file system.")
	markUsageRequired(cmd, "path")
	return cmd
}

func newFSMoveFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "move-file",
		Aliases:    []string{"mv"},
		Short:      "Move a file to a new location on the file system.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			fromRemote, err := ctx.StringFlag("from-remote")
			if err != nil {
				return nil, err
			}
			toRemote, err := ctx.StringFlag("to-remote")
			if err != nil {
				return nil, err
			}
			overwrite, err := ctx.BoolFlag("overwrite")
			if err != nil {
				return nil, err
			}
			return service.MoveFile(ctx.cmd.Context(), tifs.MoveFileOptions{
				Profile:    profile,
				FromRemote: fromRemote,
				ToRemote:   toRemote,
				Overwrite:  overwrite,
			})
		},
	}, info)
	cmd.Flags().String("from-remote", "", "Source file path.")
	cmd.Flags().String("to-remote", "", "Destination file path.")
	cmd.Flags().Bool("overwrite", false, "Replace an existing destination file.")
	markUsageRequired(cmd, "from-remote", "to-remote")
	return cmd
}

func newFSDeleteFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "delete-file",
		Aliases:    []string{"rm"},
		Short:      "Delete a file.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			recursive, err := ctx.BoolFlag("recursive")
			if err != nil {
				return nil, err
			}
			return service.DeleteFile(ctx.cmd.Context(), tifs.DeleteFileOptions{
				Profile:   profile,
				Path:      path,
				Recursive: recursive,
			})
		},
	}, info)
	cmd.Flags().String("path", "", "File or directory path in the TiDB Cloud file system.")
	cmd.Flags().Bool("recursive", false, "Delete a directory recursively.")
	markUsageRequired(cmd, "path")
	return cmd
}

func newFSCreateDirectoryCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-directory",
		Aliases:    []string{"mkdir"},
		Short:      "Create a directory.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			mode, err := ctx.StringFlag("mode")
			if err != nil {
				return nil, err
			}
			return service.CreateDirectory(ctx.cmd.Context(), tifs.CreateDirectoryOptions{
				Profile: profile,
				Path:    path,
				Mode:    mode,
			})
		},
	}, info)
	cmd.Flags().String("path", "", "The file system path of the directory to create.")
	cmd.Flags().String("mode", "", "The directory mode as an octal value such as 0755.")
	markUsageRequired(cmd, "path")
	return cmd
}

func newFSChmodFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "chmod-file",
		Aliases:    []string{"chmod"},
		Short:      "Change file permissions.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			mode, err := ctx.StringFlag("mode")
			if err != nil {
				return nil, err
			}
			return service.ChmodFile(ctx.cmd.Context(), tifs.ChmodFileOptions{Profile: profile, Path: path, Mode: mode})
		},
	}, info)
	cmd.Flags().String("path", "", "File or directory path.")
	cmd.Flags().String("mode", "", "The permission mode as an octal value such as 0644.")
	markUsageRequired(cmd, "path", "mode")
	return cmd
}

func newFSSymlinkFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-symlink",
		Aliases:    []string{"symlink"},
		Short:      "Create a symbolic link.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			target, err := ctx.StringFlag("target")
			if err != nil {
				return nil, err
			}
			link, err := ctx.StringFlag("link-path")
			if err != nil {
				return nil, err
			}
			return service.SymlinkFile(ctx.cmd.Context(), tifs.SymlinkFileOptions{Profile: profile, Target: target, Link: link})
		},
	}, info)
	cmd.Flags().String("target", "", "The actual file path being linked to.")
	cmd.Flags().String("link-path", "", "The file path for the created symbolic link.")
	markUsageRequired(cmd, "target", "link-path")
	return cmd
}

func newFSHardlinkFileCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-hardlink",
		Aliases:    []string{"hardlink"},
		Short:      "Create hard link.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			source, err := ctx.StringFlag("source-path")
			if err != nil {
				return nil, err
			}
			link, err := ctx.StringFlag("link-path")
			if err != nil {
				return nil, err
			}
			return service.HardlinkFile(ctx.cmd.Context(), tifs.HardlinkFileOptions{Profile: profile, Source: source, Link: link})
		},
	}, info)
	cmd.Flags().String("source-path", "", "The existing file path in the TiDB Cloud file system.")
	cmd.Flags().String("link-path", "", "The file path for the hard link being created in the TiDB Cloud file system.")
	markUsageRequired(cmd, "source-path", "link-path")
	return cmd
}

func newFSSearchFileContentCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "search-file-content",
		Aliases:    []string{"grep"},
		Short:      "Search file content in a specific file system.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			path, err := ctx.StringFlag("path")
			if err != nil {
				return nil, err
			}
			pattern, err := ctx.StringFlag("pattern")
			if err != nil {
				return nil, err
			}
			limit, err := ctx.Int32Flag("limit")
			if err != nil {
				return nil, err
			}
			return service.SearchFileContent(ctx.cmd.Context(), tifs.SearchFileContentOptions{
				Profile: profile,
				Path:    path,
				Pattern: pattern,
				Limit:   limit,
			})
		},
	}, info)
	cmd.Flags().String("path", "/", "File path prefix to be searched.")
	cmd.Flags().String("pattern", "", "Content search matching pattern.")
	cmd.Flags().Int32("limit", 0, "Maximum number of search results; 0 uses the service default.")

	markUsageRequired(cmd, "pattern")
	return cmd
}

func newFSFindFilesCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "find-files",
		Aliases:    []string{"find"},
		Short:      "Find files using optional conditions.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsFindFilesOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.FindFiles(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("path", "/", "File path prefix.")
	cmd.Flags().String("file-name-pattern", "", "File name pattern filter, such as *.md.")
	cmd.Flags().String("resource-type", "", "Resource type filter: file or directory.")
	cmd.Flags().String("tag", "", "Tag filter.")

	cmd.Flags().String("newer", "", "Only return files newer than the filter.")
	cmd.Flags().String("older", "", "Only return files older than the filter.")
	cmd.Flags().Int64("min-size-bytes", 0, "Minimum file size in bytes.")
	cmd.Flags().Int64("max-size-bytes", 0, "Maximum file size in bytes.")
	cmd.Flags().Int32("limit", 0, "Maximum number of results; 0 uses the service default.")
	return cmd
}

func newFSCreateLayerCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-layer",
		Short:      "Create a file system layer. (preview)",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsCreateLayerOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.CreateLayer(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsCreateLayerOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			tags, ttl, err := tifs.LayerMetadata(opts.Tags, opts.TTL)
			if err != nil {
				return dryrun.Result{}, err
			}
			body := map[string]any{
				"base_root_path": opts.BaseRootPath,
				"name":           opts.LayerName,
				"tags":           tags,
				"ttl_seconds":    ttl,
				"actor_id":       opts.ActorID,
			}
			return service.DryRunLayerMutation(ctx.cmd.Context(), ctx.CommandPath(), "create_layer", "POST", "/v1/layers", body, profile, authz.FSFileWrite)
		},
	}, info)

	cmd.Flags().String("base-root-path", "", "Base root path in the TiDB Cloud file system.")
	cmd.Flags().String("layer-name", "", "The name of the layer.")
	cmd.Flags().StringArray("tag", nil, "Tag(s) for the layer, key=value; repeatable.")
	cmd.Flags().String("ttl", "", "Layer lifetime in seconds or as a duration (e.g. 1h).")
	cmd.Flags().String("actor-id", "", "Actor ID identifying the layer owner (for example, the agent name).")
	markUsageRequired(cmd, "base-root-path")
	return cmd
}

func newFSListLayersCommand(info version.Info) *cobra.Command {
	return newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-layers",
		Short:      "List file system layers for a specific file system. (preview)",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			return service.ListLayers(ctx.cmd.Context(), tifs.ListLayersOptions{Profile: profile})
		},
	}, info)
}

func newFSForkLayerCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "fork-layer",
		Short:      "Fork a copy-on-write child file system layer. (preview)",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsForkLayerOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.ForkLayer(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsForkLayerOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			if err := tifs.ValidateLayerReference(opts.ParentLayerRef, "--parent-layer-ref"); err != nil {
				return dryrun.Result{}, err
			}
			tags, ttl, err := tifs.LayerMetadata(opts.Tags, opts.TTL)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunLayerMutation(ctx.cmd.Context(), ctx.CommandPath(), "fork_layer", "POST", "/v1/layers/"+url.PathEscape(strings.TrimSpace(opts.ParentLayerRef))+"/fork", map[string]any{
				"tags":        tags,
				"name":        opts.LayerName,
				"ttl_seconds": ttl,
				"actor_id":    opts.ActorID,
			}, profile, authz.FSFileWrite)
		},
	}, info)
	cmd.Flags().String("parent-layer-ref", "", "The parent layer ID, unique name, or supported tag reference.")

	cmd.Flags().String("layer-name", "", "The name of the child layer.")
	cmd.Flags().String("ttl", "", "Child layer lifetime in seconds or as a duration (e.g. 1h).")
	cmd.Flags().StringArray("tag", nil, "Layer tag key=value (repeatable).")
	cmd.Flags().String("actor-id", "", "Actor ID identifying the child layer owner.")
	markUsageRequired(cmd, "parent-layer-ref")
	return cmd
}

func layerRefFlag(ctx commandContext) (string, error) {
	ref, err := ctx.StringFlag("layer-ref")
	if err != nil {
		return "", err
	}
	if ref == "" {
		ref, err = ctx.StringFlag("layer-id")
		if err != nil {
			return "", err
		}
	}
	return ref, tifs.ValidateLayerReference(ref, "--layer-ref")
}

func registerLayerRefFlags(cmd *cobra.Command) {
	cmd.Long = strings.TrimSpace(cmd.Short + " Specify either --layer-ref or --layer-id.")
	cmd.Flags().String("layer-ref", "", "Layer ID, unique name, or tag reference.")
	cmd.Flags().String("layer-id", "", "Alias for --layer-ref.")
	cmd.MarkFlagsMutuallyExclusive("layer-id", "layer-ref")
	cmd.MarkFlagsOneRequired("layer-id", "layer-ref")
}

func newFSDescribeLayerCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "describe-layer",
		Short:      "Describe a specified file system layer. (preview)",
		Mutation:   readOnlyCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			layerID, err := layerRefFlag(ctx)
			if err != nil {
				return nil, err
			}
			return service.DescribeLayer(ctx.cmd.Context(), tifs.DescribeLayerOptions{Profile: profile, LayerID: layerID})
		},
	}, info)
	registerLayerRefFlags(cmd)
	return cmd
}

func newFSDeleteLayerCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "delete-layer",
		Short:      "Delete a file system layer. (preview)",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsDeleteLayerOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.DeleteLayer(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsDeleteLayerOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			if err := tifs.ValidateLayerReference(opts.LayerRef, "--layer-ref"); err != nil {
				return dryrun.Result{}, err
			}
			path := "/v1/layers/" + url.PathEscape(strings.TrimSpace(opts.LayerRef))
			if opts.Force {
				path += "?force=true"
			}
			return service.DryRunLayerMutation(ctx.cmd.Context(), ctx.CommandPath(), "delete_layer", "DELETE", path, nil, profile, authz.FSFileWrite)
		},
	}, info)
	cmd.Flags().String("layer-ref", "", "The layer ID, unique name, or supported tag reference.")
	cmd.Flags().Bool("force", false, "Delete even when the layer is exclusively mounted.")
	markUsageRequired(cmd, "layer-ref")
	return cmd
}

func newFSMergeLayerCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "merge-layer",
		Aliases:    []string{"commit-layer"},
		Short:      "Merge a layer into the base file system. (preview)",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			layerID, err := layerRefFlag(ctx)
			if err != nil {
				return nil, err
			}
			return service.MergeLayer(ctx.cmd.Context(), tifs.LayerActionOptions{Profile: profile, LayerID: layerID})
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			layerID, err := layerRefFlag(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunLayerMutation(ctx.cmd.Context(), ctx.CommandPath(), "merge_layer", "POST", "/v1/layers/"+url.PathEscape(strings.TrimSpace(layerID))+"/merge", map[string]any{}, profile, authz.FSFileWrite)
		},
	}, info)
	registerLayerRefFlags(cmd)
	return cmd
}

func newFSPackFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "pack-file-system",
		Short:      "Pack local overlay state into a remote archive for future unpacking.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsPackFileSystemOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.PackFileSystem(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsPackFileSystemOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunPackFileSystem(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("local-root", "", "Local overlay root containing the overlay directory.")
	cmd.Flags().String("remote-root", "/", "The TiDB Cloud file system root represented by the local overlay.")
	cmd.Flags().String("mount-path", "", "The local mounted path.")
	cmd.Flags().String("mount-profile", "", "The mount profile: coding-agent, portable, or none. Default: none.")
	cmd.Flags().String("archive-path", "", "The path for the packed archive.")
	cmd.Flags().StringArray("path", nil, "Local overlay path(s) for packing.")
	return cmd
}

func newFSUnpackFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "unpack-file-system",
		Short:      "Restore local overlay state from a packed archive.",
		Mutation:   mutatingCommand,
		Permission: authz.FSFileRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsUnpackFileSystemOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.UnpackFileSystem(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsUnpackFileSystemOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunUnpackFileSystem(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("local-root", "", "The local overlay root to restore into.")
	cmd.Flags().String("remote-root", "/", "Find the packed archive under the specified root path when --archive-path is omitted.")
	cmd.Flags().String("mount-path", "", "The local mounted path.")
	cmd.Flags().String("mount-profile", "", "Mount profile: coding-agent, portable, or none. Default: none.")
	cmd.Flags().String("archive-path", "", "The path for the packed archive.")
	cmd.Flags().Bool("no-replace", false, "Merge archive entries instead of replacing them.")
	return cmd
}

func newFSMountFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "mount-file-system",
		Aliases:    []string{"mount"},
		Short:      "Mount a file system to a local path.",
		Mutation:   mutatingCommand,
		Permission: authz.FSMount,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsMountOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.MountFileSystem(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsMountOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunMountFileSystem(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("file-system-id", "", "The file system ID. Can also be supplied through TI_FS_FILE_SYSTEM_ID or derived from an explicitly supplied FS token.")
	cmd.Flags().String("mount-path", "", "Local mount path.")
	cmd.Flags().String("remote-path", "/", "The TiDB Cloud file system root path to mount.")
	cmd.Flags().String("driver", "auto", "Mount driver: auto, fuse, or webdav.")
	cmd.Flags().Bool("read-only", false, "Read-only mount mode.")
	cmd.Flags().Duration("ready-timeout", 30*time.Second, "Time to wait for a background mount to become ready.")
	cmd.Flags().String("cache-dir", "", "Local FUSE cache directory. Default: ~/.ti/cache/mounts/<mount-hash>.")
	cmd.Flags().Int64("read-cache-size-mb", 128, "FUSE read cache size in MiB. 0 uses the default.")
	cmd.Flags().Int64("read-cache-max-file-mb", 4, "Maximum file size admitted to the FUSE read cache in MiB. 0 uses the default.")
	cmd.Flags().Duration("read-cache-ttl", 30*time.Second, "FUSE read cache Time-to-Live.")
	cmd.Flags().String("durability", tifs.DefaultMountDurability, "Write durability: auto, interactive, fsync, close-sync, or write-sync. FUSE only; WebDAV mounts reject every tier except auto.")
	cmd.Flags().Bool("write-back-cache", true, "Legacy alias: true selects --durability=interactive and false selects --durability=auto.")
	cmd.Flags().String("mount-profile", "", "Mount profile: coding-agent, portable, or none. Default: none.")
	cmd.Flags().String("local-root", "", "Local overlay root. Default: ~/.ti/local/fs/<mount-hash>.")
	cmd.Flags().StringArray("pack-path", nil, "Local overlay path to include in the automatic pack written at unmount; the path must exist in the local overlay, and WebDAV mounts cannot use it. Repeatable.")
	cmd.Flags().String("unpack-archive-path", "", "Restore the pack archive before mounting.")
	cmd.Flags().Bool("no-auto-unpack", false, "Skip default auto-unpack for portable mount profile before mounting.")
	cmd.Flags().String("layer-ref", "", "Mount through this writable layer ID, unique name, or supported tag reference; requires FUSE.")
	markUsageRequired(cmd, "mount-path")
	return cmd
}

func newFSUnmountFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "unmount-file-system",
		Aliases:    []string{"umount"},
		Short:      "Unmount a file system from a local path.",
		Mutation:   mutatingCommand,
		Permission: authz.FSMount,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := fsUnmountOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.UnmountFileSystem(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := fsUnmountOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunUnmountFileSystem(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("mount-path", "", "The local mounted path.")
	cmd.Flags().Duration("timeout", 30*time.Second, "Time to wait for the mount process to exit.")
	cmd.Flags().Bool("force", false, "Skip the pre-unmount drain gate and unmount even when local writes are still pending.")
	cmd.Flags().Bool("ignore-absent", false, "Return success when no file system mount state exists for the specified path.")
	cmd.Flags().String("pack-archive-path", "", "Pack archive to write after unmount")
	cmd.Flags().Bool("no-auto-pack", false, "Skip the automatic pack at unmount; the --pack-path values recorded at mount are dropped with it unless --pack-archive-path asks for an explicit archive.")
	markUsageRequired(cmd, "mount-path")
	return cmd
}

func fsUnmountOptions(ctx commandContext, profile *config.Profile) (tifs.UnmountFileSystemOptions, error) {
	mountPath, err := ctx.StringFlag("mount-path")
	if err != nil {
		return tifs.UnmountFileSystemOptions{}, err
	}
	timeout, err := ctx.DurationFlag("timeout")
	if err != nil {
		return tifs.UnmountFileSystemOptions{}, err
	}
	force, err := ctx.BoolFlag("force")
	if err != nil {
		return tifs.UnmountFileSystemOptions{}, err
	}
	ignoreAbsent, err := ctx.BoolFlag("ignore-absent")
	if err != nil {
		return tifs.UnmountFileSystemOptions{}, err
	}
	packArchivePath, err := ctx.StringFlag("pack-archive-path")
	if err != nil {
		return tifs.UnmountFileSystemOptions{}, err
	}
	noAutoPack, err := ctx.BoolFlag("no-auto-pack")
	if err != nil {
		return tifs.UnmountFileSystemOptions{}, err
	}
	return tifs.UnmountFileSystemOptions{
		Profile:         profile,
		MountPath:       mountPath,
		Timeout:         timeout,
		Force:           force,
		IgnoreAbsent:    ignoreAbsent,
		PackArchivePath: packArchivePath,
		NoAutoPack:      noAutoPack,
	}, nil
}

func newFSDrainFileSystemCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "drain-file-system",
		Aliases:    []string{"drain"},
		Short:      "Flush dirty FUSE mount state for a mounted file system.",
		Mutation:   mutatingCommand,
		Permission: authz.FSMount,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			mountPath, err := ctx.StringFlag("mount-path")
			if err != nil {
				return nil, err
			}
			timeout, err := ctx.DurationFlag("timeout")
			if err != nil {
				return nil, err
			}
			return service.DrainFileSystem(ctx.cmd.Context(), tifs.DrainFileSystemOptions{
				Profile:   profile,
				MountPath: mountPath,
				Timeout:   timeout,
			})
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			mountPath, err := ctx.StringFlag("mount-path")
			if err != nil {
				return dryrun.Result{}, err
			}
			timeout, err := ctx.DurationFlag("timeout")
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunDrainFileSystem(ctx.cmd.Context(), ctx.CommandPath(), tifs.DrainFileSystemOptions{
				Profile:   profile,
				MountPath: mountPath,
				Timeout:   timeout,
			})
		},
	}, info)
	cmd.Flags().String("mount-path", "", "Local FUSE mount path.")
	cmd.Flags().Duration("timeout", 30*time.Second, "The time to wait for dirty handles and pending writes to drain.")
	markUsageRequired(cmd, "mount-path")
	return cmd
}

func fsPackFileSystemOptions(ctx commandContext, profile *config.Profile) (tifs.PackFileSystemOptions, error) {
	localRoot, err := ctx.StringFlag("local-root")
	if err != nil {
		return tifs.PackFileSystemOptions{}, err
	}
	remoteRoot, err := ctx.StringFlag("remote-root")
	if err != nil {
		return tifs.PackFileSystemOptions{}, err
	}
	mountPath, err := ctx.StringFlag("mount-path")
	if err != nil {
		return tifs.PackFileSystemOptions{}, err
	}
	mountProfile, err := ctx.StringFlag("mount-profile")
	if err != nil {
		return tifs.PackFileSystemOptions{}, err
	}
	archivePath, err := ctx.StringFlag("archive-path")
	if err != nil {
		return tifs.PackFileSystemOptions{}, err
	}
	paths, err := ctx.StringArrayFlag("path")
	if err != nil {
		return tifs.PackFileSystemOptions{}, err
	}
	return tifs.PackFileSystemOptions{
		Profile:      profile,
		LocalRoot:    localRoot,
		RemoteRoot:   remoteRoot,
		MountPath:    mountPath,
		MountProfile: mountProfile,
		ArchivePath:  archivePath,
		Paths:        paths,
	}, nil
}

func fsUnpackFileSystemOptions(ctx commandContext, profile *config.Profile) (tifs.UnpackFileSystemOptions, error) {
	localRoot, err := ctx.StringFlag("local-root")
	if err != nil {
		return tifs.UnpackFileSystemOptions{}, err
	}
	remoteRoot, err := ctx.StringFlag("remote-root")
	if err != nil {
		return tifs.UnpackFileSystemOptions{}, err
	}
	mountPath, err := ctx.StringFlag("mount-path")
	if err != nil {
		return tifs.UnpackFileSystemOptions{}, err
	}
	mountProfile, err := ctx.StringFlag("mount-profile")
	if err != nil {
		return tifs.UnpackFileSystemOptions{}, err
	}
	archivePath, err := ctx.StringFlag("archive-path")
	if err != nil {
		return tifs.UnpackFileSystemOptions{}, err
	}
	noReplace, err := ctx.BoolFlag("no-replace")
	if err != nil {
		return tifs.UnpackFileSystemOptions{}, err
	}
	return tifs.UnpackFileSystemOptions{
		Profile:      profile,
		LocalRoot:    localRoot,
		RemoteRoot:   remoteRoot,
		MountPath:    mountPath,
		MountProfile: mountProfile,
		ArchivePath:  archivePath,
		NoReplace:    noReplace,
	}, nil
}

func fsCopyFileOptions(ctx commandContext, profile *config.Profile) (tifs.CopyFileOptions, error) {
	fromLocal, err := ctx.StringFlag("from-local")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	fromRemote, err := ctx.StringFlag("from-remote")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	toLocal, err := ctx.StringFlag("to-local")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	toRemote, err := ctx.StringFlag("to-remote")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	fromStdin, err := ctx.BoolFlag("from-stdin")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	toStdout, err := ctx.BoolFlag("to-stdout")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	overwrite, err := ctx.BoolFlag("overwrite")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	createParents, err := ctx.BoolFlag("create-parents")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	appendFile, err := ctx.BoolFlag("append")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	recursive, err := ctx.BoolFlag("recursive")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	resume, err := ctx.BoolFlag("resume")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	layerID, err := ctx.StringFlag("layer-id")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	tagValues, err := ctx.StringArrayFlag("tag")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	tags, err := tifs.ParseFileTags(tagValues)
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	description, err := ctx.StringFlag("description")
	if err != nil {
		return tifs.CopyFileOptions{}, err
	}
	return tifs.CopyFileOptions{
		Profile:       profile,
		FromLocal:     fromLocal,
		FromRemote:    fromRemote,
		ToLocal:       toLocal,
		ToRemote:      toRemote,
		FromStdin:     fromStdin,
		ToStdout:      toStdout,
		LayerID:       layerID,
		Overwrite:     overwrite,
		CreateParents: createParents,
		Append:        appendFile,
		Recursive:     recursive,
		Resume:        resume,
		Tags:          tags,
		Description:   description,
	}, nil
}

func fsFindFilesOptions(ctx commandContext, profile *config.Profile) (tifs.FindFilesOptions, error) {
	path, err := ctx.StringFlag("path")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	fileNamePattern, err := ctx.StringFlag("file-name-pattern")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	resourceType, err := ctx.StringFlag("resource-type")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	tag, err := ctx.StringFlag("tag")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	newer, err := ctx.StringFlag("newer")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	older, err := ctx.StringFlag("older")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	minSizeBytes, err := ctx.Int64Flag("min-size-bytes")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	maxSizeBytes, err := ctx.Int64Flag("max-size-bytes")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	limit, err := ctx.Int32Flag("limit")
	if err != nil {
		return tifs.FindFilesOptions{}, err
	}
	return tifs.FindFilesOptions{
		Profile:         profile,
		Path:            path,
		FileNamePattern: fileNamePattern,
		ResourceType:    resourceType,
		Tag:             tag,
		Newer:           newer,
		Older:           older,
		MinSizeBytes:    minSizeBytes,
		MaxSizeBytes:    maxSizeBytes,
		Limit:           limit,
	}, nil
}

func fsCreateLayerOptions(ctx commandContext, profile *config.Profile) (tifs.CreateLayerOptions, error) {
	baseRootPath, err := ctx.StringFlag("base-root-path")
	if err != nil {
		return tifs.CreateLayerOptions{}, err
	}
	layerName, err := ctx.StringFlag("layer-name")
	if err != nil {
		return tifs.CreateLayerOptions{}, err
	}
	tags, err := ctx.StringArrayFlag("tag")
	if err != nil {
		return tifs.CreateLayerOptions{}, err
	}
	ttl, err := ctx.StringFlag("ttl")
	if err != nil {
		return tifs.CreateLayerOptions{}, err
	}
	actorID, err := ctx.StringFlag("actor-id")
	if err != nil {
		return tifs.CreateLayerOptions{}, err
	}
	return tifs.CreateLayerOptions{
		Profile:      profile,
		BaseRootPath: baseRootPath,
		LayerName:    layerName,
		Tags:         tags,
		TTL:          ttl,
		ActorID:      actorID,
	}, nil
}

func fsForkLayerOptions(ctx commandContext, profile *config.Profile) (tifs.ForkLayerOptions, error) {
	parentLayerRef, err := ctx.StringFlag("parent-layer-ref")
	if err != nil {
		return tifs.ForkLayerOptions{}, err
	}
	tags, err := ctx.StringArrayFlag("tag")
	if err != nil {
		return tifs.ForkLayerOptions{}, err
	}
	layerName, err := ctx.StringFlag("layer-name")
	if err != nil {
		return tifs.ForkLayerOptions{}, err
	}
	ttl, err := ctx.StringFlag("ttl")
	if err != nil {
		return tifs.ForkLayerOptions{}, err
	}
	actorID, err := ctx.StringFlag("actor-id")
	if err != nil {
		return tifs.ForkLayerOptions{}, err
	}
	return tifs.ForkLayerOptions{Profile: profile, ParentLayerRef: parentLayerRef, Tags: tags, LayerName: layerName, TTL: ttl, ActorID: actorID}, nil
}

func fsDeleteLayerOptions(ctx commandContext, profile *config.Profile) (tifs.DeleteLayerOptions, error) {
	layerRef, err := ctx.StringFlag("layer-ref")
	if err != nil {
		return tifs.DeleteLayerOptions{}, err
	}
	force, err := ctx.BoolFlag("force")
	if err != nil {
		return tifs.DeleteLayerOptions{}, err
	}
	return tifs.DeleteLayerOptions{Profile: profile, LayerRef: layerRef, Force: force}, nil
}

func fsMountOptions(ctx commandContext, profile *config.Profile) (tifs.MountFileSystemOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	mountPath, err := ctx.StringFlag("mount-path")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	remotePath, err := ctx.StringFlag("remote-path")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	driver, err := ctx.StringFlag("driver")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	readOnly, err := ctx.BoolFlag("read-only")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	readyTimeout, err := ctx.DurationFlag("ready-timeout")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	cacheDir, err := ctx.StringFlag("cache-dir")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	readCacheMB, err := ctx.Int64Flag("read-cache-size-mb")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	readCacheFileMB, err := ctx.Int64Flag("read-cache-max-file-mb")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	readCacheTTL, err := ctx.DurationFlag("read-cache-ttl")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	durability, err := ctx.StringFlag("durability")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	writeBackCache, err := ctx.BoolFlag("write-back-cache")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	mountProfile, err := ctx.StringFlag("mount-profile")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	localRoot, err := ctx.StringFlag("local-root")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	packPaths, err := ctx.StringArrayFlag("pack-path")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	unpackArchivePath, err := ctx.StringFlag("unpack-archive-path")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	noAutoUnpack, err := ctx.BoolFlag("no-auto-unpack")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	layerRef, err := ctx.StringFlag("layer-ref")
	if err != nil {
		return tifs.MountFileSystemOptions{}, err
	}
	return tifs.MountFileSystemOptions{
		Profile:           profile,
		FileSystemName:    fileSystemID,
		MountPath:         mountPath,
		RemotePath:        remotePath,
		Driver:            driver,
		ReadOnly:          readOnly,
		ReadyTimeout:      readyTimeout,
		CacheDir:          cacheDir,
		ReadCacheMB:       readCacheMB,
		ReadCacheFileMB:   readCacheFileMB,
		ReadCacheTTL:      readCacheTTL,
		Durability:        durability,
		DurabilitySet:     ctx.FlagChanged("durability"),
		WriteBackCache:    writeBackCache,
		WriteBackCacheSet: ctx.FlagChanged("write-back-cache"),
		MountProfile:      mountProfile,
		LocalRoot:         localRoot,
		PackPaths:         packPaths,
		UnpackArchivePath: unpackArchivePath,
		NoAutoUnpack:      noAutoUnpack,
		LayerRef:          layerRef,
	}, nil
}

func fsTIServiceAndProfile(ctx commandContext) (tifs.Service, *config.Profile, error) {
	profile, err := ctx.LoadProfile()
	if err != nil {
		return tifs.Service{}, nil, err
	}
	return fsService(ctx, profile)
}

func fsLocalServiceAndProfile(ctx commandContext) (tifs.Service, *config.Profile, error) {
	profile, err := ctx.LoadLocalProfile()
	if err != nil {
		return tifs.Service{}, nil, err
	}
	return fsService(ctx, profile)
}

func fsTokenTIServiceAndProfile(ctx commandContext) (tokenmgmt.Service, *config.Profile, error) {
	profile, err := ctx.LoadProfile()
	if err != nil {
		return tokenmgmt.Service{}, nil, err
	}
	return fsTokenService(ctx, profile)
}

func fsTokenLocalServiceAndProfile(ctx commandContext) (tokenmgmt.Service, *config.Profile, error) {
	profile, err := ctx.LoadLocalProfile()
	if err != nil {
		return tokenmgmt.Service{}, nil, err
	}
	return fsTokenService(ctx, profile)
}

func fsTokenManagementServiceAndProfile(ctx commandContext, token string, tokenExplicit bool) (tokenmgmt.Service, *config.Profile, error) {
	useBearer := tokenExplicit || strings.TrimSpace(token) != ""
	if !useBearer {
		envToken, _, _, err := envcompat.ResolveNames(nil, "TI_FS_TOKEN", envcompat.LegacyNameFor("TI_FS_TOKEN"))
		if err != nil {
			return tokenmgmt.Service{}, nil, err
		}
		useBearer = strings.TrimSpace(envToken) != ""
	}
	if useBearer {
		return fsTokenLocalServiceAndProfile(ctx)
	}
	return fsTokenTIServiceAndProfile(ctx)
}

func fsTokenService(ctx commandContext, profile *config.Profile) (tokenmgmt.Service, *config.Profile, error) {
	debug, err := ctx.BoolFlag("debug")
	if err != nil {
		return tokenmgmt.Service{}, nil, err
	}
	return tokenmgmt.Service{
		Timeout: 30 * time.Second, Debug: debug, DebugWriter: ctx.cmd.ErrOrStderr(), HomeDir: profile.HomeDir,
	}, profile, nil
}

func fsService(ctx commandContext, profile *config.Profile) (tifs.Service, *config.Profile, error) {
	debug, err := ctx.BoolFlag("debug")
	if err != nil {
		return tifs.Service{}, nil, err
	}
	service := tifs.Service{
		Timeout:     30 * time.Second,
		Debug:       debug,
		DebugWriter: ctx.cmd.ErrOrStderr(),
		Stdin:       ctx.cmd.InOrStdin(),
		Stdout:      ctx.cmd.OutOrStdout(),
		Stderr:      ctx.cmd.ErrOrStderr(),
		HomeDir:     profile.HomeDir,
	}
	return service, profile, nil
}

func fsAIConfigurationServiceAndProfile(ctx commandContext) (aiconfig.Service, *config.Profile, error) {
	profile, err := ctx.LoadProfile()
	if err != nil {
		return aiconfig.Service{}, nil, err
	}
	debug, err := ctx.BoolFlag("debug")
	if err != nil {
		return aiconfig.Service{}, nil, err
	}
	return aiconfig.Service{Timeout: 30 * time.Second, Debug: debug, DebugWriter: ctx.cmd.ErrOrStderr()}, profile, nil
}

func fsDescribeExtractConfigurationOptions(ctx commandContext, profile *config.Profile) (aiconfig.DescribeExtractOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return aiconfig.DescribeExtractOptions{}, err
	}
	mediaType, err := ctx.StringFlag("media-type")
	if err != nil {
		return aiconfig.DescribeExtractOptions{}, err
	}
	return aiconfig.DescribeExtractOptions{Profile: profile, FileSystemID: fileSystemID, MediaType: mediaType}, nil
}

func fsUpdateExtractConfigurationOptions(ctx commandContext, profile *config.Profile) (aiconfig.UpdateExtractOptions, error) {
	describe, err := fsDescribeExtractConfigurationOptions(ctx, profile)
	if err != nil {
		return aiconfig.UpdateExtractOptions{}, err
	}
	enabled, err := optionalBoolFlag(ctx, "enabled")
	if err != nil {
		return aiconfig.UpdateExtractOptions{}, err
	}
	apiBase, err := optionalStringFlag(ctx, "provider-api-base")
	if err != nil {
		return aiconfig.UpdateExtractOptions{}, err
	}
	model, err := optionalStringFlag(ctx, "provider-model")
	if err != nil {
		return aiconfig.UpdateExtractOptions{}, err
	}
	protocol, err := optionalStringFlag(ctx, "provider-protocol")
	if err != nil {
		return aiconfig.UpdateExtractOptions{}, err
	}
	prompt, err := optionalStringFlag(ctx, "prompt")
	if err != nil {
		return aiconfig.UpdateExtractOptions{}, err
	}
	providerSet := apiBase != nil || model != nil || (enabled != nil && *enabled) || (protocol != nil && strings.EqualFold(strings.TrimSpace(describe.MediaType), aiconfig.MediaTypeAudio))
	providerAPIKey, providerAPIKeySupplied := "", false
	if providerSet {
		providerAPIKey, providerAPIKeySupplied = os.LookupEnv("TI_FS_AI_PROVIDER_API_KEY")
	}
	return aiconfig.UpdateExtractOptions{
		Profile: profile, FileSystemID: describe.FileSystemID, MediaType: describe.MediaType, Enabled: enabled,
		ProviderAPIBase: apiBase, ProviderModel: model, ProviderProtocol: protocol, Prompt: prompt,
		ProviderAPIKey: providerAPIKey, ProviderAPIKeySupplied: providerAPIKeySupplied,
	}, nil
}

func fsDescribeEmbeddingConfigurationOptions(ctx commandContext, profile *config.Profile) (aiconfig.DescribeEmbeddingOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return aiconfig.DescribeEmbeddingOptions{}, err
	}
	return aiconfig.DescribeEmbeddingOptions{Profile: profile, FileSystemID: fileSystemID}, nil
}

func fsUpdateEmbeddingConfigurationOptions(ctx commandContext, profile *config.Profile) (aiconfig.UpdateEmbeddingOptions, error) {
	describe, err := fsDescribeEmbeddingConfigurationOptions(ctx, profile)
	if err != nil {
		return aiconfig.UpdateEmbeddingOptions{}, err
	}
	enabled, err := ctx.BoolFlag("enabled")
	if err != nil {
		return aiconfig.UpdateEmbeddingOptions{}, err
	}
	apiBase, err := optionalStringFlag(ctx, "provider-api-base")
	if err != nil {
		return aiconfig.UpdateEmbeddingOptions{}, err
	}
	model, err := optionalStringFlag(ctx, "provider-model")
	if err != nil {
		return aiconfig.UpdateEmbeddingOptions{}, err
	}
	providerAPIKey, providerAPIKeySupplied := "", false
	if enabled {
		providerAPIKey, providerAPIKeySupplied = os.LookupEnv("TI_FS_AI_PROVIDER_API_KEY")
	}
	return aiconfig.UpdateEmbeddingOptions{
		Profile: profile, FileSystemID: describe.FileSystemID, Enabled: enabled,
		ProviderAPIBase: apiBase, ProviderModel: model, ProviderAPIKey: providerAPIKey, ProviderAPIKeySupplied: providerAPIKeySupplied,
	}, nil
}

func optionalStringFlag(ctx commandContext, name string) (*string, error) {
	if !ctx.FlagChanged(name) {
		return nil, nil
	}
	value, err := ctx.StringFlag(name)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func optionalBoolFlag(ctx commandContext, name string) (*bool, error) {
	if !ctx.FlagChanged(name) {
		return nil, nil
	}
	value, err := ctx.BoolFlag(name)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func requireExplicitBoolValue(cmd *cobra.Command, name string) {
	if flag := cmd.Flags().Lookup(name); flag != nil {
		flag.NoOptDefVal = ""
	}
}

func fsServiceAndProfile(ctx commandContext) (tifs.Service, *config.Profile, error) {
	return fsAuthenticatedServiceAndProfile(ctx, true)
}

func fsCreateFileSystemOptions(ctx commandContext, profile *config.Profile) (tifs.CreateFileSystemOptions, error) {
	waitUntilReady, err := ctx.BoolFlag("wait")
	if err != nil {
		return tifs.CreateFileSystemOptions{}, err
	}
	displayName, err := ctx.StringFlag("display-name")
	if err != nil {
		return tifs.CreateFileSystemOptions{}, err
	}
	labels, err := ctx.StringArrayFlag("label")
	if err != nil {
		return tifs.CreateFileSystemOptions{}, err
	}
	parsedDisplayName, parsedLabels, err := tifs.ParseTenantMetadata(displayName, ctx.FlagChanged("display-name"), labels)
	if err != nil {
		return tifs.CreateFileSystemOptions{}, err
	}
	return tifs.CreateFileSystemOptions{Profile: profile, WaitUntilReady: waitUntilReady, DisplayName: parsedDisplayName, Labels: parsedLabels}, nil
}

func fsListFileSystemFilters(ctx commandContext) (*string, *tifs.LabelFilter, error) {
	displayName, err := ctx.StringFlag("display-name")
	if err != nil {
		return nil, nil, err
	}
	labels, err := ctx.StringArrayFlag("label")
	if err != nil {
		return nil, nil, err
	}
	return tifs.ParseTenantListFilters(displayName, ctx.FlagChanged("display-name"), labels)
}

func fsAuthenticatedServiceAndProfile(ctx commandContext, tokenRequired bool) (tifs.Service, *config.Profile, error) {
	service, profile, err := fsLocalServiceAndProfile(ctx)
	if err != nil {
		return tifs.Service{}, nil, err
	}
	selected, err := fsResolveAuthenticatedProfile(ctx, profile, tokenRequired)
	if err != nil {
		return tifs.Service{}, nil, err
	}
	return service, selected, nil
}

func fsAdjunctServiceAndProfile(ctx commandContext) (tifs.Service, *config.Profile, error) {
	return fsServiceAndProfile(ctx)
}

func fsVaultServiceAndProfile(ctx commandContext) (tifs.Service, *config.Profile, error) {
	token, err := vaultToken(ctx)
	if err != nil {
		return tifs.Service{}, nil, err
	}
	return fsAuthenticatedServiceAndProfile(ctx, strings.TrimSpace(token) == "")
}

func fsResolveAuthenticatedProfile(ctx commandContext, profile *config.Profile, tokenRequired bool) (*config.Profile, error) {
	selector := ""
	selectorExplicit := false
	if ctx.cmd.Flag("file-system-id") != nil {
		var err error
		selector, err = ctx.StringFlag("file-system-id")
		if err != nil {
			return nil, err
		}
		selectorExplicit = ctx.FlagChanged("file-system-id")
	}
	token := ""
	tokenExplicit := false
	if ctx.cmd.Flag("fs-token") != nil {
		var err error
		token, err = ctx.StringFlag("fs-token")
		if err != nil {
			return nil, err
		}
		tokenExplicit = ctx.FlagChanged("fs-token")
	}
	regionOverride := ""
	if flag := ctx.cmd.Flag("region"); flag != nil && flag.Changed {
		regionOverride = strings.TrimSpace(flag.Value.String())
	} else {
		value, _, _, err := envcompat.ResolveNames(nil, "TI_REGION_CODE", envcompat.LegacyNameFor("TI_REGION_CODE"))
		if err != nil {
			return nil, err
		}
		regionOverride = strings.TrimSpace(value)
	}
	dryRun, _ := ctx.BoolFlag("dry-run")
	if !dryRun {
		if err := fscred.MigrateNameRegistry(profile.HomeDir, profile); err != nil {
			return nil, err
		}
	}
	selected, _, err := fscred.ResolveCredential(profile.HomeDir, profile, fscred.ResolveCredentialOptions{
		FileSystemID:         selector,
		FileSystemIDExplicit: selectorExplicit,
		Token:                token,
		TokenExplicit:        tokenExplicit,
		RegionOverride:       regionOverride,
		TokenRequired:        tokenRequired,
		DryRun:               dryRun,
	})
	if err != nil {
		return nil, err
	}
	return selected, nil
}

func fsImportTokenOptions(ctx commandContext, profile *config.Profile) (tifs.ImportFileSystemTokenOptions, error) {
	fileSystemID, err := ctx.StringFlag("file-system-id")
	if err != nil {
		return tifs.ImportFileSystemTokenOptions{}, err
	}
	flagToken, err := ctx.StringFlag("fs-token")
	if err != nil {
		return tifs.ImportFileSystemTokenOptions{}, err
	}
	fromFile, err := ctx.StringFlag("from-file")
	if err != nil {
		return tifs.ImportFileSystemTokenOptions{}, err
	}
	envTokenValue, _, _, err := envcompat.ResolveNames(nil, "TI_FS_TOKEN", envcompat.LegacyNameFor("TI_FS_TOKEN"))
	if err != nil {
		return tifs.ImportFileSystemTokenOptions{}, err
	}
	envToken := strings.TrimSpace(envTokenValue)
	sources := 0
	if ctx.FlagChanged("fs-token") {
		sources++
	}
	if strings.TrimSpace(fromFile) != "" {
		sources++
	}
	if envToken != "" {
		sources++
	}
	if sources == 0 {
		return tifs.ImportFileSystemTokenOptions{}, apperr.New("fs.missing_token", "authentication", 3, "authentication required: pass --fs-token, set TI_FS_TOKEN, or use --from-file")
	}
	if sources > 1 {
		return tifs.ImportFileSystemTokenOptions{}, apperr.New("fs.multiple_token_sources", "usage", 2, "provide exactly one of --fs-token, TI_FS_TOKEN, or --from-file")
	}
	token := strings.TrimSpace(flagToken)
	if strings.TrimSpace(fromFile) != "" {
		token, err = readFSImportToken(ctx, fromFile)
		if err != nil {
			return tifs.ImportFileSystemTokenOptions{}, err
		}
	} else if token == "" {
		token = envToken
	}
	replace, err := ctx.BoolFlag("replace")
	if err != nil {
		return tifs.ImportFileSystemTokenOptions{}, err
	}
	return tifs.ImportFileSystemTokenOptions{Profile: profile, FileSystemID: fileSystemID, Token: token, Replace: replace}, nil
}

func readFSImportToken(ctx commandContext, path string) (string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(ctx.cmd.InOrStdin(), 1<<20))
	} else {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return "", apperr.Wrap("fs.token_file", "usage", 2, "cannot inspect FS token file", statErr)
		}
		if !info.Mode().IsRegular() {
			return "", apperr.New("fs.token_file", "usage", 2, "FS token file must be a regular file")
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			return "", apperr.New("fs.token_file_permissions", "usage", 2, fmt.Sprintf("FS token file %s must have mode 0600 or stricter", path))
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", apperr.Wrap("fs.token_file", "usage", 2, "cannot read FS token", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", apperr.New("fs.empty_token", "usage", 2, "FS token input is empty")
	}
	return token, nil
}

func newFSVaultCommand(info version.Info) *cobra.Command {
	cmd := newParentCommand("fs-vault", "Manage file system vault secrets and delegated access.", info)
	commands := []*cobra.Command{
		newVaultCreateSecretCommand(info),
		newVaultReplaceSecretCommand(info),
		newVaultReadSecretCommand(info),
		newVaultListSecretsCommand(info),
		newVaultDeleteSecretCommand(info),
		newVaultCreateGrantCommand(info),
		newVaultDeleteGrantCommand(info),
		newVaultListAuditEventsCommand(info),
		newVaultRunWithSecretCommand(info),
		newVaultMountCommand(info),
		newVaultUnmountCommand(info),
	}
	addFSSelectorFlags(commands, "unmount-vault")
	addFSAuthFlags(commands, "unmount-vault")
	cmd.AddCommand(commands...)
	return cmd
}

func newVaultCreateSecretCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-secret",
		Short:      "Create a file system vault secret.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultSecretCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			name, err := ctx.StringFlag("secret-name")
			if err != nil {
				return nil, err
			}
			fields, err := ctx.StringArrayFlag("field")
			if err != nil {
				return nil, err
			}
			return service.CreateVaultSecret(ctx.cmd.Context(), tifs.VaultCreateSecretOptions{
				Profile:    profile,
				SecretName: name,
				Fields:     fields,
				Stdin:      ctx.cmd.InOrStdin(),
			})
		},
	}, info)
	cmd.Flags().String("secret-name", "", "Vault secret name.")
	cmd.Flags().StringArray("field", nil, "Secret field assignment key=value, key=@file, or key=-; repeatable.")
	markUsageRequired(cmd, "secret-name", "field")
	return cmd
}

func newVaultReplaceSecretCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "replace-secret",
		Short:      "Replace all fields in a file system vault secret from a directory.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultSecretUpdate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			secretPath, err := ctx.StringFlag("secret-path")
			if err != nil {
				return nil, err
			}
			fromDirectory, err := ctx.StringFlag("from-directory")
			if err != nil {
				return nil, err
			}
			return service.ReplaceVaultSecret(ctx.cmd.Context(), tifs.VaultReplaceSecretOptions{
				Profile:       profile,
				SecretPath:    secretPath,
				FromDirectory: fromDirectory,
			})
		},
	}, info)
	cmd.Flags().String("secret-path", "", "Vault path in the form /n/vault/<secret>.")
	cmd.Flags().String("from-directory", "", "Directory that contains files to become secret fields.")
	markUsageRequired(cmd, "secret-path", "from-directory")
	return cmd
}

func newVaultReadSecretCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "read-secret",
		Short:      "Read a file system vault secret.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVaultSecretRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsVaultServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			name, err := ctx.StringFlag("secret-name")
			if err != nil {
				return nil, err
			}
			field, err := ctx.StringFlag("field")
			if err != nil {
				return nil, err
			}
			format, err := ctx.StringFlag("format")
			if err != nil {
				return nil, err
			}
			token, err := vaultToken(ctx)
			if err != nil {
				return nil, err
			}
			result, err := service.ReadVaultSecret(ctx.cmd.Context(), tifs.VaultReadSecretOptions{
				Profile:    profile,
				SecretName: name,
				Field:      field,
				Format:     format,
				VaultToken: token,
			})
			if err != nil {
				return nil, err
			}
			if data, ok := result.([]byte); ok {
				return outputpkg.Raw{Bytes: data}, nil
			}
			return result, nil
		},
	}, info)
	cmd.Flags().String("secret-name", "", "Vault secret name.")
	cmd.Flags().String("field", "", "Field name to read.")
	cmd.Flags().String("format", "json", "Read output format: json, raw, or env.")
	cmd.Flags().String("vault-token", "", "Delegated file system vault token; prefer TI_VAULT_TOKEN environment variable.")
	markUsageRequired(cmd, "secret-name")
	return cmd
}

func newVaultListSecretsCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-secrets",
		Short:      "List file system vault secrets visible to the active credentials.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVaultSecretRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsVaultServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			token, err := vaultToken(ctx)
			if err != nil {
				return nil, err
			}
			return service.ListVaultSecrets(ctx.cmd.Context(), tifs.VaultListSecretsOptions{Profile: profile, VaultToken: token})
		},
	}, info)
	cmd.Flags().String("vault-token", "", "Delegated file system vault token; prefer TI_VAULT_TOKEN environment variable.")
	return cmd
}

func newVaultDeleteSecretCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "delete-secret",
		Short:      "Delete a file system vault secret.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultSecretDelete,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			name, err := ctx.StringFlag("secret-name")
			if err != nil {
				return nil, err
			}
			return service.DeleteVaultSecret(ctx.cmd.Context(), tifs.VaultDeleteSecretOptions{Profile: profile, SecretName: name})
		},
	}, info)
	cmd.Flags().String("secret-name", "", "vault secret name")
	markUsageRequired(cmd, "secret-name")
	return cmd
}

func newVaultCreateGrantCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-grant",
		Short:      "Create a delegated file system vault grant.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultGrantCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := vaultCreateGrantOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			result, err := service.CreateVaultGrant(ctx.cmd.Context(), opts)
			if err != nil {
				return nil, err
			}
			if opts.TokenOnly {
				return outputpkg.Raw{Bytes: []byte(result.Token + "\n")}, nil
			}
			return result, nil
		},
	}, info)
	cmd.Flags().String("agent-id", "", "Agent ID for the delegated grant.")
	cmd.Flags().StringArray("scope", nil, "The vault scope such as secret or secret/field; repeatable.")
	cmd.Flags().String("permission", "", "Grant permission: read or write.")
	cmd.Flags().Duration("ttl", 0, "Grant time to live, for example 1h.")
	cmd.Flags().String("label-hint", "", "Grant label hint.")
	cmd.Flags().Bool("token-only", false, "Print the delegated bearer token only.")
	markUsageRequired(cmd, "agent-id", "scope", "permission", "ttl")
	return cmd
}

func newVaultDeleteGrantCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "delete-grant",
		Short:      "Delete a file system vault grant.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultGrantDelete,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			grantID, err := ctx.StringFlag("grant-id")
			if err != nil {
				return nil, err
			}
			revokedBy, err := ctx.StringFlag("revoked-by")
			if err != nil {
				return nil, err
			}
			reason, err := ctx.StringFlag("reason")
			if err != nil {
				return nil, err
			}
			return service.DeleteVaultGrant(ctx.cmd.Context(), tifs.VaultDeleteGrantOptions{Profile: profile, GrantID: grantID, RevokedBy: revokedBy, Reason: reason})
		},
	}, info)
	cmd.Flags().String("grant-id", "", "Vault grant ID.")
	cmd.Flags().String("revoked-by", "ti", "Actor label for the revoke audit entry.")
	cmd.Flags().String("reason", "", "The reason for the revoke.")
	markUsageRequired(cmd, "grant-id")
	return cmd
}

func newVaultListAuditEventsCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "list-audit-events",
		Short:      "List file system vault audit events.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSVaultAuditRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			secretName, err := ctx.StringFlag("secret-name")
			if err != nil {
				return nil, err
			}
			agentID, err := ctx.StringFlag("agent-id")
			if err != nil {
				return nil, err
			}
			since, err := ctx.DurationFlag("since")
			if err != nil {
				return nil, err
			}
			limit, err := ctx.Int32Flag("limit")
			if err != nil {
				return nil, err
			}
			return service.ListVaultAuditEvents(ctx.cmd.Context(), tifs.VaultAuditOptions{
				Profile:    profile,
				SecretName: secretName,
				AgentID:    agentID,
				Since:      since,
				Limit:      int(limit),
			})
		},
	}, info)
	cmd.Flags().String("secret-name", "", "Filter by vault secret name.")
	cmd.Flags().String("agent-id", "", "Filter by agent ID.")
	cmd.Flags().Duration("since", 0, "Relative time filter for client-side time, for example 24h.")
	cmd.Flags().Int32("limit", int32(tifs.DefaultVaultAuditLimit), "The maximum number of events to return.")
	return cmd
}

func newVaultRunWithSecretCommand(info version.Info) *cobra.Command {
	cmd := newCommand(commandSpec{
		Use:   "run-with-secret",
		Short: "Run a command with one file system vault secret injected into its environment.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := commandContext{cmd: cmd}
			service, profile, err := fsVaultServiceAndProfile(ctx)
			if err != nil {
				return err
			}
			secretPath, err := ctx.StringFlag("secret-path")
			if err != nil {
				return err
			}
			token, err := vaultToken(ctx)
			if err != nil {
				return err
			}
			return service.RunWithVaultSecret(cmd.Context(), tifs.VaultRunWithSecretOptions{
				Profile:    profile,
				SecretPath: secretPath,
				VaultToken: token,
				Command:    args,
				Stdin:      cmd.InOrStdin(),
				Stdout:     cmd.OutOrStdout(),
				Stderr:     cmd.ErrOrStderr(),
			})
		},
	}, info)
	cmd.Args = cobra.ArbitraryArgs
	cmd.Flags().String("secret-path", "", "Vault path in the form /n/vault/<secret>.")
	cmd.Flags().String("vault-token", "", "Delegated file system vault token; prefer TI_VAULT_TOKEN.")
	markUsageRequired(cmd, "secret-path")
	return cmd
}

func newVaultMountCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "mount-vault",
		Short:      "Mount readable file system vault secrets as a local read-only FUSE filesystem.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultSecretRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsVaultServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := vaultMountOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.MountVault(ctx.cmd.Context(), opts)
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsVaultServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			opts, err := vaultMountOptions(ctx, profile)
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunMountVault(ctx.cmd.Context(), ctx.CommandPath(), opts)
		},
	}, info)
	cmd.Flags().String("mount-path", "", "The local mount path.")
	cmd.Flags().Duration("ready-timeout", 30*time.Second, "The time to wait for a background mount to become ready.")
	cmd.Flags().String("vault-token", "", "Delegated file system vault token; prefer TI_VAULT_TOKEN environment variable.")
	markUsageRequired(cmd, "mount-path")
	return cmd
}

func newVaultUnmountCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "unmount-vault",
		Short:      "Unmount a local vault file system.",
		Mutation:   mutatingCommand,
		Permission: authz.FSVaultSecretRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			mountPath, err := ctx.StringFlag("mount-path")
			if err != nil {
				return nil, err
			}
			timeout, err := ctx.DurationFlag("timeout")
			if err != nil {
				return nil, err
			}
			force, err := ctx.BoolFlag("force")
			if err != nil {
				return nil, err
			}
			ignoreAbsent, err := ctx.BoolFlag("ignore-absent")
			if err != nil {
				return nil, err
			}
			return service.UnmountFileSystem(ctx.cmd.Context(), tifs.UnmountFileSystemOptions{
				Profile:      profile,
				MountPath:    mountPath,
				Timeout:      timeout,
				Force:        force,
				IgnoreAbsent: ignoreAbsent,
				NoAutoPack:   true,
			})
		},
		DryRun: func(ctx commandContext) (dryrun.Result, error) {
			service, profile, err := fsLocalServiceAndProfile(ctx)
			if err != nil {
				return dryrun.Result{}, err
			}
			mountPath, err := ctx.StringFlag("mount-path")
			if err != nil {
				return dryrun.Result{}, err
			}
			timeout, err := ctx.DurationFlag("timeout")
			if err != nil {
				return dryrun.Result{}, err
			}
			force, err := ctx.BoolFlag("force")
			if err != nil {
				return dryrun.Result{}, err
			}
			ignoreAbsent, err := ctx.BoolFlag("ignore-absent")
			if err != nil {
				return dryrun.Result{}, err
			}
			return service.DryRunUnmountFileSystem(ctx.cmd.Context(), ctx.CommandPath(), tifs.UnmountFileSystemOptions{
				Profile:      profile,
				MountPath:    mountPath,
				Timeout:      timeout,
				Force:        force,
				IgnoreAbsent: ignoreAbsent,
				NoAutoPack:   true,
			})
		},
	}, info)
	cmd.Flags().String("mount-path", "", "The local mount path.")
	cmd.Flags().Duration("timeout", 30*time.Second, "The time to wait for the mount process to exit.")
	cmd.Flags().Bool("force", false, "Forcefully kill the mount process if graceful unmount times out.")
	cmd.Flags().Bool("ignore-absent", false, "Return success when no file system vault mount state exists for the path.")
	markUsageRequired(cmd, "mount-path")
	return cmd
}

func vaultCreateGrantOptions(ctx commandContext, profile *config.Profile) (tifs.VaultCreateGrantOptions, error) {
	agentID, err := ctx.StringFlag("agent-id")
	if err != nil {
		return tifs.VaultCreateGrantOptions{}, err
	}
	scopes, err := ctx.StringArrayFlag("scope")
	if err != nil {
		return tifs.VaultCreateGrantOptions{}, err
	}
	permission, err := ctx.StringFlag("permission")
	if err != nil {
		return tifs.VaultCreateGrantOptions{}, err
	}
	ttl, err := ctx.DurationFlag("ttl")
	if err != nil {
		return tifs.VaultCreateGrantOptions{}, err
	}
	labelHint, err := ctx.StringFlag("label-hint")
	if err != nil {
		return tifs.VaultCreateGrantOptions{}, err
	}
	tokenOnly, err := ctx.BoolFlag("token-only")
	if err != nil {
		return tifs.VaultCreateGrantOptions{}, err
	}
	return tifs.VaultCreateGrantOptions{Profile: profile, AgentID: agentID, Scopes: scopes, Permission: permission, TTL: ttl, LabelHint: labelHint, TokenOnly: tokenOnly}, nil
}

func vaultMountOptions(ctx commandContext, profile *config.Profile) (tifs.VaultMountOptions, error) {
	mountPath, err := ctx.StringFlag("mount-path")
	if err != nil {
		return tifs.VaultMountOptions{}, err
	}
	readyTimeout, err := ctx.DurationFlag("ready-timeout")
	if err != nil {
		return tifs.VaultMountOptions{}, err
	}
	token, err := vaultToken(ctx)
	if err != nil {
		return tifs.VaultMountOptions{}, err
	}
	return tifs.VaultMountOptions{
		Profile:      profile,
		MountPath:    mountPath,
		VaultToken:   token,
		ReadyTimeout: readyTimeout,
	}, nil
}

func vaultToken(ctx commandContext) (string, error) {
	token, err := ctx.StringFlag("vault-token")
	if err != nil {
		return "", err
	}
	if token != "" {
		return token, nil
	}
	value, _, _, err := envcompat.ResolveNames(nil, "TI_VAULT_TOKEN", envcompat.LegacyNameFor("TI_VAULT_TOKEN"))
	return value, err
}

func newFSGitCommand(info version.Info) *cobra.Command {
	cmd := newParentCommand("fs-git", "Manage TiDB Cloud Filesystem git workspaces.", info)
	commands := []*cobra.Command{
		newGitCloneWorkspaceCommand(info),
		newGitHydrateWorkspaceCommand(info),
		newGitAddWorktreeCommand(info),
		newGitRemoveWorktreeCommand(info),
	}
	addFSSelectorFlags(commands)
	addFSAuthFlags(commands)
	cmd.AddCommand(commands...)
	return cmd
}

func newGitCloneWorkspaceCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "clone-git-workspace",
		Short:      "Fast clone a repository into a mounted file system path.",
		Mutation:   mutatingCommand,
		Permission: authz.FSGitWorkspaceWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := gitWorkspaceCloneOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.CloneGitWorkspace(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("repo-url", "", "Git repository URL.")
	cmd.Flags().String("target-path", "", "The mounted file system path to clone into.")
	cmd.Flags().Bool("blobless", false, "Create a blobless partial local .git and hydrate clean blobs separately.")
	cmd.Flags().String("hydrate", "auto", "Blobless hydrate mode: auto, background, sync, or off")
	markUsageRequired(cmd, "repo-url", "target-path")
	return cmd
}

func newGitHydrateWorkspaceCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "hydrate-git-workspace",
		Short:      "Hydrate clean git objects for a fs-git workspace.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSGitWorkspaceRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			targetPath, err := ctx.StringFlag("target-path")
			if err != nil {
				return nil, err
			}
			timeout, err := ctx.DurationFlag("timeout")
			if err != nil {
				return nil, err
			}
			return service.HydrateGitWorkspace(ctx.cmd.Context(), tifs.GitWorkspaceHydrateOptions{Profile: profile, TargetPath: targetPath, Timeout: timeout})
		},
	}, info)
	cmd.Flags().String("target-path", "", "The workspace path with a file system mounted.")
	cmd.Flags().Duration("timeout", 30*time.Minute, "The maximum hydrate duration.")
	markUsageRequired(cmd, "target-path")
	return cmd
}

func newGitAddWorktreeCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "add-git-worktree",
		Short:      "Fast add a linked fs-git worktree in a mounted file system path.",
		Mutation:   mutatingCommand,
		Permission: authz.FSGitWorkspaceWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			opts, err := gitWorktreeAddOptions(ctx, profile)
			if err != nil {
				return nil, err
			}
			return service.AddGitWorktree(ctx.cmd.Context(), opts)
		},
	}, info)
	cmd.Flags().String("base-path", "", "The mounted file system path of the base git workspace.")
	cmd.Flags().String("worktree-path", "", "The mounted file system path for the linked worktree.")
	cmd.Flags().String("branch-name", "", "Create a branch for the linked worktree.")
	cmd.Flags().Bool("detach", false, "Create a detached linked worktree.")
	cmd.Flags().Bool("blobless", false, "Blobless requirement for the base workspace.")
	cmd.Flags().String("hydrate", "auto", "Blobless hydrate mode: auto, background, sync, or off")
	cmd.Flags().String("commit-ish", "", "Optional commit-ish for the linked worktree")
	markUsageRequired(cmd, "base-path", "worktree-path")
	return cmd
}

func newGitRemoveWorktreeCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "remove-git-worktree",
		Short:      "Remove a linked fs-git worktree without recursive clean-tree deletes.",
		Mutation:   mutatingCommand,
		Permission: authz.FSGitWorkspaceWrite,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			worktreePath, err := ctx.StringFlag("worktree-path")
			if err != nil {
				return nil, err
			}
			force, err := ctx.BoolFlag("force")
			if err != nil {
				return nil, err
			}
			return service.RemoveGitWorktree(ctx.cmd.Context(), tifs.GitWorktreeRemoveOptions{Profile: profile, WorktreePath: worktreePath, Force: force})
		},
	}, info)
	cmd.Flags().String("worktree-path", "", "Mounted file system path of the linked worktree.")
	cmd.Flags().Bool("force", false, "Remove even when the linked worktree has local changes.")
	markUsageRequired(cmd, "worktree-path")
	return cmd
}

func gitWorkspaceCloneOptions(ctx commandContext, profile *config.Profile) (tifs.GitWorkspaceCloneOptions, error) {
	repoURL, err := ctx.StringFlag("repo-url")
	if err != nil {
		return tifs.GitWorkspaceCloneOptions{}, err
	}
	targetPath, err := ctx.StringFlag("target-path")
	if err != nil {
		return tifs.GitWorkspaceCloneOptions{}, err
	}
	blobless, err := ctx.BoolFlag("blobless")
	if err != nil {
		return tifs.GitWorkspaceCloneOptions{}, err
	}
	hydrate, err := ctx.StringFlag("hydrate")
	if err != nil {
		return tifs.GitWorkspaceCloneOptions{}, err
	}
	return tifs.GitWorkspaceCloneOptions{Profile: profile, RepoURL: repoURL, TargetPath: targetPath, Blobless: blobless, HydrateMode: hydrate}, nil
}

func gitWorktreeAddOptions(ctx commandContext, profile *config.Profile) (tifs.GitWorktreeAddOptions, error) {
	basePath, err := ctx.StringFlag("base-path")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	worktreePath, err := ctx.StringFlag("worktree-path")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	branchName, err := ctx.StringFlag("branch-name")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	detach, err := ctx.BoolFlag("detach")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	blobless, err := ctx.BoolFlag("blobless")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	hydrate, err := ctx.StringFlag("hydrate")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	commitISH, err := ctx.StringFlag("commit-ish")
	if err != nil {
		return tifs.GitWorktreeAddOptions{}, err
	}
	return tifs.GitWorktreeAddOptions{
		Profile:      profile,
		BasePath:     basePath,
		WorktreePath: worktreePath,
		BranchName:   branchName,
		Detach:       detach,
		Blobless:     blobless,
		HydrateMode:  hydrate,
		CommitISH:    commitISH,
	}, nil
}

func newFSJournalCommand(info version.Info) *cobra.Command {
	cmd := newParentCommand("fs-journal", "Manage FS journals.", info)
	commands := []*cobra.Command{
		newJournalCreateCommand(info),
		newJournalAppendEntriesCommand(info),
		newJournalReadEntriesCommand(info),
		newJournalSearchEntriesCommand(info),
		newJournalVerifyCommand(info),
	}
	addFSSelectorFlags(commands)
	addFSAuthFlags(commands)
	cmd.AddCommand(commands...)
	return cmd
}

func newJournalCreateCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "create-journal",
		Short:      "Create a file system journal.",
		Mutation:   mutatingCommand,
		Permission: authz.FSJournalCreate,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			journalID, err := ctx.StringFlag("journal-id")
			if err != nil {
				return nil, err
			}
			journalKind, err := ctx.StringFlag("journal-kind")
			if err != nil {
				return nil, err
			}
			title, err := ctx.StringFlag("title")
			if err != nil {
				return nil, err
			}
			actor, err := ctx.StringFlag("actor")
			if err != nil {
				return nil, err
			}
			labels, err := ctx.StringArrayFlag("label")
			if err != nil {
				return nil, err
			}
			return service.CreateJournal(ctx.cmd.Context(), tifs.JournalCreateOptions{
				Profile:     profile,
				JournalID:   journalID,
				JournalKind: journalKind,
				Title:       title,
				Actor:       actor,
				Labels:      labels,
			})
		},
	}, info)
	cmd.Flags().String("journal-id", "", "Journal ID; auto generated when omitted.")
	cmd.Flags().String("journal-kind", "agent", "Journal kind.")
	cmd.Flags().String("title", "", "Journal title.")
	cmd.Flags().String("actor", "", "Actor in the form type:id.")
	cmd.Flags().StringArray("label", nil, "Journal label key=value; repeatable.")
	return cmd
}

func newJournalAppendEntriesCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "append-journal-entries",
		Short:      "Append JSON journal entries.",
		Mutation:   mutatingCommand,
		Permission: authz.FSJournalAppend,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			journalID, err := ctx.StringFlag("journal-id")
			if err != nil {
				return nil, err
			}
			idempotencyKey, err := ctx.StringFlag("idempotency-key")
			if err != nil {
				return nil, err
			}
			entryType, err := ctx.StringFlag("entry-type")
			if err != nil {
				return nil, err
			}
			source, err := ctx.StringFlag("source")
			if err != nil {
				return nil, err
			}
			subjects, err := ctx.StringArrayFlag("subject")
			if err != nil {
				return nil, err
			}
			entryJSON, err := ctx.StringArrayFlag("entry-json")
			if err != nil {
				return nil, err
			}
			jsonArray, err := ctx.BoolFlag("json-array")
			if err != nil {
				return nil, err
			}
			return service.AppendJournalEntries(ctx.cmd.Context(), tifs.JournalAppendOptions{
				Profile:        profile,
				JournalID:      journalID,
				IdempotencyKey: idempotencyKey,
				EntryType:      entryType,
				Source:         source,
				Subjects:       subjects,
				EntryJSON:      entryJSON,
				JSONArray:      jsonArray,
				Stdin:          ctx.cmd.InOrStdin(),
			})
		},
	}, info)
	cmd.Flags().String("journal-id", "", "The journal ID.")
	cmd.Flags().String("idempotency-key", "", "Append idempotency key; generated when omitted.")
	cmd.Flags().String("entry-type", "", "Default entry type for entries missing type.")
	cmd.Flags().String("source", "", "Entry source.")
	cmd.Flags().StringArray("subject", nil, "Entry subject; repeatable.")
	cmd.Flags().StringArray("entry-json", nil, "JSON journal entry; repeatable.")
	cmd.Flags().Bool("json-array", false, "Read a JSON array from stdin instead of JSONL.")
	markUsageRequired(cmd, "journal-id")
	return cmd
}

func newJournalReadEntriesCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "read-journal-entries",
		Short:      "Read entries from a file system journal.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSJournalRead,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			journalID, err := ctx.StringFlag("journal-id")
			if err != nil {
				return nil, err
			}
			afterSeq, err := ctx.Int64Flag("after-seq")
			if err != nil {
				return nil, err
			}
			limit, err := ctx.Int32Flag("limit")
			if err != nil {
				return nil, err
			}
			return service.ReadJournalEntries(ctx.cmd.Context(), tifs.JournalReadOptions{
				Profile:   profile,
				JournalID: journalID,
				AfterSeq:  afterSeq,
				Limit:     int(limit),
			})
		},
	}, info)
	cmd.Flags().String("journal-id", "", "The journal ID.")
	cmd.Flags().Int64("after-seq", 0, "Read journal entries after the specified sequence#.")
	cmd.Flags().Int32("limit", 100, "The maximum number of entries to read.")
	markUsageRequired(cmd, "journal-id")
	return cmd
}

func newJournalSearchEntriesCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "search-journal-entries",
		Short:      "Search file system journal entries.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSJournalSearch,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			entryType, err := ctx.StringFlag("entry-type")
			if err != nil {
				return nil, err
			}
			status, err := ctx.StringFlag("status")
			if err != nil {
				return nil, err
			}
			journalKind, err := ctx.StringFlag("journal-kind")
			if err != nil {
				return nil, err
			}
			actor, err := ctx.StringFlag("actor")
			if err != nil {
				return nil, err
			}
			subjects, err := ctx.StringArrayFlag("subject")
			if err != nil {
				return nil, err
			}
			labels, err := ctx.StringArrayFlag("label")
			if err != nil {
				return nil, err
			}
			since, err := ctx.StringFlag("since")
			if err != nil {
				return nil, err
			}
			until, err := ctx.StringFlag("until")
			if err != nil {
				return nil, err
			}
			limit, err := ctx.Int32Flag("limit")
			if err != nil {
				return nil, err
			}
			cursor, err := ctx.StringFlag("cursor")
			if err != nil {
				return nil, err
			}
			includeEntries, err := ctx.BoolFlag("include-entries")
			if err != nil {
				return nil, err
			}
			return service.SearchJournal(ctx.cmd.Context(), tifs.JournalSearchOptions{
				Profile:        profile,
				EntryType:      entryType,
				Status:         status,
				JournalKind:    journalKind,
				Actor:          actor,
				Subjects:       subjects,
				Labels:         labels,
				Since:          since,
				Until:          until,
				Limit:          int(limit),
				Cursor:         cursor,
				IncludeEntries: includeEntries,
			})
		},
	}, info)
	cmd.Flags().String("entry-type", "", "Journal entry type filter.")
	cmd.Flags().String("status", "", "Journal entry status filter.")
	cmd.Flags().String("journal-kind", "", "Journal kind filter.")
	cmd.Flags().String("actor", "", "Actor in the form type:id.")
	cmd.Flags().StringArray("subject", nil, "Journal entry subject filter; repeatable.")
	cmd.Flags().StringArray("label", nil, "Journal entry label filter key=value; repeatable.")
	cmd.Flags().String("since", "", "Relative duration or RFC3339 lower time bound.")
	cmd.Flags().String("until", "", "RFC3339 upper time bound.")
	cmd.Flags().Int32("limit", 100, "The maximum number of matches to read.")
	cmd.Flags().String("cursor", "", "The cursor for pagination.")
	cmd.Flags().Bool("include-entries", false, "Toggle to include full entry payloads.")
	return cmd
}

func newJournalVerifyCommand(info version.Info) *cobra.Command {
	cmd := newControlPlaneCommand(controlPlaneCommandSpec{
		Use:        "verify-journal",
		Short:      "Verify a file system journal hash chain.",
		Mutation:   readOnlyCommand,
		Permission: authz.FSJournalVerify,
		Run: func(ctx commandContext) (any, error) {
			service, profile, err := fsAdjunctServiceAndProfile(ctx)
			if err != nil {
				return nil, err
			}
			journalID, err := ctx.StringFlag("journal-id")
			if err != nil {
				return nil, err
			}
			return service.VerifyJournal(ctx.cmd.Context(), tifs.JournalVerifyOptions{
				Profile:   profile,
				JournalID: journalID,
			})
		},
	}, info)
	cmd.Flags().String("journal-id", "", "Journal ID")
	markUsageRequired(cmd, "journal-id")
	return cmd
}
