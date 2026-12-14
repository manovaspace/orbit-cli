package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/output"
	prdomain "github.com/manovaspace/orbit-cli/pkg/pr/domain"
	"github.com/manovaspace/orbit-cli/pkg/release"
	"github.com/manovaspace/orbit-cli/pkg/release/application"
	"github.com/manovaspace/orbit-cli/pkg/render"
	"github.com/manovaspace/orbit-cli/pkg/runner"
	"github.com/spf13/cobra"
)

// releaseRunner is the seam through which the release commands reach gh, git
// and psql. The gate timings are package-level so command tests run instantly.
var (
	releaseRunner          runner.Runner       = runner.Exec{}
	releaseSleep           func(time.Duration) = time.Sleep
	releaseNow             func() time.Time    = time.Now
	releasePollInterval                        = 10 * time.Second
	releaseRegisterWindow                      = 60 * time.Second
	releaseWaitTimeout                         = 20 * time.Minute
	releaseWorkspacePaths  func(manifest string) (root, manifestPath string)
	releaseNewDatabaseName func() string
	releaseTester          application.Tester
)

func init() {
	releaseWorkspacePaths = func(manifest string) (string, string) {
		root := findWorkspaceRoot("")
		return root, findManifestPath(root, manifest)
	}
}

func releaseUI() application.UI {
	return application.UI{
		Arrow: iconArrow,
		OK:    iconOK,
		Warn:  iconWarn,
		Title: func(text string) string { return titleStyle.Render(text) },
		Bold:  func(text string) string { return boldStyle.Render(text) },
	}
}

func newReleaseService(out io.Writer, manifest string) *application.Service {
	root, manifestPath := releaseWorkspacePaths(manifest)
	svc := release.NewService(root, manifestPath, releaseRunner, out, releaseUI())
	svc.Sleep = releaseSleep
	svc.Now = releaseNow
	svc.PollInterval = releasePollInterval
	svc.RegisterWindow = releaseRegisterWindow
	svc.WaitTimeout = releaseWaitTimeout
	if releaseNewDatabaseName != nil {
		svc.NewDatabaseName = releaseNewDatabaseName
	}
	if releaseTester != nil {
		svc.Tester = releaseTester
	}
	return svc
}

func newReleaseCmd() *cobra.Command {
	var manifestFlag string

	cmd := &cobra.Command{
		Use:   "release",
		Short: "Inspect and promote release pull requests and demo branches",
		Long: "Watch the release-tier check of the bot release pull request, promote main to demo, " +
			"stage main into release, and merge the release pull request. Changesets and release-please " +
			"open one release pull request into main per repository; repositories with a release branch " +
			"stage main into release.",
	}
	cmd.PersistentFlags().StringVar(&manifestFlag, "manifest", "", "Path to workspace.yaml")

	cmd.AddCommand(newReleaseStatusCmd(&manifestFlag))
	cmd.AddCommand(newReleaseCheckCmd(&manifestFlag))
	cmd.AddCommand(newReleaseDemoCmd(&manifestFlag))
	cmd.AddCommand(newReleaseProdCmd(&manifestFlag))
	cmd.AddCommand(newReleaseStagingCmd(&manifestFlag))
	return cmd
}

func newReleaseStatusCmd(manifestFlag *string) *cobra.Command {
	var jsonFlag bool
	cmd := &cobra.Command{
		Use:   "status [repo]",
		Short: "Report the release pull request, demo branch and last publish or deploy run",
		Long: "Reads the default branch SHA, latest tag, open release pull request and its checks, " +
			"the demo branch's distance from main, and the last publish or deploy workflow run. " +
			"With no repository it checks every repository that has a release setup. Exit 2 means " +
			"something could not be read.",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			selector := ""
			if len(args) > 0 {
				selector = args[0]
			}
			res, err := newReleaseService(out, *manifestFlag).Status(cmd.Context(), selector)
			if jsonFlag {
				return writeReleaseResult(out, res, err)
			}
			p := render.NewPrinter(out)
			renderReleaseStatus(p, res)
			if renderErr := p.Err(); renderErr != nil {
				return renderErr
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Print the result as a JSON envelope")
	return cmd
}

func newReleaseCheckCmd(manifestFlag *string) *cobra.Command {
	var (
		localFlag bool
		jsonFlag  bool
		waitFlag  time.Duration
	)
	cmd := &cobra.Command{
		Use:   "check [repo]",
		Short: "Watch the release-tier check, or run the release tier against the local dev services",
		Long: "Without --local, polls the open release pull request's checks until two consecutive " +
			"polls report the same complete set. Exit 0 means pass, 1 means failure, 2 means no " +
			"release pull request or no checks. With --local, creates a throwaway database in the " +
			"existing dev Postgres, runs the repository's release tier against the dev Postgres, " +
			"Redis and NATS, and drops the database in every case. It starts no containers.",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			uiOut := io.Writer(out)
			if jsonFlag {
				uiOut = io.Discard
			}
			selector := ""
			if len(args) > 0 {
				selector = args[0]
			}
			res, err := newReleaseService(uiOut, *manifestFlag).Check(cmd.Context(), selector, localFlag, prdomain.MergeOptions{
				Wait:        true,
				WaitTimeout: waitFlag,
			})
			if jsonFlag {
				return writeReleaseResult(out, res, err)
			}
			p := render.NewPrinter(out)
			renderReleaseCheck(p, res)
			if renderErr := p.Err(); renderErr != nil {
				return renderErr
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&localFlag, "local", false, "Run the release tier against the existing dev Postgres, Redis and NATS")
	cmd.Flags().DurationVar(&waitFlag, "wait-timeout", releaseWaitTimeout, "Maximum time to wait for release checks")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Print the result as a JSON envelope")
	return cmd
}

func newReleaseDemoCmd(manifestFlag *string) *cobra.Command {
	var (
		jsonFlag   bool
		override   string
		methodFlag string
		waitFlag   time.Duration
	)
	cmd := &cobra.Command{
		Use:   "demo <repo>",
		Short: "Promote main to demo through a pull request",
		Long: "Opens a pull request from main to demo, creating demo from main when it is missing, " +
			"and merges it after the main commit's checks pass. The gate reads the checks of the " +
			"main commit being promoted, not the pull request's checks. A main commit needs no CI " +
			"check: only failed or pending checks refuse the promotion.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			uiOut := io.Writer(out)
			if jsonFlag {
				uiOut = io.Discard
			}
			method, err := releaseMethod(methodFlag)
			if err != nil {
				if jsonFlag {
					_ = output.Write(out, output.Failure(err))
				}
				return err
			}
			res, err := newReleaseService(uiOut, *manifestFlag).Demo(cmd.Context(), args[0], method, prdomain.MergeOptions{
				Override:    override,
				OverrideSet: cmd.Flags().Changed("override"),
				Wait:        true,
				WaitTimeout: waitFlag,
			})
			if jsonFlag {
				return writeReleaseResult(out, res, err)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&override, "override", "", "Merge despite failing checks and record the reason as a PR comment")
	cmd.Flags().StringVar(&methodFlag, "method", "merge", "Merge method (merge only)")
	cmd.Flags().DurationVar(&waitFlag, "wait-timeout", releaseWaitTimeout, "Maximum time to wait for pending commit checks")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Print the result as a JSON envelope")
	return cmd
}

func newReleaseStagingCmd(manifestFlag *string) *cobra.Command {
	var jsonFlag bool
	cmd := &cobra.Command{
		Use:   "staging <repo>",
		Short: "Open the pull request that stages main into release",
		Long: "Opens a pull request from main into the long-lived release branch when none is open, " +
			"and prints its URL. It never merges: merge it with 'orbit pr merge <n> --method merge'. " +
			"The release branch must already exist on origin; the command refuses otherwise.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			uiOut := io.Writer(out)
			if jsonFlag {
				uiOut = io.Discard
			}
			res, err := newReleaseService(uiOut, *manifestFlag).Staging(cmd.Context(), args[0])
			if jsonFlag {
				return writeReleaseResult(out, res, err)
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Print the result as a JSON envelope")
	return cmd
}

func newReleaseProdCmd(manifestFlag *string) *cobra.Command {
	var (
		jsonFlag   bool
		override   string
		allowNo    bool
		methodFlag string
		waitFlag   time.Duration
	)
	cmd := &cobra.Command{
		Use:   "prod <repo> [tag]",
		Short: "Merge the open release pull request, or check a tag for production",
		Long: "Without a tag, merges the open release pull request through the same gate as 'orbit pr merge'. " +
			"For a Changesets library it then dispatches publish.yml; the owner still approves the " +
			"npm-publish environment and the CLI never approves it. With a tag, checks that the tag " +
			"exists on origin and is on release: a tag that is not on release is refused, and a tag " +
			"on release exits 2 because no production deploy target is configured yet.",
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if len(args) == 2 {
				return runReleaseProdTag(cmd, out, *manifestFlag, args[0], args[1], jsonFlag)
			}
			uiOut := io.Writer(out)
			if jsonFlag {
				uiOut = io.Discard
			}
			method, err := releaseMethod(methodFlag)
			if err != nil {
				if jsonFlag {
					_ = output.Write(out, output.Failure(err))
				}
				return err
			}
			res, err := newReleaseService(uiOut, *manifestFlag).Prod(cmd.Context(), args[0], method, prdomain.MergeOptions{
				Override:      override,
				OverrideSet:   cmd.Flags().Changed("override"),
				AllowNoChecks: allowNo,
				Wait:          true,
				WaitTimeout:   waitFlag,
			})
			if jsonFlag {
				return writeReleaseResult(out, res, err)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&override, "override", "", "Merge despite failing checks and record the reason as a PR comment")
	cmd.Flags().BoolVar(&allowNo, "allow-no-checks", false, "Allow a release or Renovate pull request that reports no checks to merge")
	cmd.Flags().StringVar(&methodFlag, "method", "merge", "Merge method (merge, squash, rebase, rebase-merge)")
	cmd.Flags().DurationVar(&waitFlag, "wait-timeout", releaseWaitTimeout, "Maximum time to wait for release checks")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Print the result as a JSON envelope")
	return cmd
}

// runReleaseProdTag runs `release prod <repo> <tag>`. The merge flags belong to
// the one-argument form, so they are refused here instead of being ignored.
func runReleaseProdTag(cmd *cobra.Command, out io.Writer, manifest, repo, tag string, jsonFlag bool) error {
	uiOut := io.Writer(out)
	if jsonFlag {
		uiOut = io.Discard
	}
	for _, name := range []string{"override", "allow-no-checks", "method", "wait-timeout"} {
		if cmd.Flags().Changed(name) {
			err := clierr.Usage("--" + name + " applies to 'release prod <repo>' without a tag")
			if jsonFlag {
				_ = output.Write(out, output.Failure(err))
			}
			return err
		}
	}
	res, err := newReleaseService(uiOut, manifest).ProdTag(cmd.Context(), repo, tag)
	if jsonFlag {
		return writeReleaseResult(out, res, err)
	}
	return err
}

func releaseMethod(value string) (prdomain.Method, error) {
	method, err := prdomain.ParseMethod(value)
	if err != nil {
		return "", clierr.Usage(err.Error())
	}
	return method, nil
}

// writeReleaseResult writes one JSON envelope. A failed command keeps its data
// so an unverified status still reports what was readable.
func writeReleaseResult(out io.Writer, data any, err error) error {
	if err != nil {
		envelope := output.Failure(err)
		envelope.Data = data
		if writeErr := output.Write(out, envelope); writeErr != nil {
			return writeErr
		}
		return err
	}
	return output.Write(out, output.Success(data))
}

func renderReleaseStatus(p *render.Printer, result application.StatusResult) {
	p.Title(fmt.Sprintf("Release Status — %d repository(ies)", len(result.Repos)))
	if len(result.Repos) == 0 {
		p.Empty("repository with a release setup")
		return
	}
	for _, repo := range result.Repos {
		slug := repo.Slug
		if slug == "" {
			slug = "no GitHub remote"
		}
		p.Section(boldStyle.Render(repo.Name) + " (" + subtleStyle.Render(slug) + ")")
		pairs := [][2]string{
			{"branch:", repo.DefaultBranch + " @ " + shortReleaseSHA(repo.HeadSHA)},
			{"latest tag:", orNone(repo.LatestTag)},
		}
		if repo.ReleasePR != nil {
			pairs = append(pairs, [2]string{"release PR:", fmt.Sprintf("#%d %s -> %s (checks: %s) %s",
				repo.ReleasePR.Number, repo.ReleasePR.Head, repo.ReleasePR.Base,
				repo.ReleasePR.CheckState, repo.ReleasePR.URL)})
		} else {
			pairs = append(pairs, [2]string{"release PR:", "none open"})
		}
		if repo.Demo.Exists {
			pairs = append(pairs, [2]string{"demo:", fmt.Sprintf("exists @ %s, %d commit(s) behind %s",
				shortReleaseSHA(repo.Demo.SHA), repo.Demo.Behind, repo.DefaultBranch)})
		} else {
			pairs = append(pairs, [2]string{"demo:", "branch does not exist"})
		}
		if repo.LastRun != nil {
			pairs = append(pairs, [2]string{"last run:", fmt.Sprintf("%s (%s, %s) %s",
				repo.LastRun.Name, orNone(repo.LastRun.Status), orNone(repo.LastRun.Conclusion), repo.LastRun.URL)})
		} else {
			pairs = append(pairs, [2]string{"last run:", "no publish or deploy run"})
		}
		p.KVs(pairs...)
		if repo.ReleasePR != nil && repo.ReleasePR.CheckState == "no-ci" {
			p.Line(render.StatusWarn, fmt.Sprintf("release PR #%d has no passing CI check, so it is not ready to merge", repo.ReleasePR.Number))
		}
		for _, message := range repo.Unverified {
			p.Line(render.StatusWarn, "unverified: "+message)
		}
	}
}

func renderReleaseCheck(p *render.Printer, result application.CheckOutput) {
	p.Title(fmt.Sprintf("Release Check — %d repository(ies)", len(result.Results)))
	if len(result.Results) == 0 {
		p.Empty("repository with a release setup")
		return
	}
	var passed, failed, unverified int
	for _, res := range result.Results {
		state := res.State
		if state == "" {
			state = "unverified"
		}
		if res.Error != "" {
			if state == "fail" || state == "pending" {
				failed++
				p.Line(render.StatusFail, fmt.Sprintf("%s (%s): %s", res.Repo, state, res.Error))
			} else {
				unverified++
				p.Line(render.StatusUnverified, fmt.Sprintf("%s (%s): %s", res.Repo, state, res.Error))
			}
			continue
		}
		passed++
		p.Line(render.StatusOK, fmt.Sprintf("%s (%s)", res.Repo, state))
	}
	p.Summary(
		render.SummaryPart{Status: render.StatusOK, Count: passed, Label: "passed"},
		render.SummaryPart{Status: render.StatusFail, Count: failed, Label: "failed"},
		render.SummaryPart{Status: render.StatusUnverified, Count: unverified, Label: "unverified"},
	)
}

func shortReleaseSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) <= 7 {
		return orNone(sha)
	}
	return sha[:7]
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}
