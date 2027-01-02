package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/ceilingfish/lumberjack/internal/present"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"github.com/spf13/cobra"
)

func untrusted(branch, checksum string) *lumberjackv1.WorktreeSetup {
	return &lumberjackv1.WorktreeSetup{
		Repository: "n", RepositoryPath: "/p/n", BranchName: branch, DirectoryPath: "/p/n-" + branch,
		State: lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED, SetupKey: "remote",
		Command: "npm ci\nmake " + checksum, Checksum: checksum,
		ConfigPath:  "/p/n-" + branch + "/.lumberjack.yml",
		MainCommand: "npm ci\nmake main", MainConfigPath: "origin/main:.lumberjack.yml",
	}
}

func reviewCmd(answers string) (cmd *cobra.Command, out, errOut *bytes.Buffer) {
	out, errOut = &bytes.Buffer{}, &bytes.Buffer{}
	cmd = cmdWith("", out)
	cmd.SetIn(iotest.OneByteReader(strings.NewReader(answers)))
	cmd.SetErr(errOut)
	return cmd, out, errOut
}

func wantAll(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("out = %q, want it to contain %q", got, want)
		}
	}
}

const succeeded = lumberjackv1.SetupState_SETUP_STATE_SUCCEEDED

func TestReviewSetupsAsksOncePerDistinctFile(t *testing.T) {
	onATerminal(t)
	s := &stub{consentState: succeeded, setups: []*lumberjackv1.WorktreeSetup{
		untrusted("a", "one"), untrusted("b", "two"), untrusted("c", "one"),
	}}
	serve(t, s)
	cmd, _, errOut := reviewCmd("y\ny\n")

	left, err := ReviewSetups(context.Background(), cmd, dial(t), "n", "")
	if err != nil {
		t.Fatalf("ReviewSetups: %v", err)
	}
	if len(left) != 0 {
		t.Errorf("outstanding = %v, want none", left)
	}
	if got := strings.Join(s.consents, ","); got != "one,two" {
		t.Errorf("consents = %q, want one per checksum", got)
	}
	wantAll(t, errOut.String(),
		"/p/n-a/.lumberjack.yml", "/p/n-c/.lumberjack.yml", "origin/main:.lumberjack.yml",
		"  npm ci\n  make one\n", "    npm ci\n  - make main\n  + make one\n",
		"a: setup succeeded", "b: setup succeeded", "c: setup succeeded")
}

func TestReviewSetupsDeclinedStoresNothing(t *testing.T) {
	onATerminal(t)
	s := &stub{consentState: succeeded, setups: []*lumberjackv1.WorktreeSetup{untrusted("a", "one"), untrusted("b", "two")}}
	serve(t, s)
	cmd, _, _ := reviewCmd("n\ny\n")

	left, err := ReviewSetups(context.Background(), cmd, dial(t), "n", "")
	if err != nil {
		t.Fatalf("ReviewSetups: %v", err)
	}
	if len(left) != 1 || left[0].GetBranchName() != "a" {
		t.Errorf("outstanding = %v, want only the declined one", left)
	}
	if got := strings.Join(s.consents, ","); got != "two" {
		t.Errorf("consents = %q, want only the approved file", got)
	}
}

func TestReviewSetupsAsksAgainWhenTheFileChanged(t *testing.T) {
	onATerminal(t)
	s := &stub{consentState: succeeded, changeTo: "two", setups: []*lumberjackv1.WorktreeSetup{untrusted("a", "one")}}
	serve(t, s)
	cmd, _, errOut := reviewCmd("y\ny\n")

	if _, err := ReviewSetups(context.Background(), cmd, dial(t), "n", ""); err != nil {
		t.Fatalf("ReviewSetups: %v", err)
	}
	if got := strings.Join(s.consents, ","); got != "one,two" {
		t.Errorf("consents = %q, want the new checksum confirmed separately", got)
	}
	wantAll(t, errOut.String(), "changed while you were reading it, so nothing was run", "changed command")
}

func TestReviewSetupsWithoutATerminalNeverAsks(t *testing.T) {
	s := &stub{setups: []*lumberjackv1.WorktreeSetup{untrusted("a", "one")}}
	serve(t, s)
	cmd, _, errOut := reviewCmd("y\n")

	left, err := ReviewSetups(context.Background(), cmd, dial(t), "n", "")
	if err != nil || len(left) != 1 {
		t.Errorf("ReviewSetups = %v, %v, want it left outstanding", left, err)
	}
	if len(s.consents) != 0 || errOut.Len() != 0 {
		t.Errorf("consents = %v, out = %q, want neither", s.consents, errOut)
	}
}

func TestReviewSetupsIsScopedToADirectory(t *testing.T) {
	onATerminal(t)
	s := &stub{consentState: succeeded, setups: []*lumberjackv1.WorktreeSetup{untrusted("a", "one"), untrusted("b", "two")}}
	serve(t, s)
	cmd, _, _ := reviewCmd("y\n")

	if _, err := ReviewSetups(context.Background(), cmd, dial(t), "n", "/p/n-b"); err != nil {
		t.Fatalf("ReviewSetups: %v", err)
	}
	if got := strings.Join(s.consents, ","); got != "two" {
		t.Errorf("consents = %q, want only the named worktree's file", got)
	}
}

func TestReviewSetupsReportsAFailedCommand(t *testing.T) {
	onATerminal(t)
	serve(t, &stub{
		consentState: lumberjackv1.SetupState_SETUP_STATE_FAILED,
		setups:       []*lumberjackv1.WorktreeSetup{untrusted("a", "one")},
	})
	cmd, _, errOut := reviewCmd("y\n")

	left, err := ReviewSetups(context.Background(), cmd, dial(t), "n", "")
	if err != nil || len(left) != 1 {
		t.Errorf("ReviewSetups = %v, %v", left, err)
	}
	wantAll(t, errOut.String(), "a: setup failed: exit status 1")
}

func TestReviewSetupsSurfacesFailures(t *testing.T) {
	onATerminal(t)
	boom := errors.New("boom")
	cases := map[string]struct {
		stub   *stub
		writes int
	}{
		"listing":        {stub: &stub{setupsErr: boom}, writes: 9},
		"consent":        {stub: &stub{consentErr: boom}, writes: 9},
		"changed notice": {stub: &stub{changeTo: "two"}, writes: 2},
		"result":         {stub: &stub{consentState: succeeded}, writes: 2},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.stub.setups = []*lumberjackv1.WorktreeSetup{untrusted("a", "one")}
			serve(t, c.stub)
			cmd, _, _ := reviewCmd("y\n")
			cmd.SetErr(&flakyWriter{succeed: c.writes})
			if _, err := ReviewSetups(context.Background(), cmd, dial(t), "n", ""); err == nil {
				t.Error("expected the failure to surface")
			}
		})
	}
}

func TestConfirmSetupThatCannotBeShownIsNotApproved(t *testing.T) {
	cmd, _, _ := reviewCmd("y\n")
	cmd.SetErr(&flakyWriter{})
	if ConfirmSetup(cmd, []*lumberjackv1.WorktreeSetup{untrusted("a", "one")}) {
		t.Error("approved a command that was never displayed")
	}
}

func TestSetupReviewTextCoversEveryKeyInTheFile(t *testing.T) {
	remote, local := untrusted("a", "one"), untrusted("b", "one")
	local.SetupKey, local.Command, local.MainCommand = "local", "cp -n env .env", ""
	remote.OtherCommand = local.GetCommand()

	both := setupReviewText([]*lumberjackv1.WorktreeSetup{remote, local})
	wantAll(t, both, "Command for remote worktrees", "Command for local worktrees",
		"The main branch has no setup command for local worktrees.")
	if strings.Contains(both, "also trusts") {
		t.Errorf("text = %q, want no repeat of a command already shown", both)
	}
	wantAll(t, setupReviewText([]*lumberjackv1.WorktreeSetup{remote}),
		"Trusting this file also trusts its command for other worktrees:\n  cp -n env .env")
}

func TestSetupReviewTextEscapesControlCharacters(t *testing.T) {
	w := untrusted("a\x1b[2K", "one")
	w.Command = "evil\r\x1b[1Aharmless\u202e"
	text := setupReviewText([]*lumberjackv1.WorktreeSetup{w})
	if strings.ContainsAny(text, "\x1b\r\u202e") {
		t.Errorf("text = %q, want control characters escaped", text)
	}
	wantAll(t, text, `evil\r\x1b[1Aharmless\u202e`)
}

func TestSetupWarning(t *testing.T) {
	cases := []struct {
		state  lumberjackv1.SetupState
		reason string
		want   []string
	}{
		{lumberjackv1.SetupState_SETUP_STATE_PENDING, "", []string{"has not run", "setup-steps run"}},
		{lumberjackv1.SetupState_SETUP_STATE_PENDING, "git\nfailed", []string{"has not run: git failed", "setup-steps run"}},
		{lumberjackv1.SetupState_SETUP_STATE_UNTRUSTED, "", []string{"not trusted", "lumberjack sync"}},
		{lumberjackv1.SetupState_SETUP_STATE_FAILED, "exit status 1", []string{"failed: exit status 1", "setup-steps run"}},
	}
	for _, c := range cases {
		wantAll(t, SetupWarning(c.state, c.reason), c.want...)
	}
	for _, state := range []lumberjackv1.SetupState{succeeded, lumberjackv1.SetupState_SETUP_STATE_UNSPECIFIED} {
		if got := SetupWarning(state, ""); got != "" {
			t.Errorf("SetupWarning(%v) = %q, want none", state, got)
		}
	}
}

func TestDiffLines(t *testing.T) {
	if got, want := diffLines("a\nb\nc", "b\nd\nc\ne"), "  - a\n    b\n  + d\n    c\n  + e\n"; got != want {
		t.Errorf("diff = %q, want %q", got, want)
	}
	big := strings.Repeat("x\n", 1100)
	got := diffLines(big, big+"y")
	if strings.Count(got, "  - ") != 1101 || !strings.Contains(got, "  + y\n") {
		t.Error("an oversized diff must still show every line of both sides")
	}
}

func TestRunSyncFlagsOutstandingSetup(t *testing.T) {
	setups := []*lumberjackv1.WorktreeSetup{untrusted("a", "one"), {Repository: "other", BranchName: "z"}}
	for _, format := range []present.Format{present.Color, present.Structured} {
		serve(t, &stub{syncEvents: syncEvents(), setups: setups})
		cmd, out, _ := reviewCmd("")
		if err := RunSync(context.Background(), cmd, dial(t), "n", format); err != nil {
			t.Fatalf("RunSync: %v", err)
		}
		wantAll(t, out.String(), "setup not trusted", "lumberjack sync")
		if strings.Contains(out.String(), "other") {
			t.Errorf("out = %q, want nothing for a setup that needs no action", out)
		}
	}

	serve(t, &stub{syncEvents: syncEvents(), setups: setups})
	cmd, out, _ := reviewCmd("")
	if err := RunSync(context.Background(), cmd, dial(t), "n", present.JSON); err != nil {
		t.Fatalf("RunSync json: %v", err)
	}
	var got []struct {
		Setups []struct {
			BranchName string `json:"branchName"`
			State      string `json:"state"`
		} `json:"outstandingSetups"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json = %q: %v", out, err)
	}
	if len(got) != 1 || len(got[0].Setups) != 1 || got[0].Setups[0].BranchName != "a" ||
		got[0].Setups[0].State != "SETUP_STATE_UNTRUSTED" {
		t.Errorf("json = %+v, want only this repository's setup", got)
	}
}

func TestRunSyncSurfacesSetupFailures(t *testing.T) {
	serve(t, &stub{setupsErr: errors.New("boom")})
	if err := RunSync(context.Background(), cmdWith("", io.Discard), dial(t), "n", present.Structured); err == nil {
		t.Error("expected the listing failure to surface")
	}
	serve(t, &stub{setups: []*lumberjackv1.WorktreeSetup{untrusted("a", "one")}})
	err := RunSync(context.Background(), cmdWith("", &flakyWriter{}), dial(t), "n", present.Structured)
	if !errors.Is(err, errWrite) {
		t.Errorf("err = %v, want the failed warning write", err)
	}
}
