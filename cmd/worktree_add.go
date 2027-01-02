package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/ceilingfish/lumberjack/internal/cli"

	"github.com/ceilingfish/lumberjack/internal/present"
	"github.com/ceilingfish/lumberjack/pkg/client"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"github.com/spf13/cobra"
)

func newWorktreeAddCmd() *cobra.Command {
	var repository string

	c := &cobra.Command{
		Use:   "add BRANCH",
		Short: "Create a worktree for a branch",
		Long: "Creates a worktree for BRANCH in the conventional location for the " +
			"tracked repository at the current working directory, or the " +
			"repository named by --repository, then runs the repository's setup " +
			"command in it. BRANCH is checked out from the remote if it exists " +
			"there, from an existing local branch if not, and otherwise created " +
			"off the default branch.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := cli.ResolveRepositoryRef(repository)
			if err != nil {
				return err
			}
			format, err := cli.OutputFormat(cmd)
			if err != nil {
				return err
			}
			return cli.WithClient(cmd, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.AddWorktree(ctx, ref, args[0])
				if err != nil {
					return err
				}
				return reportAddedWorktree(ctx, cmd, cl, ref, format, resp)
			})
		},
	}

	cli.AddRepositoryFlag(c, &repository)
	return c
}

func reportAddedWorktree(
	ctx context.Context, cmd *cobra.Command, cl *client.Client, ref string,
	format present.Format, resp *lumberjackv1.AddWorktreeResponse,
) error {
	out, color := cmd.OutOrStdout(), format == present.Color
	if format != present.JSON {
		if err := writeAddedWorktree(out, color, resp); err != nil {
			return err
		}
	}
	if resp.GetSetupState() == lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED {
		setups, err := cli.ReviewSetups(ctx, cmd, cl, ref, resp.GetDirectoryPath())
		if err != nil {
			return err
		}
		resp.SetupState, resp.SetupError = lumberjackv1.SetupState_SETUP_STATE_SUCCEEDED, ""
		for _, s := range setups {
			if s.GetDirectoryPath() == resp.GetDirectoryPath() {
				resp.SetupState, resp.SetupError = s.GetState(), s.GetError()
			}
		}
	}
	if format == present.JSON {
		return present.WriteJSONObject(out, resp)
	}
	if warning := cli.SetupWarning(resp.GetSetupState(), resp.GetSetupError()); warning != "" {
		_, err := fmt.Fprintln(out, present.StatusWarn("⚠ "+warning, color))
		return err
	}
	return nil
}

func writeAddedWorktree(out io.Writer, color bool, resp *lumberjackv1.AddWorktreeResponse) error {
	verb := "Checked out"
	if resp.GetBranchCreated() {
		verb = "Created branch"
	}
	_, err := fmt.Fprintf(out, "%s %s at %s\n", verb,
		present.Branch(resp.GetBranch(), color), present.Path(resp.GetDirectoryPath(), color))
	return err
}
