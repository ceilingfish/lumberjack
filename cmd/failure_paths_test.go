package cmd

import (
	"strings"
	"testing"
)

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
