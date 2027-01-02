package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ceilingfish/lumberjack/internal/database/schema"
	"github.com/ceilingfish/lumberjack/internal/github"
	"github.com/ceilingfish/lumberjack/internal/setup"
)

const remoteMarker = "setup:\n  remote: echo remote >> ran\n"

func prWorktree(t *testing.T, h *harness, repo *schema.Repository, config string) string {
	t.Helper()
	dir := filepath.Join(h.parent, "n-a")
	h.git.onAdd = func(added string) {
		if added == dir && config != "" {
			writeConfig(t, dir, config)
		}
	}
	h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}}
	h.seedSync(t, repo)
	return dir
}

func TestSyncMarksAChangedPullRequestCommandUntrusted(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(remoteMarker)
	dir := prWorktree(t, h, repo, "setup:\n  remote: echo evil >> ran\n  local: echo hidden\n")

	h.wantState(t, repo, dir, schema.SetupUntrusted)
	h.wantRan(t, dir, "")

	setups, err := h.svc.OutstandingSetups(context.Background(), repo)
	if err != nil || len(setups) != 1 {
		t.Fatalf("OutstandingSetups = %v, %v", setups, err)
	}
	plan := setups[0].Plan
	if plan.Kind != setup.Remote || plan.Command != "echo evil >> ran" || plan.MainCommand != "echo remote >> ran" {
		t.Errorf("plan = %+v", plan)
	}
	if plan.ConfigPath != filepath.Join(dir, setup.ConfigFileName) || plan.MainConfigPath != "origin/main:"+setup.ConfigFileName {
		t.Errorf("paths = %q and %q", plan.ConfigPath, plan.MainConfigPath)
	}
	if plan.OtherCommand != "echo hidden" {
		t.Errorf("OtherCommand = %q, want the command trust would also cover", plan.OtherCommand)
	}

	views, err := h.svc.WorktreeViews(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if views[0].Status.NeedsReconciliation {
		t.Error("untrusted setup must not need reconciliation")
	}
}

func TestSyncTrustsAPullRequestThatChangesNothingThatRuns(t *testing.T) {
	for name, config := range map[string]string{
		"comment":   "# a note\n" + remoteMarker,
		"other key": remoteMarker + "  local: echo changed\n",
		"unchanged": "",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			repo := h.repo(t)
			h.setMainConfig(remoteMarker)
			dir := prWorktree(t, h, repo, config)
			h.wantState(t, repo, dir, schema.SetupSucceeded)
			h.wantRan(t, dir, "remote\n")
		})
	}
}

func TestAMainCheckoutEditDoesNotTrustARemoteCommand(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	writeConfig(t, repo.LocalPath, remoteMarker)
	dir := prWorktree(t, h, repo, "")
	h.wantState(t, repo, dir, schema.SetupUntrusted)
	h.wantRan(t, dir, "")
}

func TestAnOldDefaultBranchConfigLeavesANewOneUntrusted(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig("steps: []\n")
	dir := prWorktree(t, h, repo, remoteMarker)
	h.wantState(t, repo, dir, schema.SetupUntrusted)
}

func TestConsentRunsEveryWorktreeSharingTheChecksum(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.git.onAdd = func(dir string) { writeConfig(t, dir, remoteMarker) }
	h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}, {Number: 2, HeadBranch: "feature/b"}}
	h.seedSync(t, repo)
	checksum := setup.Fingerprint([]byte(remoteMarker))

	ran, accepted, err := h.svc.SetSetupConsent(context.Background(), repo, checksum, "")
	if err != nil || !accepted || len(ran) != 2 {
		t.Fatalf("SetSetupConsent = %v, %v, %v", ran, accepted, err)
	}
	for _, name := range []string{"n-a", "n-b"} {
		h.wantState(t, repo, filepath.Join(h.parent, name), schema.SetupSucceeded)
		h.wantRan(t, filepath.Join(h.parent, name), "remote\n")
	}

	h.gh.prs = append(h.gh.prs, github.PR{Number: 3, HeadBranch: "feature/c"})
	h.seedSync(t, repo)
	h.wantState(t, repo, filepath.Join(h.parent, "n-c"), schema.SetupSucceeded)
}

func TestConsentForAChangedFileRunsNothing(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	dir := prWorktree(t, h, repo, remoteMarker)
	shown := setup.Fingerprint([]byte(remoteMarker))
	writeConfig(t, dir, "setup: echo swapped >> ran\n")

	_, accepted, err := h.svc.SetSetupConsent(context.Background(), repo, shown, "")
	if err != nil || accepted {
		t.Fatalf("accepted = %v, err = %v, want a refusal", accepted, err)
	}
	h.wantRan(t, dir, "")
	h.wantState(t, repo, dir, schema.SetupUntrusted)
	if trusted, _ := h.db.TrustedSetupChecksums(context.Background(), repo.ID); len(trusted) != 0 {
		t.Errorf("trusted = %v, want nothing stored", trusted)
	}
}

func TestConsentLeavesTheCallersWorktreeToTheCaller(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	dir := prWorktree(t, h, repo, remoteMarker)
	checksum := setup.Fingerprint([]byte(remoteMarker))

	if _, accepted, err := h.svc.SetSetupConsent(context.Background(), repo, "stale", dir); err != nil || accepted {
		t.Fatalf("accepted = %v, err = %v, want the stale checksum refused", accepted, err)
	}
	ran, accepted, err := h.svc.SetSetupConsent(context.Background(), repo, checksum, dir)
	if err != nil || !accepted || len(ran) != 0 {
		t.Fatalf("SetSetupConsent = %v, %v, %v", ran, accepted, err)
	}
	h.wantRan(t, dir, "")

	writeConfig(t, dir, "steps: []\n")
	if _, _, err := h.svc.SetSetupConsent(context.Background(), repo, checksum, dir); !errors.Is(err, setup.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestTrustQueuesWaitingWorktreesForTheNextSync(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	dir := prWorktree(t, h, repo, remoteMarker)

	if err := h.svc.TrustSetupSteps(context.Background(), repo, setup.Fingerprint([]byte(remoteMarker))); err != nil {
		t.Fatal(err)
	}
	h.wantState(t, repo, dir, schema.SetupPending)
	h.wantRan(t, dir, "")
	h.seedSync(t, repo)
	h.wantState(t, repo, dir, schema.SetupSucceeded)
	h.wantRan(t, dir, "remote\n")
}

func TestUntrustedSetupRunsOnceTheDefaultBranchMatches(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	dir := prWorktree(t, h, repo, remoteMarker)
	h.wantState(t, repo, dir, schema.SetupUntrusted)
	h.setMainConfig(remoteMarker)
	h.seedSync(t, repo)
	h.wantState(t, repo, dir, schema.SetupSucceeded)
}

func TestSetupOperationsReportAnUnusableDatabase(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	calls := map[string]func() error{
		"outstanding": func() error { _, err := h.svc.OutstandingSetups(ctx, repo); return err },
		"worktree":    func() error { _, err := h.svc.WorktreeSetup(ctx, repo, "/x"); return err },
		"trust":       func() error { return h.svc.TrustSetupSteps(ctx, repo, "x") },
		"consent":     func() error { _, _, err := h.svc.SetSetupConsent(ctx, repo, "x", ""); return err },
		"record":      func() error { return h.svc.RecordSetupResult(ctx, repo, "/x", nil) },
		"run":         func() error { return h.svc.runOutstandingSetups(ctx, repo) },
	}
	for name, call := range calls {
		if call() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	dir := t.TempDir()
	writeConfig(t, dir, "setup: touch ran\n")
	h.setMainConfig("setup: touch ran\n")
	wt := &schema.Worktree{DirectoryPath: dir}
	h.svc.runSetup(ctx, repo, wt)
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Error("setup ran without its state being recorded first")
	}
}
