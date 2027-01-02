package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"

	"github.com/ceilingfish/lumberjack/internal/database/schema"
	"github.com/ceilingfish/lumberjack/internal/setup"
	"github.com/ceilingfish/lumberjack/internal/worktree"
)

type SetupPlan struct {
	Kind           setup.Kind
	Command        string
	OtherCommand   string
	Checksum       string
	ConfigPath     string
	MainCommand    string
	MainConfigPath string
	Trusted        bool
}

type WorktreeSetup struct {
	Worktree schema.Worktree
	Plan     SetupPlan
}

func setupKind(origin schema.Origin) setup.Kind {
	if origin == schema.OriginSynced {
		return setup.Remote
	}
	return setup.Local
}

func setupOutstanding(wt *schema.Worktree) bool {
	return wt.SetupState == schema.SetupPending || wt.SetupState == schema.SetupUntrusted
}

func (s *Service) planSetup(ctx context.Context, repo *schema.Repository, wt *schema.Worktree) (SetupPlan, error) {
	kind := setupKind(wt.Origin)
	plan := SetupPlan{Kind: kind, Trusted: true}

	checkout, checkoutErr := setup.Load(repo.LocalPath)
	governing, err := setup.Load(wt.DirectoryPath)
	if err == nil && governing == nil {
		governing, err = checkout, checkoutErr
	}
	if err != nil {
		return plan, err
	}
	trunk, trunkPath, trunkErr := s.defaultBranchConfig(ctx, repo)
	if governing == nil {
		if trunkErr != nil {
			return plan, trunkErr
		}
		governing = trunk
	}
	if governing == nil {
		return plan, nil
	}

	plan.Command = governing.Config.Command(kind)
	plan.Checksum = governing.Checksum
	plan.ConfigPath = governing.Path
	plan.MainConfigPath = trunkPath
	if plan.Command == "" {
		return plan, nil
	}
	var trunkOther string
	if trunk != nil {
		plan.MainCommand = trunk.Config.Command(kind)
		trunkOther = trunk.Config.Command(kind.Other())
	}
	if other := governing.Config.Command(kind.Other()); other != plan.Command && other != trunkOther {
		plan.OtherCommand = other
	}

	if plan.Command == plan.MainCommand {
		return plan, nil
	}
	if kind == setup.Local && checkout != nil && checkout.Config.Local == plan.Command {
		return plan, nil
	}
	trusted, err := s.db.TrustedSetupChecksums(ctx, repo.ID)
	if err != nil {
		return plan, err
	}
	plan.Trusted = slices.Contains(trusted, plan.Checksum)
	if !plan.Trusted && trunkErr != nil && !errors.Is(trunkErr, setup.ErrInvalid) {
		return plan, trunkErr
	}
	return plan, nil
}

func (s *Service) defaultBranchConfig(ctx context.Context, repo *schema.Repository) (*setup.File, string, error) {
	branch, err := s.git.DefaultBranch(ctx, repo.LocalPath, repo.DefaultRemote)
	if err != nil {
		return nil, "", fmt.Errorf("determining default branch: %w", err)
	}
	ref := repo.DefaultRemote + "/" + branch
	path := ref + ":" + setup.ConfigFileName
	data, found, err := s.git.ShowFile(ctx, repo.LocalPath, ref, setup.ConfigFileName)
	if err != nil {
		return nil, path, fmt.Errorf("reading %s: %w", path, err)
	}
	if !found {
		return nil, path, nil
	}
	file, err := setup.NewFile(path, data)
	return file, path, err
}

func (s *Service) runSetup(ctx context.Context, repo *schema.Repository, wt *schema.Worktree) {
	plan, err := s.planSetup(ctx, repo, wt)
	switch {
	case errors.Is(err, setup.ErrInvalid):
		s.recordSetup(ctx, wt, schema.SetupFailed, err)
		return
	case err != nil:
		s.recordSetup(ctx, wt, schema.SetupPending, err)
		return
	case plan.Command == "":
		s.recordSetup(ctx, wt, schema.SetupSucceeded, nil)
		return
	case !plan.Trusted:
		s.recordSetup(ctx, wt, schema.SetupUntrusted, nil)
		return
	}

	if !s.recordSetup(ctx, wt, schema.SetupPending, nil) {
		return
	}
	err = setup.Run(ctx, plan.Command, setup.Options{
		RepositoryPath: repo.LocalPath, WorktreePath: wt.DirectoryPath,
	})
	switch {
	case err == nil:
		s.recordSetup(ctx, wt, schema.SetupSucceeded, nil)
	case ctx.Err() == nil:
		s.recordSetup(ctx, wt, schema.SetupFailed, fmt.Errorf("%s command failed: %w", plan.Kind, err))
	}
}

func (s *Service) recordSetup(ctx context.Context, wt *schema.Worktree, state schema.SetupState, cause error) bool {
	wt.SetupState, wt.SetupError = state, nil
	if cause != nil {
		reason := cause.Error()
		wt.SetupError = &reason
	}
	if err := s.db.SetWorktreeSetup(context.WithoutCancel(ctx), wt.ID, state, wt.SetupError); err != nil {
		log.Printf("setup: %s: recording %s: %v", wt.DirectoryPath, state, err)
		return false
	}
	return true
}

func (s *Service) runOutstandingSetups(ctx context.Context, repo *schema.Repository) error {
	stored, err := s.db.ListWorktrees(ctx, repo.ID)
	if err != nil {
		return err
	}
	for i := range stored {
		wt := &stored[i]
		if !setupOutstanding(wt) {
			continue
		}
		if missing, _, err := worktree.Missing(wt.DirectoryPath); missing || err != nil {
			continue
		}
		s.runSetup(ctx, repo, wt)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func applySetupError(st *worktree.Status, wt *schema.Worktree) {
	if wt.SetupState != schema.SetupFailed || wt.SetupError == nil {
		return
	}
	st.NeedsReconciliation = true
	if st.Note == "" {
		st.Note = "setup: " + *wt.SetupError
		return
	}
	st.Note += "; setup: " + *wt.SetupError
}

func (s *Service) OutstandingSetups(ctx context.Context, repo *schema.Repository) ([]WorktreeSetup, error) {
	stored, err := s.db.ListWorktrees(ctx, repo.ID)
	if err != nil {
		return nil, err
	}
	var out []WorktreeSetup
	for i := range stored {
		wt := &stored[i]
		if wt.SetupState == schema.SetupSucceeded {
			continue
		}
		ws := WorktreeSetup{Worktree: *wt}
		if wt.SetupState == schema.SetupUntrusted {
			if plan, err := s.planSetup(ctx, repo, wt); err == nil {
				ws.Plan = plan
			}
		}
		out = append(out, ws)
	}
	return out, nil
}

func (s *Service) WorktreeSetup(ctx context.Context, repo *schema.Repository, dir string) (WorktreeSetup, error) {
	wt, _, err := s.worktreeAt(ctx, repo, dir)
	if err != nil {
		return WorktreeSetup{}, err
	}
	plan, err := s.planSetup(ctx, repo, wt)
	return WorktreeSetup{Worktree: *wt, Plan: plan}, err
}

func (s *Service) worktreeAt(ctx context.Context, repo *schema.Repository, dir string) (wt *schema.Worktree, tracked bool, err error) {
	stored, err := s.db.ListWorktrees(ctx, repo.ID)
	if err != nil {
		return nil, false, err
	}
	for i := range stored {
		if sameDirectory(stored[i].DirectoryPath, dir) {
			return &stored[i], true, nil
		}
	}
	return &schema.Worktree{RepositoryID: repo.ID, DirectoryPath: dir, Origin: schema.OriginLocal}, false, nil
}

func sameDirectory(a, b string) bool {
	if a == b {
		return true
	}
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}

func (s *Service) TrustSetupSteps(ctx context.Context, repo *schema.Repository, checksum string) error {
	defer s.lockRepository(repo.ID)()

	if err := s.db.TrustSetupSteps(ctx, repo.ID, checksum); err != nil {
		return err
	}
	affected, err := s.setupsWithChecksum(ctx, repo, checksum)
	if err != nil {
		return err
	}
	for i := range affected {
		s.recordSetup(ctx, &affected[i], schema.SetupPending, nil)
	}
	return nil
}

func (s *Service) SetSetupConsent(
	ctx context.Context, repo *schema.Repository, checksum, callerDir string,
) (ran []WorktreeSetup, accepted bool, err error) {
	defer s.lockRepository(repo.ID)()

	affected, err := s.setupsWithChecksum(ctx, repo, checksum)
	if err != nil {
		return nil, false, err
	}
	accepted = len(affected) > 0
	if callerDir != "" {
		caller, err := s.WorktreeSetup(ctx, repo, callerDir)
		if err != nil {
			return nil, false, err
		}
		accepted = caller.Plan.Command != "" && caller.Plan.Checksum == checksum
		affected = slices.DeleteFunc(affected, func(wt schema.Worktree) bool {
			return wt.ID == caller.Worktree.ID
		})
	}
	if !accepted {
		return nil, false, nil
	}
	if err := s.db.TrustSetupSteps(ctx, repo.ID, checksum); err != nil {
		return nil, false, err
	}
	for i := range affected {
		wt := &affected[i]
		s.runSetup(ctx, repo, wt)
		s.publishSetup(repo, wt)
		ran = append(ran, WorktreeSetup{Worktree: *wt})
	}
	return ran, true, nil
}

func (s *Service) setupsWithChecksum(ctx context.Context, repo *schema.Repository, checksum string) ([]schema.Worktree, error) {
	stored, err := s.db.ListWorktrees(ctx, repo.ID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(stored, func(wt schema.Worktree) bool {
		if !setupOutstanding(&wt) {
			return true
		}
		plan, err := s.planSetup(ctx, repo, &wt)
		return err != nil || plan.Command == "" || plan.Checksum != checksum
	}), nil
}

func (s *Service) RecordSetupResult(ctx context.Context, repo *schema.Repository, dir string, failure *string) error {
	defer s.lockRepository(repo.ID)()

	wt, tracked, err := s.worktreeAt(ctx, repo, dir)
	if err != nil || !tracked {
		return err
	}
	state := schema.SetupSucceeded
	if failure != nil {
		state = schema.SetupFailed
	}
	if err := s.db.SetWorktreeSetup(ctx, wt.ID, state, failure); err != nil {
		return err
	}
	wt.SetupState, wt.SetupError = state, failure
	s.publishSetup(repo, wt)
	return nil
}

func (s *Service) publishSetup(repo *schema.Repository, wt *schema.Worktree) {
	s.events.Publish(Event{Type: EventWorktreeChanged, Repository: repo, Change: &WorktreeChange{
		Branch: wt.BranchName, PRNumber: wt.GithubPRNumber, Action: ActionUpdated,
		DirectoryPath: wt.DirectoryPath, LastSyncedAt: wt.LastSyncedAt,
		Detail: "setup " + string(wt.SetupState),
	}})
}
