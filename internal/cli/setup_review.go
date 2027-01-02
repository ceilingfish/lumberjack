package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/ceilingfish/lumberjack/internal/present"
	"github.com/ceilingfish/lumberjack/pkg/client"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"github.com/spf13/cobra"
)

func ReviewSetups(ctx context.Context, cmd *cobra.Command, cl *client.Client, ref, directory string) ([]*lumberjackv1.WorktreeSetup, error) {
	reviewed := map[string]bool{}
	for {
		setups, err := cl.ListOutstandingSetups(ctx, ref)
		if err != nil {
			return nil, err
		}
		review := nextSetupReview(setups, directory, reviewed)
		if len(review) == 0 || !InteractiveTerminal() {
			return setups, nil
		}
		if !ConfirmSetup(cmd, review) {
			reviewed[setupReviewKey(review[0])] = true
			continue
		}
		resp, err := cl.SetSetupConsent(ctx, review[0].GetRepositoryPath(), review[0].GetChecksum(), "")
		if err != nil {
			return nil, err
		}
		if !resp.GetAccepted() {
			if err := ReportChangedSetup(cmd); err != nil {
				return nil, err
			}
			continue
		}
		reviewed[setupReviewKey(review[0])] = true
		if err := ReportSetups(cmd, resp.GetSetups()); err != nil {
			return nil, err
		}
	}
}

func setupReviewKey(s *lumberjackv1.WorktreeSetup) string {
	return s.GetRepositoryPath() + "\x00" + s.GetChecksum()
}

func nextSetupReview(setups []*lumberjackv1.WorktreeSetup, directory string, reviewed map[string]bool) []*lumberjackv1.WorktreeSetup {
	groups := map[string][]*lumberjackv1.WorktreeSetup{}
	for _, s := range setups {
		if s.GetState() == lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED && !s.GetTrusted() && s.GetChecksum() != "" {
			groups[setupReviewKey(s)] = append(groups[setupReviewKey(s)], s)
		}
	}
	for _, s := range setups {
		key := setupReviewKey(s)
		if len(groups[key]) > 0 && !reviewed[key] && (directory == "" || s.GetDirectoryPath() == directory) {
			return groups[key]
		}
	}
	return nil
}

func ConfirmSetup(cmd *cobra.Command, setups []*lumberjackv1.WorktreeSetup) bool {
	out := cmd.ErrOrStderr()
	if _, err := fmt.Fprint(out, setupReviewText(setups)); err != nil {
		return false
	}
	return ConfirmOn(cmd, out, "Trust this file and run its setup?")
}

func setupReviewText(setups []*lumberjackv1.WorktreeSetup) string {
	var b strings.Builder
	first := setups[0]
	fmt.Fprintf(&b, "\n⚠ %s: setup differs from the main branch's and has not been trusted.\n\n", visible(first.GetRepository()))
	fmt.Fprintf(&b, "Main branch file: %s\n", visible(first.GetMainConfigPath()))
	shown := map[string]bool{}
	for _, s := range setups {
		fmt.Fprintf(&b, "Worktree:         %s (%s)\n", visible(s.GetDirectoryPath()), visible(s.GetBranchName()))
		fmt.Fprintf(&b, "Worktree's file:  %s\n", visible(s.GetConfigPath()))
	}
	for _, s := range setups {
		if shown[s.GetSetupKey()] {
			continue
		}
		shown[s.GetSetupKey()] = true
		fmt.Fprintf(&b, "\nCommand for %s worktrees:\n%s", s.GetSetupKey(), prefixLines("  ", s.GetCommand()))
		if s.GetMainCommand() == "" {
			fmt.Fprintf(&b, "\nThe main branch has no setup command for %s worktrees.\n", s.GetSetupKey())
		} else {
			fmt.Fprintf(&b, "\nDiff against the main branch:\n%s", diffLines(s.GetMainCommand(), s.GetCommand()))
		}
	}
	if other := first.GetOtherCommand(); other != "" && len(shown) == 1 {
		fmt.Fprintf(&b, "\nTrusting this file also trusts its command for other worktrees:\n%s", prefixLines("  ", other))
	}
	b.WriteString("\n")
	return b.String()
}

func ReportChangedSetup(cmd *cobra.Command) error {
	_, err := fmt.Fprintln(cmd.ErrOrStderr(), "The setup changed while you were reading it, so nothing was run.")
	return err
}

func ReportSetups(cmd *cobra.Command, setups []*lumberjackv1.WorktreeSetup) error {
	for _, s := range setups {
		line := "setup succeeded"
		if warning := SetupWarning(s.GetState(), s.GetError()); warning != "" {
			line = warning
		}
		if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", visible(s.GetBranchName()), line); err != nil {
			return err
		}
	}
	return nil
}

func SetupWarning(state lumberjackv1.SetupState, reason string) string {
	const rerun = "run `lumberjack setup-steps run` in the worktree"
	reason = oneLine(reason)
	switch state {
	case lumberjackv1.SetupState_SETUP_STATE_PENDING:
		if reason != "" {
			return "setup has not run: " + reason + " — " + rerun
		}
		return "setup has not run — " + rerun
	case lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED:
		return "setup not trusted: its command differs from the main branch's — run `lumberjack sync` to review it"
	case lumberjackv1.SetupState_SETUP_STATE_FAILED:
		return "setup failed: " + reason + " — " + rerun
	default:
		return ""
	}
}

func RenderSetupWarnings(cmd *cobra.Command, setups []*lumberjackv1.WorktreeSetup, color bool) error {
	for _, s := range setups {
		warning := SetupWarning(s.GetState(), s.GetError())
		if warning == "" {
			continue
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s: %s: %s\n", s.GetRepository(),
			present.Branch(visible(s.GetBranchName()), color), present.StatusWarn("⚠ "+warning, color)); err != nil {
			return err
		}
	}
	return nil
}
