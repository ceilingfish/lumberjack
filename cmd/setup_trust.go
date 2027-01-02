package cmd

import (
	"context"
	"fmt"

	"github.com/ceilingfish/lumberjack/internal/cli"
	"github.com/ceilingfish/lumberjack/internal/present"
	"github.com/ceilingfish/lumberjack/internal/setup"
	"github.com/ceilingfish/lumberjack/pkg/client"
	"github.com/spf13/cobra"
)

func newSetupTrustCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "trust",
		Short: "Trust the current worktree's setup config",
		Long: "Records the checksum of the " + setup.ConfigFileName + " governing " +
			"this worktree as one you have agreed to run, so its commands run " +
			"without asking again. Every checksum trusted this way stays trusted. " +
			"Worktrees waiting for it are set up by the next sync.",
		Args: cobra.NoArgs,
		RunE: runSetupTrust,
	}
}

func runSetupTrust(cmd *cobra.Command, _ []string) error {
	format, err := cli.OutputFormat(cmd)
	if err != nil {
		return err
	}
	return cli.WithClient(cmd, func(ctx context.Context, cl *client.Client) error {
		ws, err := cli.CurrentWorktreeSetup(ctx, cl)
		if err != nil {
			return err
		}
		if ws.GetChecksum() == "" {
			return fmt.Errorf("no %s governs %s", setup.ConfigFileName, ws.GetDirectoryPath())
		}
		if _, err := cl.TrustSetupSteps(ctx, ws.GetRepositoryPath(), ws.GetChecksum()); err != nil {
			return err
		}
		return present.WriteMessage(cmd.OutOrStdout(), format, "Trusted the setup in "+ws.GetConfigPath())
	})
}
