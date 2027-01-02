package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/ceilingfish/lumberjack/internal/cli"
	"github.com/ceilingfish/lumberjack/internal/present"
	"github.com/ceilingfish/lumberjack/internal/setup"
	"github.com/ceilingfish/lumberjack/pkg/client"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"github.com/spf13/cobra"
)

func newSetupRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Run the current worktree's setup command",
		Long: "Runs the setup command that applies to the current worktree: `remote` " +
			"for a worktree sync created for a pull request, `local` for any other. " +
			"It runs without asking when it matches the default branch's, when it is " +
			"a `local` command matching the main checkout's, or when its " +
			setup.ConfigFileName + " has been trusted; otherwise it is shown and " +
			"confirmed first.",
		Args: cobra.NoArgs,
		RunE: runSetupRun,
	}
}

func runSetupRun(cmd *cobra.Command, _ []string) error {
	format, err := cli.OutputFormat(cmd)
	if err != nil {
		return err
	}
	return cli.WithClient(cmd, func(ctx context.Context, cl *client.Client) error {
		ws, approved, err := approvedSetup(ctx, cmd, cl)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if !approved {
			return present.WriteMessage(out, format, "Setup was not run.")
		}
		repository, directory := ws.GetRepositoryPath(), ws.GetDirectoryPath()
		if ws.GetCommand() == "" {
			if err := cl.RecordSetupResult(ctx, repository, directory, nil); err != nil {
				return err
			}
			return present.WriteMessage(out, format, "No setup command applies to this worktree.")
		}
		runErr := setup.Run(ctx, ws.GetCommand(), setup.Options{
			RepositoryPath: repository,
			WorktreePath:   directory,
			CommandTimeout: setup.ManualCommandTimeout,
			Output:         cmd.ErrOrStderr(),
		})
		if err := ctx.Err(); err != nil {
			return err
		}
		if runErr != nil {
			runErr = fmt.Errorf("%s command failed: %w", ws.GetSetupKey(), runErr)
		}
		if err := errors.Join(runErr, cl.RecordSetupResult(ctx, repository, directory, runErr)); err != nil {
			return err
		}
		return present.WriteMessage(out, format, "Setup succeeded in "+directory)
	})
}

func approvedSetup(ctx context.Context, cmd *cobra.Command, cl *client.Client) (ws *lumberjackv1.WorktreeSetup, approved bool, err error) {
	for {
		ws, err := cli.CurrentWorktreeSetup(ctx, cl)
		if err != nil {
			return nil, false, err
		}
		if ws.GetTrusted() {
			return ws, true, nil
		}
		if !cli.InteractiveTerminal() {
			return nil, false, fmt.Errorf("the setup command in %s is not trusted and there is no terminal to ask on; "+
				"review it, then run `lumberjack setup-steps trust`", ws.GetConfigPath())
		}
		if !cli.ConfirmSetup(cmd, []*lumberjackv1.WorktreeSetup{ws}) {
			return ws, false, nil
		}
		resp, err := cl.SetSetupConsent(ctx, ws.GetRepositoryPath(), ws.GetChecksum(), ws.GetDirectoryPath())
		if err != nil {
			return nil, false, err
		}
		if resp.GetAccepted() {
			return ws, true, cli.ReportSetups(cmd, resp.GetSetups())
		}
		if err := cli.ReportChangedSetup(cmd); err != nil {
			return nil, false, err
		}
	}
}
