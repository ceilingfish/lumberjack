package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ceilingfish/lumberjack/internal/database/schema"
	"github.com/ceilingfish/lumberjack/internal/github"
	"github.com/ceilingfish/lumberjack/internal/setup"
	"github.com/ceilingfish/lumberjack/internal/worktree"
)

const bothMarkers = "setup:\n  local: echo local >> ran\n  remote: echo remote >> ran\n"

func writeConfig(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, setup.ConfigFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) setMainConfig(body string) {
	h.git.configFiles = map[string][]byte{"origin/main:" + setup.ConfigFileName: []byte(body)}
}

func (h *harness) worktreeRow(t *testing.T, repo *schema.Repository, dir string) schema.Worktree {
	t.Helper()
	rows, err := h.db.ListWorktrees(context.Background(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.DirectoryPath == dir {
			return row
		}
	}
	t.Fatalf("no worktree tracked at %s", dir)
	return schema.Worktree{}
}

func (h *harness) wantState(t *testing.T, repo *schema.Repository, dir string, want schema.SetupState) {
	t.Helper()
	row := h.worktreeRow(t, repo, dir)
	if row.SetupState != want {
		reason := ""
		if row.SetupError != nil {
			reason = *row.SetupError
		}
		t.Errorf("%s: setup state = %q (%s), want %q", filepath.Base(dir), row.SetupState, reason, want)
	}
}

func (h *harness) wantRan(t *testing.T, dir, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, "ran"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s: ran = %q, want %q", filepath.Base(dir), got, want)
	}
}

func (h *harness) adopt(t *testing.T, name, branch string) string {
	t.Helper()
	dir := filepath.Join(h.parent, name)
	if err := mkWorktreeDir(dir); err != nil {
		t.Fatal(err)
	}
	h.git.worktrees = append(h.git.worktrees, worktree.Ref{Dir: dir, Branch: branch})
	return dir
}

func TestAddWorktreeRunsSetupWithoutAsking(t *testing.T) {
	cases := map[string]struct{ checkout, main string }{
		"string from the default branch": {"", "setup: echo local >> ran\n"},
		"local from the default branch":  {"", bothMarkers},
		"string from the main checkout":  {"setup: echo local >> ran\n", ""},
		"local from the main checkout":   {bothMarkers, "setup: echo pushed >> ran\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			repo := h.repo(t)
			if c.checkout != "" {
				writeConfig(t, repo.LocalPath, c.checkout)
			}
			if c.main != "" {
				h.setMainConfig(c.main)
			}
			res, err := h.svc.AddWorktree(context.Background(), repo, "feature/a")
			if err != nil {
				t.Fatalf("AddWorktree: %v", err)
			}
			if res.SetupState != schema.SetupSucceeded || res.SetupError != "" {
				t.Errorf("setup = %q (%s), want succeeded", res.SetupState, res.SetupError)
			}
			h.wantState(t, repo, res.DirectoryPath, schema.SetupSucceeded)
			h.wantRan(t, res.DirectoryPath, "local\n")
		})
	}
}

func TestAddWorktreeDoesNotRunABranchsOwnUntrustedCommand(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(bothMarkers)
	h.git.onAdd = func(dir string) { writeConfig(t, dir, "setup: echo other >> ran\n") }

	res, err := h.svc.AddWorktree(context.Background(), repo, "feature/a")
	if err != nil {
		t.Fatalf("AddWorktree: %v", err)
	}
	if res.SetupState != schema.SetupUntrusted {
		t.Errorf("SetupState = %q, want untrusted", res.SetupState)
	}
	h.wantRan(t, res.DirectoryPath, "")
}

func TestAWorktreesOwnTrustedConfigWins(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	own := "setup: echo own >> ran\n"
	h.setMainConfig(bothMarkers)
	writeConfig(t, repo.LocalPath, "setup: echo checkout >> ran\n")
	h.git.onAdd = func(dir string) { writeConfig(t, dir, own) }
	if err := h.db.TrustSetupSteps(context.Background(), repo.ID, setup.Fingerprint([]byte(own))); err != nil {
		t.Fatal(err)
	}
	res, err := h.svc.AddWorktree(context.Background(), repo, "feature/a")
	if err != nil {
		t.Fatal(err)
	}
	h.wantRan(t, res.DirectoryPath, "own\n")
}

func TestSyncChoosesTheCommandByOriginAndRunsItOnce(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(bothMarkers)
	h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}, {Number: 2, HeadBranch: "feature/mine"}}
	claimed := h.adopt(t, "claimed", "feature/mine")
	orphan := h.adopt(t, "orphan", "feature/orphan")

	h.seedSync(t, repo)
	h.seedSync(t, repo)

	created := filepath.Join(h.parent, "n-a")
	for dir, want := range map[string]string{created: "remote\n", claimed: "local\n", orphan: "local\n"} {
		h.wantState(t, repo, dir, schema.SetupSucceeded)
		h.wantRan(t, dir, want)
	}
}

func TestAnOmittedKeyMeansNoSetup(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}}
	h.setMainConfig("setup:\n  local: echo local >> ran\n")
	h.seedSync(t, repo)
	h.wantState(t, repo, filepath.Join(h.parent, "n-a"), schema.SetupSucceeded)
	h.wantRan(t, filepath.Join(h.parent, "n-a"), "")

	h.setMainConfig("setup:\n  remote: echo remote >> ran\n")
	res, err := h.svc.AddWorktree(context.Background(), repo, "feature/b")
	if err != nil {
		t.Fatal(err)
	}
	if res.SetupState != schema.SetupSucceeded {
		t.Errorf("SetupState = %q, want succeeded", res.SetupState)
	}
	h.wantRan(t, res.DirectoryPath, "")
}

func TestTheBackgroundSyncRunsAllowedSetup(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(bothMarkers)
	h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}, {Number: 2, HeadBranch: "feature/b"}}
	h.git.onAdd = func(dir string) {
		if filepath.Base(dir) == "n-b" {
			writeConfig(t, dir, "setup: echo other >> ran\n")
		}
	}
	syncAll(context.Background(), h.svc, h.db)
	h.wantState(t, repo, filepath.Join(h.parent, "n-a"), schema.SetupSucceeded)
	h.wantState(t, repo, filepath.Join(h.parent, "n-b"), schema.SetupUntrusted)
}

func TestInitLeavesAdoptedWorktreesForTheNextSync(t *testing.T) {
	h := newHarness(t)
	h.setMainConfig(bothMarkers)
	dir := h.adopt(t, "orphan", "feature/orphan")
	repo, _, err := h.svc.InitRepository(context.Background(), filepath.Join(h.parent, "n"))
	if err != nil {
		t.Fatal(err)
	}
	h.wantState(t, repo, dir, schema.SetupPending)
	h.wantRan(t, dir, "")
	h.seedSync(t, repo)
	h.wantState(t, repo, dir, schema.SetupSucceeded)
	h.wantRan(t, dir, "local\n")
}

func TestAFailedSetupIsKeptReportedAndNotRetried(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig("setup: |\n  echo tried >> ran\n  false\n  echo later >> ran\n")
	dir := h.adopt(t, "orphan", "feature/orphan")
	h.seedSync(t, repo)
	h.seedSync(t, repo)
	h.wantState(t, repo, dir, schema.SetupFailed)
	h.wantRan(t, dir, "tried\n")

	views, err := h.svc.WorktreeViews(context.Background(), repo)
	if err != nil || len(views) != 1 {
		t.Fatalf("WorktreeViews = %v, %v", views, err)
	}
	if st := views[0].Status; !st.NeedsReconciliation || !strings.Contains(st.Note, "setup: local command failed") {
		t.Errorf("status = %+v, want the failure flagged", st)
	}
}

func TestAnInterruptedSetupStaysPending(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig("setup: |\n  echo started >> ran\n  test -e resume || exec sleep 30\n")
	dir := h.adopt(t, "orphan", "feature/orphan")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := h.svc.SyncRepository(ctx, repo, nil)
		done <- err
	}()
	for {
		if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("sync finished early: %v", err)
		default:
		}
	}
	h.wantState(t, repo, dir, schema.SetupPending)
	cancel()
	<-done
	h.wantState(t, repo, dir, schema.SetupPending)

	if err := os.WriteFile(filepath.Join(dir, "resume"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.seedSync(t, repo)
	h.wantState(t, repo, dir, schema.SetupSucceeded)
}

func TestSetupSkipsAMissingDirectory(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(bothMarkers)
	dir := filepath.Join(h.parent, "gone")
	if err := h.db.CreateWorktree(context.Background(), &schema.Worktree{
		RepositoryID: repo.ID, BranchName: "gone", DirectoryPath: dir,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.runOutstandingSetups(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	h.wantState(t, repo, dir, schema.SetupPending)
}

func TestInvalidConfigsFailSetup(t *testing.T) {
	for name, main := range map[string]string{"old": "steps: []\n", "invalid": "setup: 3\n"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			repo := h.repo(t)
			h.setMainConfig(main)
			res, err := h.svc.AddWorktree(context.Background(), repo, "feature/a")
			if err != nil {
				t.Fatal(err)
			}
			if res.SetupState != schema.SetupFailed || !strings.Contains(res.SetupError, "setup") {
				t.Errorf("setup = %q (%s), want failed", res.SetupState, res.SetupError)
			}
		})
	}
}

func TestAnUnreadableDefaultBranchLeavesSetupPending(t *testing.T) {
	broken := errors.New("fatal: bad object")
	for name, breakGit := range map[string]func(*fakeGit){
		"show":           func(g *fakeGit) { g.showFileErr = broken },
		"default branch": func(g *fakeGit) { g.defaultBranchErr = broken },
	} {
		for _, own := range []string{"", "setup: echo own >> ran\n"} {
			t.Run(name+own, func(t *testing.T) {
				h := newHarness(t)
				repo := h.repo(t)
				breakGit(h.git)
				h.git.onAdd = func(dir string) {
					if own != "" {
						writeConfig(t, dir, own)
					}
				}
				res, err := h.svc.AddWorktree(context.Background(), repo, "feature/a")
				if err != nil {
					t.Fatal(err)
				}
				if res.SetupState != schema.SetupPending || !strings.Contains(res.SetupError, broken.Error()) {
					t.Errorf("setup = %q (%s), want pending with the cause", res.SetupState, res.SetupError)
				}
				h.wantRan(t, res.DirectoryPath, "")
			})
		}
	}
}

func TestSetupReceivesBothPaths(t *testing.T) {
	for name, pr := range map[string]bool{"local": false, "remote": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			repo := h.repo(t)
			h.setMainConfig("setup: printf '%s|%s' \"$LUMBERJACK_REPOSITORY_PATH\" \"$LUMBERJACK_WORKTREE_PATH\" > ran\n")
			dir := filepath.Join(h.parent, "n-a")
			if pr {
				h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}}
				h.seedSync(t, repo)
			} else if _, err := h.svc.AddWorktree(context.Background(), repo, "feature/a"); err != nil {
				t.Fatal(err)
			}
			h.wantRan(t, dir, repo.LocalPath+"|"+dir)
		})
	}
}

func TestWorktreeSetupForAnUntrackedDirectoryIsLocal(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(bothMarkers)
	dir := t.TempDir()
	ws, err := h.svc.WorktreeSetup(context.Background(), repo, dir)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Plan.Kind != setup.Local || ws.Worktree.DirectoryPath != dir || !ws.Plan.Trusted {
		t.Errorf("setup = %+v", ws)
	}
	if err := h.svc.RecordSetupResult(context.Background(), repo, dir, nil); err != nil {
		t.Errorf("RecordSetupResult: %v", err)
	}
}

func TestWorktreeSetupFollowsSymlinksToATrackedWorktree(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	h.setMainConfig(bothMarkers)
	h.gh.prs = []github.PR{{Number: 1, HeadBranch: "feature/a"}}
	h.seedSync(t, repo)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(h.parent, "n-a"), link); err != nil {
		t.Fatal(err)
	}
	ws, err := h.svc.WorktreeSetup(context.Background(), repo, link)
	if err != nil || ws.Plan.Kind != setup.Remote {
		t.Errorf("kind = %q, err = %v, want the tracked worktree's remote command", ws.Plan.Kind, err)
	}
}

func TestRecordSetupResult(t *testing.T) {
	h := newHarness(t)
	repo := h.repo(t)
	dir := h.adopt(t, "orphan", "feature/orphan")
	h.setMainConfig("setup: false\n")
	h.seedSync(t, repo)
	h.wantState(t, repo, dir, schema.SetupFailed)
	if err := h.svc.RecordSetupResult(context.Background(), repo, dir, nil); err != nil {
		t.Fatal(err)
	}
	h.wantState(t, repo, dir, schema.SetupSucceeded)
	reason := "exit status 2"
	if err := h.svc.RecordSetupResult(context.Background(), repo, dir, &reason); err != nil {
		t.Fatal(err)
	}
	h.wantState(t, repo, dir, schema.SetupFailed)
	if row := h.worktreeRow(t, repo, dir); row.SetupError == nil || *row.SetupError != reason {
		t.Errorf("SetupError = %v, want %q", row.SetupError, reason)
	}
}

func TestApplySetupError(t *testing.T) {
	reason := "exit status 1"
	for _, state := range []schema.SetupState{schema.SetupPending, schema.SetupUntrusted, schema.SetupSucceeded} {
		st := worktree.Status{}
		applySetupError(&st, &schema.Worktree{SetupState: state, SetupError: &reason})
		if st.NeedsReconciliation || st.Note != "" {
			t.Errorf("%s: status = %+v, want it untouched", state, st)
		}
	}
	st := worktree.Status{Note: "uncommitted changes"}
	applySetupError(&st, &schema.Worktree{SetupState: schema.SetupFailed, SetupError: &reason})
	if !st.NeedsReconciliation || st.Note != "uncommitted changes; setup: "+reason {
		t.Errorf("status = %+v, want both reasons", st)
	}
}
