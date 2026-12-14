package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/env"
	"github.com/manovaspace/orbit-cli/pkg/output"
	"github.com/manovaspace/orbit-cli/pkg/render"
	updaterapp "github.com/manovaspace/orbit-cli/pkg/updater/application"
	updaterdomain "github.com/manovaspace/orbit-cli/pkg/updater/domain"
	"github.com/manovaspace/orbit-cli/pkg/updater/infrastructure/releases"
	workspaceapp "github.com/manovaspace/orbit-cli/pkg/workspace/application"
	workspacedomain "github.com/manovaspace/orbit-cli/pkg/workspace/domain"
	"github.com/spf13/cobra"
)

// releaseUpdater is the seam through which update and self-update reach the
// release API and the binary replacement.
var releaseUpdater updaterapp.Updater = releases.New()

type updateSyncJSON struct {
	ManifestFound bool                         `json:"manifestFound"`
	Results       []workspacedomain.SyncResult `json:"results"`
	UpToDate      int                          `json:"upToDate"`
	FastForwarded int                          `json:"fastForwarded"`
	Skipped       int                          `json:"skipped"`
	Failed        int                          `json:"failed"`
}

type updateMigrationJSON struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Success     bool   `json:"success"`
	Error       string `json:"error,omitempty"`
}

type updateEnvJSON struct {
	Schemas        int `json:"schemas"`
	ValidSchemas   int `json:"validSchemas"`
	ValidationErrs int `json:"validationErrors"`
}

type updateJSON struct {
	SelfUpdate       *updaterdomain.UpdateCheckResult `json:"selfUpdate,omitempty"`
	SelfUpdateError  string                           `json:"selfUpdateError,omitempty"`
	Sync             *updateSyncJSON                  `json:"sync,omitempty"`
	SyncError        string                           `json:"syncError,omitempty"`
	Migrations       []updateMigrationJSON            `json:"migrations,omitempty"`
	MigrationError   string                           `json:"migrationError,omitempty"`
	Environment      *updateEnvJSON                   `json:"environment,omitempty"`
	EnvironmentError string                           `json:"environmentError,omitempty"`
}

func newUpdateCmd() *cobra.Command {
	var (
		manifestFlag   string
		skipSelfUpdate bool
		skipSync       bool
		skipMigrate    bool
		skipEnv        bool
		concurrency    int
		jsonFlag       bool
	)

	cmd := &cobra.Command{
		Use:   "update",
		Short: "Unified workspace update (CLI, git branches, migrations, and env validation)",
		Long: `Performs a full workspace synchronization and verification:
  1. Checks for Orbit CLI updates
  2. Synchronizes all clean default git branches from origin
  3. Executes pending workspace migrations (.orbit/migrations.json)
  4. Validates project .env files against .env.schema.yaml contracts`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			p := render.NewPrinter(out)
			workspaceRoot := findWorkspaceRoot("")
			manifestPath := findManifestPath(workspaceRoot, manifestFlag)
			data := updateJSON{}
			var failures []string

			if !jsonFlag {
				p.Title("Orbit Unified Workspace Update")
				p.KV("Workspace Root", subtleStyle.Render(workspaceRoot))
			}

			// Phase 1: CLI Version Check
			if !skipSelfUpdate {
				if !jsonFlag {
					p.Section("1/4 CLI Version Check")
				}
				res, err := (&updaterapp.Service{Updater: releaseUpdater, Out: io.Discard}).Check(cmd.Context(), updaterapp.CheckInput{CurrentVersion: version})
				if err != nil {
					data.SelfUpdateError = err.Error()
					if !jsonFlag {
						p.Line(render.StatusWarn, "Could not check for CLI updates: "+err.Error())
					}
				} else {
					data.SelfUpdate = res
					if !jsonFlag {
						if res.HasUpdate {
							p.Line(render.StatusInfo, fmt.Sprintf("%s (Current: %s → Latest: %s)",
								warningStyle.Render("A newer version of Orbit CLI is available!"),
								codeStyle.Render(formatVersion(version)),
								codeStyle.Render(formatVersion(res.LatestVersion)),
							))
							p.Line(render.StatusInfo, "Run "+boldStyle.Render("orbit self-update")+" to upgrade.")
						} else {
							p.Line(render.StatusOK, "CLI is up to date ("+subtleStyle.Render(formatVersion(version))+")")
						}
					}
				}
				if !jsonFlag {
					p.Blank()
				}
			}

			// Phase 2: Git Sync
			if !skipSync {
				if !jsonFlag {
					p.Section("2/4 Workspace Git Sync")
				}
				syncOut, syncErr := newWorkspaceService(io.Discard).SyncAll(cmd.Context(), workspaceapp.SyncAllInput{
					WorkspaceRoot: workspaceRoot,
					ManifestPath:  manifestPath,
					Concurrency:   concurrency,
				})
				syncData := &updateSyncJSON{ManifestFound: syncOut.ManifestFound, Results: syncOut.Results}
				if syncData.Results == nil {
					syncData.Results = []workspacedomain.SyncResult{}
				}
				for _, sr := range syncOut.Results {
					switch {
					case sr.Success && sr.FastForwarded:
						syncData.FastForwarded++
					case sr.Success:
						syncData.UpToDate++
					case sr.SkippedReason != "":
						syncData.Skipped++
					default:
						syncData.Failed++
					}
				}
				data.Sync = syncData

				switch {
				case !syncOut.ManifestFound:
					if !jsonFlag {
						p.Line(render.StatusWarn, fmt.Sprintf("Manifest %s not found (skipping git sync)", manifestPath))
					}
				case syncErr != nil:
					data.SyncError = syncErr.Error()
					failures = append(failures, "sync failed: "+syncErr.Error())
					if !jsonFlag {
						p.Line(render.StatusFail, "Failed to parse manifest: "+syncErr.Error())
					}
				default:
					if syncData.Failed > 0 {
						failures = append(failures, fmt.Sprintf("%d repo sync(s) failed", syncData.Failed))
					}
					if !jsonFlag {
						for _, sr := range syncOut.Results {
							switch {
							case sr.Success && sr.FastForwarded:
								p.Line(render.StatusOK, boldStyle.Render(sr.Name)+": fast-forwarded")
							case sr.Success:
							case sr.SkippedReason != "":
							default:
								p.Line(render.StatusFail, boldStyle.Render(sr.Name)+": "+sr.Error)
							}
						}

						syncStatus := render.StatusOK
						if syncData.Failed > 0 {
							syncStatus = render.StatusFail
						}
						p.Line(syncStatus, fmt.Sprintf("Synced %d repos: %d up to date, %d updated, %d skipped, %d failed",
							len(syncOut.Targets), syncData.UpToDate, syncData.FastForwarded, syncData.Skipped, syncData.Failed))
					}
				}
				if syncOut.ManifestFound && syncErr == nil && syncData.Failed == 0 {
					goWorkChanged, goWorkWarnings := refreshGoWorkAfterSync(cmd.Context(), workspaceRoot)
					if jsonFlag {
						for _, msg := range goWorkWarnings {
							fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", msg)
						}
					} else {
						if goWorkChanged {
							p.Line(render.StatusOK, "go.work regenerated")
						}
						for _, msg := range goWorkWarnings {
							p.Line(render.StatusWarn, msg)
						}
					}
				}
				if !jsonFlag {
					p.Blank()
				}
			}

			// Phase 3: Workspace Migrations
			if !skipMigrate {
				if !jsonFlag {
					p.Section("3/4 Workspace Migrations")
				}
				migResults, err := runWorkspaceMigrations(workspaceRoot)
				if err != nil {
					data.MigrationError = err.Error()
					failures = append(failures, "migration failed: "+err.Error())
					if !jsonFlag {
						p.Line(render.StatusFail, "Migration error: "+err.Error())
					}
				} else if len(migResults) == 0 {
					if !jsonFlag {
						p.Line(render.StatusOK, "All migrations up to date (0 pending)")
					}
				} else {
					failedMigrations := 0
					for _, mr := range migResults {
						if !mr.Success {
							failedMigrations++
						}
						data.Migrations = append(data.Migrations, updateMigrationJSON{
							ID:          mr.ID,
							Description: mr.Description,
							Success:     mr.Success,
							Error:       mr.Error,
						})
						if !jsonFlag {
							if mr.Success {
								p.Line(render.StatusOK, "Applied: "+boldStyle.Render(mr.ID)+" ("+mr.Description+")")
							} else {
								p.Line(render.StatusFail, "Failed: "+boldStyle.Render(mr.ID)+" ("+mr.Error+")")
							}
						}
					}
					if failedMigrations > 0 {
						failures = append(failures, fmt.Sprintf("%d migration(s) failed", failedMigrations))
					}
				}
				if !jsonFlag {
					p.Blank()
				}
			}

			// Phase 4: Environment Validation
			if !skipEnv {
				if !jsonFlag {
					p.Section("4/4 Environment Validation")
				}
				schemas, err := env.FindSchemas(workspaceRoot)
				if err != nil {
					envErr := clierr.Wrap(err, clierr.Failed("schema discovery failed"))
					data.EnvironmentError = envErr.Error()
					if jsonFlag {
						env := output.Failure(envErr)
						env.Data = data
						_ = output.Write(out, env)
					}
					return envErr
				}
				envData := &updateEnvJSON{Schemas: len(schemas)}
				data.Environment = envData
				if len(schemas) == 0 {
					if !jsonFlag {
						p.Line(render.StatusInfo, "Environment unverified: no .env.schema.yaml contracts found")
					}
				} else {
					validSchemas := 0
					envErrors := 0

					for _, sp := range schemas {
						dir := filepath.Dir(sp)
						relDir, _ := filepath.Rel(workspaceRoot, dir)
						schema, err := env.LoadSchema(sp)
						if err != nil {
							envErrors++
							if !jsonFlag {
								p.Line(render.StatusFail, fmt.Sprintf("%s: failed to load schema: %v", boldStyle.Render(relDir), err))
							}
							continue
						}

						envPath := filepath.Join(dir, ".env")
						vErrs := env.Validate(envPath, schema)
						if len(vErrs) == 0 {
							validSchemas++
						} else {
							envErrors += len(vErrs)
							if !jsonFlag {
								p.Line(render.StatusFail, fmt.Sprintf("%s: %d validation error(s)", boldStyle.Render(relDir), len(vErrs)))
							}
						}
					}

					envData.ValidSchemas = validSchemas
					envData.ValidationErrs = envErrors
					if envErrors > 0 {
						failures = append(failures, fmt.Sprintf("%d environment validation error(s)", envErrors))
					}
					if !jsonFlag {
						if envErrors == 0 {
							p.Line(render.StatusOK, fmt.Sprintf("All %d environment files valid against schemas", validSchemas))
						} else {
							p.Line(render.StatusFail, fmt.Sprintf("%d environment validation error(s) detected. Run 'orbit env check' for details.", envErrors))
						}
					}
				}
				if !jsonFlag {
					p.Blank()
				}
			}

			if len(failures) > 0 {
				updateErr := clierr.Failed(strings.Join(failures, "; "))
				if jsonFlag {
					env := output.Failure(updateErr)
					env.Data = data
					if err := output.Write(out, env); err != nil {
						return err
					}
					return updateErr
				}
				p.Line(render.StatusFail, "Workspace update completed with errors.")
				if err := p.Err(); err != nil {
					return err
				}
				return updateErr
			}

			if jsonFlag {
				return output.Write(out, output.Success(data))
			}
			p.Line(render.StatusOK, "Workspace update process completed.")
			return p.Err()
		},
	}

	cmd.Flags().StringVar(&manifestFlag, "manifest", "", "Path to workspace.yaml (default: <workspaceRoot>/workspace.yaml)")
	cmd.Flags().BoolVar(&skipSelfUpdate, "skip-selfupdate", false, "Skip CLI update check")
	cmd.Flags().BoolVar(&skipSync, "skip-sync", false, "Skip workspace git sync")
	cmd.Flags().BoolVar(&skipMigrate, "skip-migrate", false, "Skip workspace migrations")
	cmd.Flags().BoolVar(&skipEnv, "skip-env", false, "Skip environment validation")
	cmd.Flags().IntVar(&concurrency, "concurrency", 4, "Concurrent git sync workers")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Print the result as a JSON envelope")

	return cmd
}

func formatVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "dev" {
		return "dev"
	}
	return "v" + strings.TrimPrefix(v, "v")
}
