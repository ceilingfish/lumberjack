package daemon

import (
	"time"

	"github.com/ceilingfish/lumberjack/internal/database/schema"
	"github.com/ceilingfish/lumberjack/internal/pullstate"
	"github.com/ceilingfish/lumberjack/internal/sshkey"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// displayName is the human-facing name of a repository, used both as the label
// in Sync progress events and as a value GetRepository can resolve.
func displayName(repo *schema.Repository) string { return repo.DirPrefix }

// toProtoRepository maps a stored repository row onto its wire message.
func toProtoRepository(r *schema.Repository) *lumberjackv1.Repository {
	pb := &lumberjackv1.Repository{
		Id:                r.ID,
		LocalPath:         r.LocalPath,
		WorktreeParentDir: r.WorktreeParentDir,
		DirPrefix:         r.DirPrefix,
		GithubOwner:       r.GithubOwner,
		GithubName:        r.GithubName,
		DefaultRemote:     r.DefaultRemote,
		Host:              r.Host,
		Login:             r.Login,
		LastSyncStatus:    toProtoSyncStatus(r.LastSyncStatus),
		LastSyncError:     r.LastSyncError,
		CreatedAt:         timestamppb.New(r.CreatedAt),
	}
	pb.LastSyncedAt = toProtoTimestamp(r.LastSyncedAt)
	return pb
}

// toProtoWorktree maps a live worktree view onto its wire message, carrying the
// derived reconciliation fields.
func toProtoWorktree(v WorktreeView) *lumberjackv1.Worktree {
	wt := v.Worktree
	pb := &lumberjackv1.Worktree{
		BranchName:           wt.BranchName,
		DirectoryPath:        wt.DirectoryPath,
		GithubPrNumber:       wt.GithubPRNumber,
		NeedsReconciliation:  v.Status.NeedsReconciliation,
		Dirty:                v.Status.Dirty,
		Orphaned:             v.Status.Orphaned,
		LocalOnlyCommits:     v.Status.LocalOnlyCommits,
		ReconciliationNote:   v.Status.Note,
		BranchDisparity:      v.Status.BranchDisparity,
		CheckedOutBranch:     v.Status.CheckedOutBranch,
		Authorship:           toProtoAuthorship(v.Authorship),
		AuthorshipOverridden: wt.AuthorshipOverride != nil,
		SetupState:           toProtoSetupState(wt.SetupState),
	}
	if wt.SetupError != nil {
		pb.SetupError = *wt.SetupError
	}
	pb.LastSyncedAt = toProtoTimestamp(wt.LastSyncedAt)
	pb.PullRequest = toProtoPullRequestState(v.PullRequest)
	return pb
}

func toProtoWorktreeSetups(repo *schema.Repository, setups []WorktreeSetup) []*lumberjackv1.WorktreeSetup {
	out := make([]*lumberjackv1.WorktreeSetup, len(setups))
	for i, ws := range setups {
		out[i] = toProtoWorktreeSetup(repo, ws)
	}
	return out
}

func toProtoWorktreeSetup(repo *schema.Repository, ws WorktreeSetup) *lumberjackv1.WorktreeSetup {
	pb := &lumberjackv1.WorktreeSetup{
		Repository:     displayName(repo),
		RepositoryPath: repo.LocalPath,
		BranchName:     ws.Worktree.BranchName,
		DirectoryPath:  ws.Worktree.DirectoryPath,
		State:          toProtoSetupState(ws.Worktree.SetupState),
		SetupKey:       string(ws.Plan.Kind),
		Command:        ws.Plan.Command,
		OtherCommand:   ws.Plan.OtherCommand,
		Checksum:       ws.Plan.Checksum,
		ConfigPath:     ws.Plan.ConfigPath,
		MainCommand:    ws.Plan.MainCommand,
		MainConfigPath: ws.Plan.MainConfigPath,
		Trusted:        ws.Plan.Trusted,
	}
	if ws.Worktree.SetupError != nil {
		pb.Error = *ws.Worktree.SetupError
	}
	return pb
}

func toProtoSetupState(state schema.SetupState) lumberjackv1.SetupState {
	switch state {
	case schema.SetupPending:
		return lumberjackv1.SetupState_SETUP_STATE_PENDING
	case schema.SetupUntrusted:
		return lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED
	case schema.SetupFailed:
		return lumberjackv1.SetupState_SETUP_STATE_FAILED
	case schema.SetupSucceeded:
		return lumberjackv1.SetupState_SETUP_STATE_SUCCEEDED
	default:
		return lumberjackv1.SetupState_SETUP_STATE_UNSPECIFIED
	}
}

// toProtoChange maps a domain per-branch worktree change onto its wire message.
func toProtoChange(c WorktreeChange) *lumberjackv1.WorktreeChange {
	return &lumberjackv1.WorktreeChange{
		Branch:        c.Branch,
		PrNumber:      c.PRNumber,
		Action:        toProtoAction(c.Action),
		Detail:        c.Detail,
		DirectoryPath: c.DirectoryPath,
		LastSyncedAt:  toProtoTimestamp(c.LastSyncedAt),
	}
}

// toProtoWatchResponse maps a domain Event onto its wire message for the Watch
// stream.
func toProtoWatchResponse(ev Event) *lumberjackv1.WatchResponse {
	pb := &lumberjackv1.WatchResponse{Repository: toProtoRepository(ev.Repository)}
	switch ev.Type {
	case EventWorktreeChanged:
		pb.Type = lumberjackv1.WatchResponseType_WATCH_RESPONSE_TYPE_WORKTREE_CHANGED
		if ev.Change != nil {
			pb.Change = toProtoChange(*ev.Change)
		}
	case EventSyncStarted:
		pb.Type = lumberjackv1.WatchResponseType_WATCH_RESPONSE_TYPE_SYNC_STARTED
	case EventSyncFinished:
		pb.Type = lumberjackv1.WatchResponseType_WATCH_RESPONSE_TYPE_SYNC_FINISHED
		pb.Summary = toProtoSyncSummary(ev.SyncCreated, ev.SyncRemoved, ev.SyncErr)
	}
	return pb
}

// toProtoSyncSummary builds a SyncSummary from a sync's outcome, shared by the
// Sync RPC's completion event and the Watch stream's SYNC_FINISHED event.
func toProtoSyncSummary(created, removed int, syncErr error) *lumberjackv1.SyncSummary {
	summary := &lumberjackv1.SyncSummary{
		Status:           lumberjackv1.SyncStatus_SYNC_STATUS_OK,
		WorktreesCreated: int64(created),
		WorktreesRemoved: int64(removed),
	}
	if syncErr != nil {
		summary.Status = lumberjackv1.SyncStatus_SYNC_STATUS_ERROR
		msg := syncErr.Error()
		summary.Error = &msg
	}
	return summary
}

func toProtoSSHKeychain(r sshkey.Report) *lumberjackv1.SshKeychainCheck {
	if r.Empty() {
		return nil
	}
	return &lumberjackv1.SshKeychainCheck{
		LockedKeys:          r.LockedKeys,
		UseKeychainDisabled: r.UseKeychainDisabled,
	}
}

// toProtoAction maps a domain WorktreeAction onto the wire enum.
func toProtoAction(a WorktreeAction) lumberjackv1.WorktreeAction {
	switch a {
	case ActionCheckedOut:
		return lumberjackv1.WorktreeAction_WORKTREE_ACTION_CHECKED_OUT
	case ActionAdopted:
		return lumberjackv1.WorktreeAction_WORKTREE_ACTION_ADOPTED
	case ActionUpdated:
		return lumberjackv1.WorktreeAction_WORKTREE_ACTION_UPDATED
	case ActionDeleted:
		return lumberjackv1.WorktreeAction_WORKTREE_ACTION_DELETED
	case ActionRetained:
		return lumberjackv1.WorktreeAction_WORKTREE_ACTION_RETAINED
	default:
		return lumberjackv1.WorktreeAction_WORKTREE_ACTION_UNSPECIFIED
	}
}

// toProtoTimestamp maps an optional time onto an optional protobuf timestamp.
func toProtoTimestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// toProtoSyncStatus maps the stored status string onto the enum.
func toProtoSyncStatus(s *string) lumberjackv1.SyncStatus {
	if s == nil {
		return lumberjackv1.SyncStatus_SYNC_STATUS_UNSPECIFIED
	}
	switch *s {
	case schema.SyncStatusOK:
		return lumberjackv1.SyncStatus_SYNC_STATUS_OK
	case schema.SyncStatusError:
		return lumberjackv1.SyncStatus_SYNC_STATUS_ERROR
	default:
		return lumberjackv1.SyncStatus_SYNC_STATUS_UNSPECIFIED
	}
}

func toProtoAuthorship(a schema.Authorship) lumberjackv1.Authorship {
	switch a {
	case schema.AuthorshipMine:
		return lumberjackv1.Authorship_AUTHORSHIP_MINE
	case schema.AuthorshipTheirs:
		return lumberjackv1.Authorship_AUTHORSHIP_THEIRS
	}
	return lumberjackv1.Authorship_AUTHORSHIP_UNSPECIFIED
}

func fromProtoAuthorship(a lumberjackv1.Authorship) (schema.Authorship, bool) {
	switch a {
	case lumberjackv1.Authorship_AUTHORSHIP_MINE:
		return schema.AuthorshipMine, true
	case lumberjackv1.Authorship_AUTHORSHIP_THEIRS:
		return schema.AuthorshipTheirs, true
	}
	return "", false
}

var mergeStateStatuses = map[string]lumberjackv1.MergeStateStatus{
	"UNKNOWN":   lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_UNKNOWN,
	"CLEAN":     lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_CLEAN,
	"DIRTY":     lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_DIRTY,
	"BEHIND":    lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_BEHIND,
	"BLOCKED":   lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_BLOCKED,
	"UNSTABLE":  lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_UNSTABLE,
	"HAS_HOOKS": lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_HAS_HOOKS,
	"DRAFT":     lumberjackv1.MergeStateStatus_MERGE_STATE_STATUS_DRAFT,
}

var reviewDecisions = map[string]lumberjackv1.ReviewDecision{
	"REVIEW_REQUIRED":   lumberjackv1.ReviewDecision_REVIEW_DECISION_REVIEW_REQUIRED,
	"APPROVED":          lumberjackv1.ReviewDecision_REVIEW_DECISION_APPROVED,
	"CHANGES_REQUESTED": lumberjackv1.ReviewDecision_REVIEW_DECISION_CHANGES_REQUESTED,
}

var reviewStates = map[string]lumberjackv1.ReviewState{
	"COMMENTED":         lumberjackv1.ReviewState_REVIEW_STATE_COMMENTED,
	"APPROVED":          lumberjackv1.ReviewState_REVIEW_STATE_APPROVED,
	"CHANGES_REQUESTED": lumberjackv1.ReviewState_REVIEW_STATE_CHANGES_REQUESTED,
	"DISMISSED":         lumberjackv1.ReviewState_REVIEW_STATE_DISMISSED,
	"PENDING":           lumberjackv1.ReviewState_REVIEW_STATE_PENDING,
}

var checkStates = map[pullstate.CheckState]lumberjackv1.CheckState{
	pullstate.ChecksPending: lumberjackv1.CheckState_CHECK_STATE_PENDING,
	pullstate.ChecksPassing: lumberjackv1.CheckState_CHECK_STATE_PASSING,
	pullstate.ChecksFailing: lumberjackv1.CheckState_CHECK_STATE_FAILING,
}

func toProtoPullRequestState(pv *PullView) *lumberjackv1.PullRequestState {
	if pv == nil {
		return nil
	}
	ps := pv.State
	pb := &lumberjackv1.PullRequestState{
		Url:                   ps.URL,
		AuthorLogin:           pv.AuthorLogin,
		IsDraft:               ps.IsDraft,
		MergeStateStatus:      mergeStateStatuses[ps.MergeStateStatus],
		ReviewDecision:        reviewDecisions[ps.ReviewDecision],
		ReviewRequestedFromMe: pv.RequestedFromMe,
		UnresolvedThreadCount: int32(ps.UnresolvedThreads),
		Checks: &lumberjackv1.ChecksSummary{
			State:   checkStates[pv.Checks.State],
			Passing: int32(pv.Checks.Passing),
			Failing: int32(pv.Checks.Failing),
			Pending: int32(pv.Checks.Pending),
		},
		Additions:      int32(ps.Additions),
		Deletions:      int32(ps.Deletions),
		HasNewActivity: pv.NewActivity,
		Score:          pv.Score,
		BaseRefName:    ps.BaseRefName,
	}
	if !ps.UpdatedAt.IsZero() {
		pb.UpdatedAt = timestamppb.New(ps.UpdatedAt)
	}
	for _, r := range pv.Reviews {
		pb.LatestReviews = append(pb.LatestReviews, &lumberjackv1.Review{
			Login: r.Login, State: reviewStates[r.State], IsMe: r.IsMe,
		})
	}
	return pb
}
