package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// setupRepo makes t's temp dir look like a git worktree root (a `.git` entry is
// all setup.RepoRoot needs) and chdirs into it, so the daemon-free `setup`
// commands resolve their config there.
func setupRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatalf("Mkdir .git: %v", err)
	}
	t.Chdir(dir)
	return dir
}

// setupLinkedWorktree makes a main checkout and a linked
// worktree pointing at it (a `.git` file with a gitdir pointer, as
// `git worktree add` writes), chdirs into the worktree, and returns both paths.
func setupLinkedWorktree(t *testing.T) (main, worktree string) {
	t.Helper()
	root := t.TempDir()
	main, worktree = filepath.Join(root, "main"), filepath.Join(root, "wt")
	if err := os.MkdirAll(filepath.Join(main, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	pointer := "gitdir: " + filepath.Join(main, ".git", "worktrees", "wt") + "\n"
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte(pointer), 0o644); err != nil {
		t.Fatalf("WriteFile .git: %v", err)
	}
	t.Chdir(worktree)
	return main, worktree
}

type setupStub struct {
	stubService
	setup      *lumberjackv1.WorktreeSetup
	notFound   string
	getErr     error
	consentErr error
	trustErr   error
	recordErr  error
	changeTo   string
	refs       []string
	consents   []*lumberjackv1.SetSetupConsentRequest
	results    []*lumberjackv1.RecordSetupResultRequest
}

func (s *setupStub) GetWorktreeSetup(_ context.Context, req *lumberjackv1.GetWorktreeSetupRequest) (*lumberjackv1.GetWorktreeSetupResponse, error) {
	s.refs = append(s.refs, req.GetRepository())
	if s.getErr != nil {
		return nil, s.getErr
	}
	if req.GetRepository() == s.notFound {
		return nil, status.Error(codes.NotFound, "repository not found")
	}
	s.setup.DirectoryPath = req.GetDirectoryPath()
	return &lumberjackv1.GetWorktreeSetupResponse{Setup: s.setup}, nil
}

func (s *setupStub) ListOutstandingSetups(context.Context, *lumberjackv1.ListOutstandingSetupsRequest) (*lumberjackv1.ListOutstandingSetupsResponse, error) {
	resp := &lumberjackv1.ListOutstandingSetupsResponse{}
	if s.setup != nil && s.setup.GetState() != lumberjackv1.SetupState_SETUP_STATE_SUCCEEDED {
		resp.Setups = append(resp.Setups, s.setup)
	}
	return resp, s.getErr
}

func (s *setupStub) SetSetupConsent(_ context.Context, req *lumberjackv1.SetSetupConsentRequest) (*lumberjackv1.SetSetupConsentResponse, error) {
	if s.consentErr != nil {
		return nil, s.consentErr
	}
	s.consents = append(s.consents, req)
	if s.changeTo != "" {
		s.setup.Checksum, s.setup.Command, s.changeTo = s.changeTo, "touch changed.txt", ""
		return &lumberjackv1.SetSetupConsentResponse{}, nil
	}
	s.setup.State = lumberjackv1.SetupState_SETUP_STATE_SUCCEEDED
	return &lumberjackv1.SetSetupConsentResponse{Accepted: true}, nil
}

func (s *setupStub) TrustSetupSteps(ctx context.Context, req *lumberjackv1.TrustSetupStepsRequest) (*lumberjackv1.TrustSetupStepsResponse, error) {
	if s.trustErr != nil {
		return nil, s.trustErr
	}
	return s.stubService.TrustSetupSteps(ctx, req)
}

func (s *setupStub) RecordSetupResult(_ context.Context, req *lumberjackv1.RecordSetupResultRequest) (*lumberjackv1.RecordSetupResultResponse, error) {
	s.results = append(s.results, req)
	return &lumberjackv1.RecordSetupResultResponse{}, s.recordErr
}

func (s *setupStub) AddWorktree(_ context.Context, req *lumberjackv1.AddWorktreeRequest) (*lumberjackv1.AddWorktreeResponse, error) {
	return &lumberjackv1.AddWorktreeResponse{
		DirectoryPath: "/p/n-x", Branch: req.GetBranch(), SetupState: s.setup.GetState(), SetupError: s.setup.GetError(),
	}, nil
}

func setupFixture(repository string, trusted bool) *lumberjackv1.WorktreeSetup {
	w := &lumberjackv1.WorktreeSetup{
		Repository: "n", RepositoryPath: repository, BranchName: "feature/x", DirectoryPath: "/p/n-x",
		State: lumberjackv1.SetupState_SETUP_STATE_PENDING, SetupKey: "local", Trusted: trusted,
		Command: `printf %s "$LUMBERJACK_REPOSITORY_PATH" > ran.txt`, Checksum: "one",
		ConfigPath: "/p/n-x/.lumberjack.yml", MainConfigPath: "/p/n/.lumberjack.yml",
	}
	if !trusted {
		w.State = lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED
	}
	return w
}

func fileExists(t *testing.T, parts ...string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(parts...))
	return err == nil
}

func TestCmdSetupRunTrusted(t *testing.T) {
	main, worktree := setupLinkedWorktree(t)
	s := &setupStub{setup: setupFixture(main, true)}
	serveService(t, s)

	out, err := run(t, "", "setup-steps", "run")
	if err != nil {
		t.Fatalf("setup-steps run: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(worktree, "ran.txt"))
	if err != nil || string(got) != main {
		t.Errorf("ran.txt = %q, %v, want the repository path %q", got, err, main)
	}
	if !strings.Contains(out, "Setup succeeded") || strings.Contains(out, "Trust this file") {
		t.Errorf("out = %q, want success without a prompt", out)
	}
	if len(s.results) != 1 || s.results[0].Error != nil || s.results[0].GetRepository() != main {
		t.Errorf("results = %v, want one recorded success", s.results)
	}
}

func TestCmdSetupRunFallsBackToTheMainCheckout(t *testing.T) {
	main, worktree := setupLinkedWorktree(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	s := &setupStub{setup: setupFixture(main, true), notFound: wd}
	serveService(t, s)

	if _, err := run(t, "", "setup-steps", "run"); err != nil {
		t.Fatalf("setup-steps run: %v", err)
	}
	if len(s.refs) != 2 || s.refs[1] != main {
		t.Errorf("repositories asked for = %v, want the main checkout second", s.refs)
	}
	if !fileExists(t, worktree, "ran.txt") {
		t.Error("expected the command to run in the worktree")
	}
}

func TestCmdSetupRunUntrustedAsksFirst(t *testing.T) {
	cases := map[string]struct {
		answer, changeTo string
		ran, changed     bool
		consents         int
	}{
		"approved": {answer: "y\n", ran: true, consents: 1},
		"declined": {answer: "n\n"},
		"changed":  {answer: "y\ny\n", changeTo: "two", changed: true, consents: 2},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			onATerminal(t)
			main, worktree := setupLinkedWorktree(t)
			s := &setupStub{setup: setupFixture(main, false), changeTo: c.changeTo}
			serveService(t, s)

			root := newRootCmd()
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetIn(iotest.OneByteReader(strings.NewReader(c.answer)))
			root.SetArgs([]string{"setup-steps", "run"})
			if err := root.Execute(); err != nil {
				t.Fatalf("setup-steps run: %v", err)
			}
			if !strings.Contains(out.String(), "LUMBERJACK_REPOSITORY_PATH") || !strings.Contains(out.String(), "Trust this file") {
				t.Errorf("out = %q, want the command shown before asking", out.String())
			}
			if got := fileExists(t, worktree, "ran.txt"); got != c.ran {
				t.Errorf("original command ran = %v, want %v", got, c.ran)
			}
			if got := fileExists(t, worktree, "changed.txt"); got != c.changed {
				t.Errorf("changed command ran = %v, want %v", got, c.changed)
			}
			if len(s.consents) != c.consents {
				t.Errorf("consents = %v, want %d", s.consents, c.consents)
			}
			if c.consents == 0 && (len(s.results) != 0 || !strings.Contains(out.String(), "Setup was not run.")) {
				t.Errorf("results = %v, out = %q, want nothing recorded", s.results, out.String())
			}
		})
	}
}

func TestCmdSetupRunUntrustedWithoutATerminal(t *testing.T) {
	main, worktree := setupLinkedWorktree(t)
	s := &setupStub{setup: setupFixture(main, false)}
	serveService(t, s)

	_, err := run(t, "y\n", "setup-steps", "run")
	if err == nil || !strings.Contains(err.Error(), "setup-steps trust") {
		t.Errorf("err = %v, want it to say how to trust the file", err)
	}
	if fileExists(t, worktree, "ran.txt") || len(s.consents) != 0 || len(s.results) != 0 {
		t.Error("nothing may be run or stored without a terminal")
	}
}

func TestCmdSetupRunWithNoCommandRecordsSuccess(t *testing.T) {
	main, _ := setupLinkedWorktree(t)
	w := setupFixture(main, true)
	w.Command = ""
	s := &setupStub{setup: w}
	serveService(t, s)

	out, err := run(t, "", "--format", "json", "setup-steps", "run")
	if err != nil {
		t.Fatalf("setup-steps run: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || decoded["message"] != "No setup command applies to this worktree." {
		t.Errorf("out = %q, %v", out, err)
	}
	if len(s.results) != 1 || s.results[0].Error != nil {
		t.Errorf("results = %v, want a recorded success", s.results)
	}
}

func TestCmdSetupRunReportsAndRecordsAFailure(t *testing.T) {
	main, _ := setupLinkedWorktree(t)
	w := setupFixture(main, true)
	w.Command = "exit 3"
	s := &setupStub{setup: w}
	serveService(t, s)

	_, err := run(t, "", "setup-steps", "run")
	if err == nil || !strings.Contains(err.Error(), "local command failed") || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("err = %v, want the failing command named", err)
	}
	if len(s.results) != 1 || !strings.Contains(s.results[0].GetError(), "exit status 3") {
		t.Errorf("results = %v, want the failure recorded", s.results)
	}
}

func TestCmdSetupSurfacesDaemonFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]struct {
		stub setupStub
		verb string
		out  int
		err  int
	}{
		"run lookup":          {stub: setupStub{getErr: boom}, verb: "run", out: 9, err: 9},
		"run consent":         {stub: setupStub{consentErr: boom}, verb: "run", out: 9, err: 9},
		"run record":          {stub: setupStub{recordErr: boom}, verb: "run", out: 9, err: 9},
		"run changed notice":  {stub: setupStub{changeTo: "two"}, verb: "run", out: 9, err: 2},
		"run success message": {verb: "run", out: 0, err: 9},
		"trust lookup":        {stub: setupStub{getErr: boom}, verb: "trust", out: 9, err: 9},
		"trust":               {stub: setupStub{trustErr: boom}, verb: "trust", out: 9, err: 9},
		"trust message":       {verb: "trust", out: 0, err: 9},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			onATerminal(t)
			main, _ := setupLinkedWorktree(t)
			s := &c.stub
			s.setup = setupFixture(main, false)
			serveService(t, s)
			err := runCmd(t, "y\n", &flakyWriter{succeed: c.out}, &flakyWriter{succeed: c.err}, "setup-steps", c.verb)
			if err == nil {
				t.Error("expected the failure to surface")
			}
		})
	}
}

func TestCmdSetupRunSurfacesAFailedRecordWithNoCommand(t *testing.T) {
	main, _ := setupLinkedWorktree(t)
	w := setupFixture(main, true)
	w.Command = ""
	serveService(t, &setupStub{setup: w, recordErr: errors.New("boom")})
	if _, err := run(t, "", "setup-steps", "run"); err == nil {
		t.Error("expected the failed record to surface")
	}
}

func TestCmdSetupTrust(t *testing.T) {
	main, worktree := setupLinkedWorktree(t)
	s := &setupStub{setup: setupFixture(main, false)}
	serveService(t, s)

	out, err := run(t, "", "setup-steps", "trust")
	if err != nil {
		t.Fatalf("setup-steps trust: %v", err)
	}
	if s.lastTrustedChecksum != "one" || !strings.Contains(out, "Trusted the setup in /p/n-x/.lumberjack.yml") {
		t.Errorf("checksum = %q, out = %q", s.lastTrustedChecksum, out)
	}
	if fileExists(t, worktree, "ran.txt") {
		t.Error("trust must not run the command")
	}

	s.setup.Checksum = ""
	if _, err := run(t, "", "setup-steps", "trust"); err == nil || !strings.Contains(err.Error(), ".lumberjack.yml") {
		t.Errorf("err = %v, want the missing config named", err)
	}
}

func TestCmdSetupStepsHasOnlyRunAndTrust(t *testing.T) {
	var names []string
	for _, c := range newSetupCmd().Commands() {
		names = append(names, c.Name())
	}
	if got := strings.Join(names, ","); got != "run,trust" {
		t.Errorf("subcommands = %q, want run and trust", got)
	}
}

func TestCmdWorktreeAddReviewsUntrustedSetup(t *testing.T) {
	cases := map[string]struct {
		answer   string
		terminal bool
		consents int
		warned   bool
	}{
		"approved":    {answer: "y\n", terminal: true, consents: 1},
		"declined":    {answer: "n\n", terminal: true, warned: true},
		"no terminal": {answer: "y\n", warned: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.terminal {
				onATerminal(t)
			}
			s := &setupStub{setup: setupFixture("/p/n", false)}
			serveService(t, s)
			out, err := run(t, c.answer, "worktree", "add", "feature/x", "--repository", "n")
			if err != nil {
				t.Fatalf("worktree add: %v", err)
			}
			if len(s.consents) != c.consents {
				t.Errorf("consents = %v, want %d", s.consents, c.consents)
			}
			if got := strings.Contains(out, "⚠ setup not trusted"); got != c.warned {
				t.Errorf("out = %q, warned = %v, want %v", out, got, c.warned)
			}
		})
	}
}

func TestCmdWorktreeAddFlagsSetupThatDidNotSucceed(t *testing.T) {
	w := setupFixture("/p/n", true)
	w.State, w.Error = lumberjackv1.SetupState_SETUP_STATE_FAILED, "exit status 1"
	serveService(t, &setupStub{setup: w})

	out, err := run(t, "", "worktree", "add", "feature/x", "--repository", "n")
	if err != nil {
		t.Fatalf("a setup failure must not fail the command: %v", err)
	}
	if !strings.Contains(out, "⚠ setup failed: exit status 1") || !strings.Contains(out, "setup-steps run") {
		t.Errorf("out = %q", out)
	}
	out, err = run(t, "", "--format", "json", "worktree", "add", "feature/x", "--repository", "n")
	if err != nil || !strings.Contains(out, "SETUP_STATE_FAILED") || !strings.Contains(out, "exit status 1") {
		t.Errorf("json = %q, %v, want the state and reason", out, err)
	}
}

func TestCmdWorktreeAddSurfacesAFailedReview(t *testing.T) {
	serveService(t, &setupStub{setup: setupFixture("/p/n", false), getErr: errors.New("boom")})
	if _, err := run(t, "", "worktree", "add", "feature/x", "--repository", "n"); err == nil {
		t.Error("expected the listing failure to surface")
	}
}

func TestCmdInitAndStatusNeverPrompt(t *testing.T) {
	onATerminal(t)
	for _, args := range [][]string{{"init", "."}, {"status", "--repository", "n"}} {
		s := &setupStub{setup: setupFixture("/p/n", false)}
		serveService(t, s)
		out, err := run(t, "y\n", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if len(s.consents) != 0 || strings.Contains(out, "Trust this file") {
			t.Errorf("%v prompted: %q", args, out)
		}
	}
}
