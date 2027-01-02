package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/ceilingfish/lumberjack/internal/database"
	"github.com/ceilingfish/lumberjack/internal/database/schema"
	"github.com/ceilingfish/lumberjack/internal/setup"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Server implements the generated LumberjackServiceServer. The gRPC layer is
// transport only: each method validates input, delegates to the domain Service
// (init/sync/delete) or the database, and maps domain errors onto gRPC status
// codes. Business logic stays in the domain layer so it is testable without a
// running server (AGENTS.md).
type Server struct {
	lumberjackv1.UnimplementedLumberjackServiceServer

	info Info
	db   *database.Client
	svc  *Service
}

// NewServer constructs the LumberjackService implementation. fx supplies its
// dependencies.
func NewServer(info Info, db *database.Client, svc *Service) *Server {
	return &Server{info: info, db: db, svc: svc}
}

// RegisterGRPC binds the LumberjackService onto the gRPC server.
func (s *Server) RegisterGRPC(g *grpc.Server) {
	lumberjackv1.RegisterLumberjackServiceServer(g, s)
}

// Health reports that the daemon is up.
func (s *Server) Health(context.Context, *lumberjackv1.HealthRequest) (*lumberjackv1.HealthResponse, error) {
	return &lumberjackv1.HealthResponse{
		Version:   s.info.Version,
		StartedAt: timestamppb.New(s.info.StartedAt),
	}, nil
}

// InitRepository registers the repo at req.LocalPath.
func (s *Server) InitRepository(ctx context.Context, req *lumberjackv1.InitRepositoryRequest) (*lumberjackv1.InitRepositoryResponse, error) {
	if req.GetLocalPath() == "" {
		return nil, status.Error(codes.InvalidArgument, "local_path is required")
	}
	repo, adopted, err := s.svc.InitRepository(ctx, req.GetLocalPath())
	if err != nil {
		return nil, toStatus(err)
	}
	adoptedPB := make([]*lumberjackv1.WorktreeChange, len(adopted))
	for i, c := range adopted {
		adoptedPB[i] = toProtoChange(c)
	}
	return &lumberjackv1.InitRepositoryResponse{
		Repository:  toProtoRepository(repo),
		Adopted:     adoptedPB,
		SshKeychain: toProtoSSHKeychain(s.svc.SSHKeychain(ctx, repo)),
	}, nil
}

// ListRepositories returns every tracked repository.
func (s *Server) ListRepositories(ctx context.Context, _ *lumberjackv1.ListRepositoriesRequest) (*lumberjackv1.ListRepositoriesResponse, error) {
	repos, err := s.db.ListRepositories(ctx)
	if err != nil {
		return nil, toStatus(err)
	}
	out := make([]*lumberjackv1.Repository, len(repos))
	for i := range repos {
		out[i] = toProtoRepository(&repos[i])
	}
	return &lumberjackv1.ListRepositoriesResponse{Repositories: out}, nil
}

// GetRepository returns one repository resolved by name or path.
func (s *Server) GetRepository(ctx context.Context, req *lumberjackv1.GetRepositoryRequest) (*lumberjackv1.GetRepositoryResponse, error) {
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	setups, err := s.svc.OutstandingSetups(ctx, repo)
	if err != nil {
		return nil, toStatus(err)
	}
	pb := toProtoRepository(repo)
	pb.OutstandingSetups = toProtoWorktreeSetups(repo, setups)
	return &lumberjackv1.GetRepositoryResponse{Repository: pb}, nil
}

func (s *Server) ListOutstandingSetups(ctx context.Context, req *lumberjackv1.ListOutstandingSetupsRequest) (*lumberjackv1.ListOutstandingSetupsResponse, error) {
	repos, err := s.resolveScope(ctx, req.GetRepository())
	if err != nil {
		return nil, err
	}
	resp := &lumberjackv1.ListOutstandingSetupsResponse{}
	for _, repo := range repos {
		setups, err := s.svc.OutstandingSetups(ctx, repo)
		if err != nil {
			return nil, toStatus(err)
		}
		resp.Setups = append(resp.Setups, toProtoWorktreeSetups(repo, setups)...)
	}
	return resp, nil
}

func (s *Server) GetWorktreeSetup(ctx context.Context, req *lumberjackv1.GetWorktreeSetupRequest) (*lumberjackv1.GetWorktreeSetupResponse, error) {
	repo, err := s.setupRepository(ctx, req.GetRepository(), "directory_path", req.GetDirectoryPath())
	if err != nil {
		return nil, err
	}
	ws, err := s.svc.WorktreeSetup(ctx, repo, req.GetDirectoryPath())
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.GetWorktreeSetupResponse{Setup: toProtoWorktreeSetup(repo, ws)}, nil
}

func (s *Server) RecordSetupResult(ctx context.Context, req *lumberjackv1.RecordSetupResultRequest) (*lumberjackv1.RecordSetupResultResponse, error) {
	repo, err := s.setupRepository(ctx, req.GetRepository(), "directory_path", req.GetDirectoryPath())
	if err != nil {
		return nil, err
	}
	if err := s.svc.RecordSetupResult(ctx, repo, req.GetDirectoryPath(), req.Error); err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.RecordSetupResultResponse{}, nil
}

func (s *Server) SetSetupConsent(ctx context.Context, req *lumberjackv1.SetSetupConsentRequest) (*lumberjackv1.SetSetupConsentResponse, error) {
	repo, err := s.setupRepository(ctx, req.GetRepository(), "checksum", req.GetChecksum())
	if err != nil {
		return nil, err
	}
	ran, accepted, err := s.svc.SetSetupConsent(ctx, repo, req.GetChecksum(), req.GetDirectoryPath())
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.SetSetupConsentResponse{
		Repository: toProtoRepository(repo), Accepted: accepted, Setups: toProtoWorktreeSetups(repo, ran),
	}, nil
}

func (s *Server) TrustSetupSteps(ctx context.Context, req *lumberjackv1.TrustSetupStepsRequest) (*lumberjackv1.TrustSetupStepsResponse, error) {
	repo, err := s.setupRepository(ctx, req.GetRepository(), "checksum", req.GetChecksum())
	if err != nil {
		return nil, err
	}
	if err := s.svc.TrustSetupSteps(ctx, repo, req.GetChecksum()); err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.TrustSetupStepsResponse{Repository: toProtoRepository(repo)}, nil
}

func (s *Server) setupRepository(ctx context.Context, ref, field, value string) (*schema.Repository, error) {
	if ref == "" {
		return nil, status.Error(codes.InvalidArgument, "repository is required")
	}
	if value == "" {
		return nil, status.Error(codes.InvalidArgument, field+" is required")
	}
	repo, err := s.db.FindRepository(ctx, ref)
	if err != nil {
		return nil, toStatus(err)
	}
	return repo, nil
}

// SetLogin sets the gh account a repository operates under.
func (s *Server) SetLogin(ctx context.Context, req *lumberjackv1.SetLoginRequest) (*lumberjackv1.SetLoginResponse, error) {
	if req.GetRepository() == "" {
		return nil, status.Error(codes.InvalidArgument, "repository is required")
	}
	if req.GetLogin() == "" {
		return nil, status.Error(codes.InvalidArgument, "login is required")
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	updated, err := s.svc.SetLogin(ctx, repo, req.GetLogin())
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.SetLoginResponse{Repository: toProtoRepository(updated)}, nil
}

func (s *Server) SetRepository(ctx context.Context, req *lumberjackv1.SetRepositoryRequest) (*lumberjackv1.SetRepositoryResponse, error) {
	if req.GetRepository() == "" {
		return nil, status.Error(codes.InvalidArgument, "repository is required")
	}
	if req.GetGithubOwner() == "" || req.GetGithubName() == "" {
		return nil, status.Error(codes.InvalidArgument, "github owner and name are required")
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	updated, err := s.svc.SetRepository(ctx, repo, req.GetGithubOwner(), req.GetGithubName())
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.SetRepositoryResponse{Repository: toProtoRepository(updated)}, nil
}

// ListLogins returns the gh accounts authenticated for a repository's host.
func (s *Server) ListLogins(ctx context.Context, req *lumberjackv1.ListLoginsRequest) (*lumberjackv1.ListLoginsResponse, error) {
	if req.GetRepository() == "" {
		return nil, status.Error(codes.InvalidArgument, "repository is required")
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	logins, err := s.svc.ListLogins(ctx, repo)
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.ListLoginsResponse{Logins: logins, Current: repo.Login}, nil
}

// ListWorktrees returns a repository's worktrees with live reconciliation.
func (s *Server) ListWorktrees(ctx context.Context, req *lumberjackv1.ListWorktreesRequest) (*lumberjackv1.ListWorktreesResponse, error) {
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	out, err := s.protoWorktrees(ctx, repo)
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.ListWorktreesResponse{Worktrees: out}, nil
}

func (s *Server) protoWorktrees(ctx context.Context, repo *schema.Repository) ([]*lumberjackv1.Worktree, error) {
	views, err := s.svc.WorktreeViews(ctx, repo)
	if err != nil {
		return nil, err
	}
	out := make([]*lumberjackv1.Worktree, len(views))
	for i, v := range views {
		out[i] = toProtoWorktree(v)
	}
	return out, nil
}

func (s *Server) SetAuthorship(ctx context.Context, req *lumberjackv1.SetAuthorshipRequest) (*lumberjackv1.SetAuthorshipResponse, error) {
	if req.GetWorktree() == "" {
		return nil, status.Error(codes.InvalidArgument, "worktree is required")
	}
	var override *schema.Authorship
	if req.Authorship != nil {
		a, ok := fromProtoAuthorship(req.GetAuthorship())
		if !ok {
			return nil, status.Error(codes.InvalidArgument, "authorship must be mine or theirs")
		}
		override = &a
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	view, err := s.svc.SetAuthorship(ctx, repo, req.GetWorktree(), override)
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.SetAuthorshipResponse{Worktree: toProtoWorktree(*view)}, nil
}

func (s *Server) MarkViewed(ctx context.Context, req *lumberjackv1.MarkViewedRequest) (*lumberjackv1.MarkViewedResponse, error) {
	a, ok := fromProtoAuthorship(req.GetAuthorship())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "authorship must be mine or theirs")
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	var seenThrough *time.Time
	if req.SeenThrough != nil {
		t := req.GetSeenThrough().AsTime()
		seenThrough = &t
	}
	if err := s.svc.MarkViewed(ctx, repo, a, seenThrough); err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.MarkViewedResponse{}, nil
}

// AddWorktree creates a worktree for a branch on demand (see the domain
// Service.AddWorktree).
func (s *Server) AddWorktree(ctx context.Context, req *lumberjackv1.AddWorktreeRequest) (*lumberjackv1.AddWorktreeResponse, error) {
	if req.GetBranch() == "" {
		return nil, status.Error(codes.InvalidArgument, "branch is required")
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	res, err := s.svc.AddWorktree(ctx, repo, req.GetBranch())
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.AddWorktreeResponse{
		DirectoryPath: res.DirectoryPath,
		Branch:        res.Branch,
		BranchCreated: res.BranchCreated,
		SetupError:    res.SetupError,
		SetupState:    toProtoSetupState(res.SetupState),
	}, nil
}

// DeleteWorktree removes a worktree, requiring confirmation when work is at
// risk (see the domain Service.DeleteWorktree).
func (s *Server) DeleteWorktree(ctx context.Context, req *lumberjackv1.DeleteWorktreeRequest) (*lumberjackv1.DeleteWorktreeResponse, error) {
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	res, err := s.svc.DeleteWorktree(ctx, repo, req.GetWorktree(), req.GetForce())
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.DeleteWorktreeResponse{
		Deleted:              res.Deleted,
		RequiresConfirmation: res.RequiresConfirmation,
		CommitsAtRisk:        res.CommitsAtRisk,
		Message:              res.Message,
	}, nil
}

// DeleteRepository stops tracking a repository, removing it and its worktree
// rows from the database only (nothing on disk or on GitHub).
func (s *Server) DeleteRepository(ctx context.Context, req *lumberjackv1.DeleteRepositoryRequest) (*lumberjackv1.DeleteRepositoryResponse, error) {
	if req.GetRepository() == "" {
		return nil, status.Error(codes.InvalidArgument, "repository is required")
	}
	repo, err := s.db.FindRepository(ctx, req.GetRepository())
	if err != nil {
		return nil, toStatus(err)
	}
	removed, err := s.db.DeleteRepository(ctx, repo.ID)
	if err != nil {
		return nil, toStatus(err)
	}
	return &lumberjackv1.DeleteRepositoryResponse{
		WorktreesRemoved: removed,
		Message:          fmt.Sprintf("stopped tracking %s (removed %d worktree(s) from the database)", displayName(repo), removed),
	}, nil
}

// Sync reconciles one repository (req.Repository set) or every tracked
// repository (empty), streaming progress as it runs.
func (s *Server) Sync(req *lumberjackv1.SyncRequest, stream grpc.ServerStreamingServer[lumberjackv1.SyncResponse]) error {
	repos, err := s.resolveScope(stream.Context(), req.GetRepository())
	if err != nil {
		return err
	}

	for _, repo := range repos {
		if err := s.syncOne(stream, repo); err != nil {
			return err
		}
	}
	return nil
}

// syncOne runs one repository's sync, streaming progress then a final summary.
func (s *Server) syncOne(stream grpc.ServerStreamingServer[lumberjackv1.SyncResponse], repo *schema.Repository) error {
	name := displayName(repo)
	progress := func(c WorktreeChange) {
		// A send error (client hung up) surfaces via the next Send in the
		// summary path; progress events are best-effort.
		_ = stream.Send(&lumberjackv1.SyncResponse{Repository: name, Change: toProtoChange(c)})
	}

	created, removed, syncErr := s.svc.SyncRepository(stream.Context(), repo, progress)
	summary := toProtoSyncSummary(created, removed, syncErr)
	summary.SshKeychain = toProtoSSHKeychain(s.svc.SSHKeychain(stream.Context(), repo))

	return stream.Send(&lumberjackv1.SyncResponse{
		Repository: name,
		Completed:  true,
		Summary:    summary,
	})
}

// Tidy moves misplaced worktrees back to their idiomatic locations, for one
// repository (req.Repository set) or every tracked one (empty).
func (s *Server) Tidy(ctx context.Context, req *lumberjackv1.TidyRequest) (*lumberjackv1.TidyResponse, error) {
	// A worktree reference is only unambiguous within one repository. Rejected on
	// the request, not on how many repositories happen to be tracked, so the same
	// command is not valid on a one-repo machine and invalid on the next.
	if req.GetWorktree() != "" && req.GetRepository() == "" {
		return nil, status.Error(codes.InvalidArgument, "worktree requires a repository")
	}
	repos, err := s.resolveScope(ctx, req.GetRepository())
	if err != nil {
		return nil, err
	}
	opts := TidyOptions{
		Ref:           req.GetWorktree(),
		DryRun:        req.GetDryRun(),
		LockStrategy:  toLockStrategy(req.GetLockStrategy()),
		LockDecisions: toLockDecisions(req.GetLockDecisions()),
	}
	// Abort promises that nothing is moved, so every repository in scope must be
	// checked before the first one is touched — otherwise a `tidy` with no
	// --repository tidies A in full and only then aborts on B, and the moves in A
	// are discarded along with the error and never reported. Skipped when no
	// abort is possible, so an ordinary tidy pays nothing for it.
	if opts.CanAbortOnLock() && !opts.DryRun {
		for _, repo := range repos {
			if err := s.svc.TidyAbortCheck(ctx, repo, opts); err != nil {
				return nil, toStatus(err)
			}
		}
	}

	resp := &lumberjackv1.TidyResponse{}
	for _, repo := range repos {
		moves, err := s.svc.TidyRepository(ctx, repo, opts)
		if err != nil {
			return nil, toStatus(err)
		}
		name := displayName(repo)
		for _, m := range moves {
			resp.Moves = append(resp.Moves, &lumberjackv1.TidyMove{
				Repository: name, Branch: m.Branch,
				From: m.From, To: m.To, Moved: m.Moved, Error: m.Err,
				Locked: m.Locked, LockReason: m.LockReason,
			})
		}
	}
	return resp, nil
}

// toLockStrategy maps the proto enum to the domain one. An unrecognised or
// unset value becomes LockSkip: the daemon cannot prompt, so it leaves a lock
// (and the worktree) alone.
func toLockStrategy(s lumberjackv1.LockStrategy) LockStrategy {
	switch s {
	case lumberjackv1.LockStrategy_LOCK_STRATEGY_UNLOCK:
		return LockUnlock
	case lumberjackv1.LockStrategy_LOCK_STRATEGY_DELETE:
		return LockDelete
	case lumberjackv1.LockStrategy_LOCK_STRATEGY_ABORT:
		return LockAbort
	default:
		return LockSkip
	}
}

// toLockDecisions indexes the request's per-worktree lock choices by directory,
// the key TidyOptions uses. A repeated later entry for the same path wins,
// which is what a client that resent a decision would mean.
func toLockDecisions(decisions []*lumberjackv1.LockDecision) map[string]LockStrategy {
	if len(decisions) == 0 {
		return nil
	}
	byPath := make(map[string]LockStrategy, len(decisions))
	for _, d := range decisions {
		byPath[d.GetWorktreePath()] = toLockStrategy(d.GetStrategy())
	}
	return byPath
}

// resolveScope turns a request's repository field into the repositories to
// operate on: the one it names, or every tracked repository when empty. It is
// the shared scoping rule for the RPCs that accept either (Sync, Tidy).
func (s *Server) resolveScope(ctx context.Context, ref string) ([]*schema.Repository, error) {
	if ref != "" {
		repo, err := s.db.FindRepository(ctx, ref)
		if err != nil {
			return nil, toStatus(err)
		}
		return []*schema.Repository{repo}, nil
	}
	all, err := s.db.ListRepositories(ctx)
	if err != nil {
		return nil, toStatus(err)
	}
	repos := make([]*schema.Repository, len(all))
	for i := range all {
		repos[i] = &all[i]
	}
	return repos, nil
}

// Watch opens a long-lived stream of worktree/repository change events. It
// first sends one SNAPSHOT event per tracked repository (current state, so a
// client can render immediately), then forwards live deltas from the
// Service's Broadcaster until the client disconnects or the subscriber falls
// too far behind and is dropped.
func (s *Server) Watch(_ *lumberjackv1.WatchRequest, stream grpc.ServerStreamingServer[lumberjackv1.WatchResponse]) error {
	ctx := stream.Context()

	// Subscribe before reading the snapshot so no event published in between is
	// missed — worst case a delta is sent twice (once implicitly via the
	// snapshot, once as a delta), never dropped.
	events, unsubscribe := s.svc.Subscribe()
	defer unsubscribe()

	repos, err := s.db.ListRepositories(ctx)
	if err != nil {
		return toStatus(err)
	}
	for i := range repos {
		repo := &repos[i]
		worktrees, err := s.protoWorktrees(ctx, repo)
		if err != nil {
			return toStatus(err)
		}
		if err := stream.Send(&lumberjackv1.WatchResponse{
			Type:       lumberjackv1.WatchResponseType_WATCH_RESPONSE_TYPE_SNAPSHOT,
			Repository: toProtoRepository(repo),
			Worktrees:  worktrees,
		}); err != nil {
			return err
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-events:
			if !ok {
				return status.Error(codes.ResourceExhausted, "watch subscriber fell behind and was disconnected")
			}
			pb := toProtoWatchResponse(ev)
			if ev.Type == EventSyncFinished {
				if pb.Worktrees, err = s.protoWorktrees(ctx, ev.Repository); err != nil {
					log.Printf("watch: listing worktrees of %s after sync: %v", displayName(ev.Repository), err)
				}
			}
			if err := stream.Send(pb); err != nil {
				return err
			}
		}
	}
}

// toStatus maps domain errors onto gRPC status codes. Sentinel errors from the
// database package become NotFound/AlreadyExists; everything else is Internal.
func toStatus(err error) error {
	switch {
	case errors.Is(err, database.ErrRepositoryNotFound), errors.Is(err, database.ErrWorktreeNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, database.ErrRepositoryExists):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, setup.ErrInvalid):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, ErrTidyAborted):
		return status.Error(codes.Aborted, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}
