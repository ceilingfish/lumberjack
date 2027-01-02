package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/ceilingfish/lumberjack/internal/present"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// tabW wraps a tabwriter and records the first write error, so render helpers
// can stream rows without checking every Fprintf and still report failure.
type tabW struct {
	w   *tabwriter.Writer
	err error
}

func newTabW(w io.Writer) *tabW {
	return &tabW{w: tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)}
}

func (t *tabW) row(format string, args ...any) {
	if t.err != nil {
		return
	}
	_, t.err = fmt.Fprintf(t.w, format, args...)
}

// flush writes the buffered table and returns the first error seen.
func (t *tabW) flush() error {
	if t.err != nil {
		return t.err
	}
	return t.w.Flush()
}

// EmitRepositories renders repos per format: a bare JSON array, or the
// existing table (colourised when color is true).
func EmitRepositories(w io.Writer, format present.Format, repos []*lumberjackv1.Repository) error {
	if format == present.JSON {
		return present.WriteJSONList(w, repos)
	}
	return renderRepositories(w, repos, format == present.Color)
}

// renderRepositories prints a table of repositories.
func renderRepositories(w io.Writer, repos []*lumberjackv1.Repository, color bool) error {
	if len(repos) == 0 {
		_, err := fmt.Fprintln(w, "No repositories tracked. Add one with `lumberjack init .`")
		return err
	}
	t := newTabW(w)
	t.row("NAME\tPATH\tLAST SYNCED\tSTATUS\n")
	for _, r := range repos {
		t.row("%s\t%s\t%s\t%s\n",
			r.GetDirPrefix(), present.Path(r.GetLocalPath(), color),
			timestamp(r.GetLastSyncedAt(), color), syncStatus(r, color))
	}
	return t.flush()
}

// EmitRepositoryDetail renders one repository's detail per format.
func EmitRepositoryDetail(w io.Writer, format present.Format, r *lumberjackv1.Repository) error {
	if format == present.JSON {
		return present.WriteJSONObject(w, r)
	}
	return renderRepositoryDetail(w, r, format == present.Color)
}

// renderRepositoryDetail prints the last-sync detail for one repository.
func renderRepositoryDetail(w io.Writer, r *lumberjackv1.Repository, color bool) error {
	t := newTabW(w)
	t.row("Name:\t%s\n", r.GetDirPrefix())
	t.row("Path:\t%s\n", present.Path(r.GetLocalPath(), color))
	t.row("GitHub:\t%s/%s (%s)\n", r.GetGithubOwner(), r.GetGithubName(), r.GetHost())
	if r.GetLogin() != "" {
		t.row("Login:\t%s\n", r.GetLogin())
	}
	t.row("Worktrees dir:\t%s\n", present.Path(r.GetWorktreeParentDir(), color))
	t.row("Last synced:\t%s\n", timestamp(r.GetLastSyncedAt(), color))
	t.row("Status:\t%s\n", syncStatus(r, color))
	if r.GetLastSyncError() != "" {
		t.row("Last error:\t%s\n", present.StatusErr(r.GetLastSyncError(), color))
	}
	for _, s := range r.GetOutstandingSetups() {
		t.row("Setup:\t%s: %s\n", present.Branch(visible(s.GetBranchName()), color),
			present.StatusWarn("⚠ "+SetupWarning(s.GetState(), s.GetError()), color))
	}
	return t.flush()
}

// EmitWorktrees renders a repository's worktrees per format.
func EmitWorktrees(w io.Writer, format present.Format, wts []*lumberjackv1.Worktree) error {
	if format == present.JSON {
		return present.WriteJSONList(w, wts)
	}
	return renderWorktrees(w, wts, format == present.Color)
}

// renderWorktrees prints a table of worktrees with a reconciliation warning.
func renderWorktrees(w io.Writer, wts []*lumberjackv1.Worktree, color bool) error {
	if len(wts) == 0 {
		_, err := fmt.Fprintln(w, "No worktrees tracked for this repository.")
		return err
	}
	t := newTabW(w)
	t.row("DIRECTORY\tBRANCH\tPR\tAUTHOR\tPR STATE\tLAST SYNCED\tSTATUS\n")
	for _, wt := range wts {
		pr := "-"
		if wt.GithubPrNumber != nil {
			pr = fmt.Sprintf("#%d", wt.GetGithubPrNumber())
		}
		t.row("%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			present.Path(filepath.Base(wt.GetDirectoryPath()), color), present.Branch(wt.GetBranchName(), color), pr,
			authorshipLabel(wt), pullRequestSummary(wt.GetPullRequest()), timestamp(wt.GetLastSyncedAt(), color), worktreeStatus(wt, color))
	}
	return t.flush()
}

// EmitTidyMoves renders tidy's moves per format: a bare JSON array, or a table.
func EmitTidyMoves(w io.Writer, format present.Format, moves []*lumberjackv1.TidyMove, dryRun bool) error {
	if format == present.JSON {
		return present.WriteJSONList(w, moves)
	}
	return renderTidyMoves(w, moves, dryRun, format == present.Color)
}

// renderTidyMoves prints a table of the worktrees tidy relocated (or, on a dry
// run, would relocate), one row per misplaced worktree. Only misplaced
// worktrees are reported, so an empty list means everything is already in its
// idiomatic location.
func renderTidyMoves(w io.Writer, moves []*lumberjackv1.TidyMove, dryRun, color bool) error {
	if len(moves) == 0 {
		_, err := fmt.Fprintln(w, "All worktrees are in their idiomatic locations.")
		return err
	}
	t := newTabW(w)
	t.row("BRANCH\tFROM\tTO\tRESULT\n")
	for _, m := range moves {
		t.row("%s\t%s\t%s\t%s\n",
			present.Branch(m.GetBranch(), color),
			present.Path(m.GetFrom(), color), present.Path(m.GetTo(), color),
			tidyResult(m, dryRun, color))
	}
	return t.flush()
}

// tidyResult renders what became of one misplaced worktree.
func tidyResult(m *lumberjackv1.TidyMove, dryRun, color bool) string {
	switch {
	case m.GetMoved() && m.GetError() != "":
		// The move landed but something after it did not — the database was not
		// updated, or a lock lifted for the move was not restored.
		return present.StatusWarn("⚠ moved: "+m.GetError(), color)
	case m.GetError() != "":
		return present.StatusWarn("⚠ skipped: "+m.GetError(), color)
	case dryRun:
		return present.Neutral("would move", color)
	default:
		return present.Action("moved", color)
	}
}

// RenderWorktreeChanges prints a branch/PR/action table of the per-branch
// changes a sync or init made. It writes nothing when there are no changes.
func RenderWorktreeChanges(w io.Writer, changes []*lumberjackv1.WorktreeChange, color bool) error {
	if len(changes) == 0 {
		return nil
	}
	t := newTabW(w)
	t.row("BRANCH\tPR\tACTION\n")
	for _, c := range changes {
		t.row("%s\t%s\t%s\n", present.Branch(c.GetBranch(), color), changePR(c), changeAction(c, color))
	}
	return t.flush()
}

// changePR renders a change's PR reference, "-" when it has none.
func changePR(c *lumberjackv1.WorktreeChange) string {
	if c.PrNumber == nil {
		return "-"
	}
	return fmt.Sprintf("#%d", c.GetPrNumber())
}

// changeAction renders the action verb, appending its detail in parentheses
// when present (e.g. why a worktree was retained).
func changeAction(c *lumberjackv1.WorktreeChange, color bool) string {
	verb := present.Action(actionVerb(c.GetAction()), color)
	if d := c.GetDetail(); d != "" {
		return verb + " (" + d + ")"
	}
	return verb
}

// actionVerb maps the wire action enum onto its display verb.
func actionVerb(a lumberjackv1.WorktreeAction) string {
	switch a {
	case lumberjackv1.WorktreeAction_WORKTREE_ACTION_CHECKED_OUT:
		return "checked out"
	case lumberjackv1.WorktreeAction_WORKTREE_ACTION_ADOPTED:
		return "adopted"
	case lumberjackv1.WorktreeAction_WORKTREE_ACTION_UPDATED:
		return "updated"
	case lumberjackv1.WorktreeAction_WORKTREE_ACTION_DELETED:
		return "deleted"
	case lumberjackv1.WorktreeAction_WORKTREE_ACTION_RETAINED:
		return "retained"
	default:
		return "unknown"
	}
}

// worktreeStatus renders the reconciliation state, prefixing a warning marker
// when the worktree needs attention.
func worktreeStatus(wt *lumberjackv1.Worktree, color bool) string {
	note := oneLine(wt.GetReconciliationNote())
	warning := SetupWarning(wt.GetSetupState(), wt.GetSetupError())
	if wt.GetSetupState() == lumberjackv1.SetupState_SETUP_STATE_FAILED {
		note = strings.TrimSuffix(strings.TrimSuffix(note, "setup: "+oneLine(wt.GetSetupError())), "; ")
	}
	if warning != "" {
		if note != "" {
			warning = note + "; " + warning
		}
		return present.StatusWarn("⚠ "+warning, color)
	}
	switch {
	case note == "":
		return present.StatusOK("ok", color)
	case wt.GetNeedsReconciliation():
		return present.StatusWarn("⚠ "+note, color)
	default:
		return present.Neutral(note, color)
	}
}

// syncStatus renders a repository's last sync status.
func syncStatus(r *lumberjackv1.Repository, color bool) string {
	switch r.GetLastSyncStatus() {
	case lumberjackv1.SyncStatus_SYNC_STATUS_OK:
		return present.StatusOK("ok", color)
	case lumberjackv1.SyncStatus_SYNC_STATUS_ERROR:
		return present.StatusErr("error", color)
	default:
		return present.Dim("never synced", color)
	}
}

// timestamp renders a protobuf timestamp as a local time, or "never" when the
// timestamp is unset (a nil pointer).
func timestamp(ts *timestamppb.Timestamp, color bool) string {
	if ts == nil {
		return present.Dim("never", color)
	}
	return present.Neutral(ts.AsTime().Local().Format("2006-01-02 15:04"), color)
}
