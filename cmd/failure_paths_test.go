package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ceilingfish/lumberjack/internal/setup"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
)

type refusingTrustStub struct {
	stubService
}

func (*refusingTrustStub) TrustSetupSteps(context.Context, *lumberjackv1.TrustSetupStepsRequest) (*lumberjackv1.TrustSetupStepsResponse, error) {
	return nil, errors.New("trust refused")
}

func TestCmdRejectsAnUnknownFormat(t *testing.T) {
	for _, args := range [][]string{
		{"set-repository", "fork/other", "--repository", "n"},
		{"setup-steps", "trust"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stub := &stubService{}
			serveService(t, stub)
			_, err := run(t, "", append(args, "--format", "bogus")...)
			if err == nil || !strings.Contains(err.Error(), "bogus") {
				t.Errorf("err = %v, want the unknown format named", err)
			}
			if stub.lastSetRepo != nil || stub.lastTrustedChecksum != "" {
				t.Error("daemon called despite an unknown format")
			}
		})
	}
}

func TestCmdSetupTrustRejectsAMalformedConfig(t *testing.T) {
	stub := &stubService{}
	serveService(t, stub)
	setupLinkedWorktree(t, "steps: [")

	_, err := run(t, "", "setup-steps", "trust")
	if err == nil || !strings.Contains(err.Error(), setup.ConfigFileName) {
		t.Errorf("err = %v, want the malformed config named", err)
	}
	if stub.lastTrustedChecksum != "" {
		t.Errorf("trusted checksum = %q, want nothing trusted", stub.lastTrustedChecksum)
	}
}

func TestCmdSetupTrustSurfacesADaemonRefusal(t *testing.T) {
	serveService(t, &refusingTrustStub{})
	setupLinkedWorktree(t, trustedConfig)

	out, err := run(t, "", "setup-steps", "trust")
	if err == nil || !strings.Contains(err.Error(), "trust refused") {
		t.Errorf("err = %v, want the daemon's refusal", err)
	}
	if strings.Contains(out, "Trusted the setup steps") {
		t.Errorf("out = %q, want no success message", out)
	}
}
