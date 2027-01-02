package cmd

import (
	"github.com/ceilingfish/lumberjack/internal/setup"
	"github.com/spf13/cobra"
)

func newSetupCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "setup-steps",
		Short: "Run or trust the current worktree's setup command",
		Long: "Runs or trusts the `setup` command governing the current worktree. " +
			"It comes from the worktree's own " + setup.ConfigFileName + ", then the " +
			"main checkout's, then the default branch's; the first one found is used.",
	}
	c.AddCommand(newSetupRunCmd())
	c.AddCommand(newSetupTrustCmd())
	return c
}
