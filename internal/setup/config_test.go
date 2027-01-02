package setup

import (
	"errors"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := map[string]struct {
		in            string
		local, remote string
	}{
		"empty file":        {"", "", ""},
		"no setup key":      {"other: 1\n", "", ""},
		"string":            {"setup: make\n", "make", "make"},
		"block string":      {"setup: |\n  one\n  two\n", "one\ntwo", "one\ntwo"},
		"local and remote":  {"setup:\n  local: |\n    a\n  remote: b\n", "a", "b"},
		"only local":        {"setup:\n  local: a\n", "a", ""},
		"only remote":       {"setup:\n  remote: b\n", "", "b"},
		"anchored commands": {"setup:\n  local: &c make\n  remote: *c\n", "make", "make"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, err := Parse([]byte(c.in))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if cfg.Command(Local) != c.local || cfg.Command(Remote) != c.remote {
				t.Errorf("local = %q, remote = %q, want %q and %q", cfg.Command(Local), cfg.Command(Remote), c.local, c.remote)
			}
		})
	}
}

func TestParseRejectsInvalidSetup(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"malformed":        {"setup: [", "yaml"},
		"not a mapping":    {"- setup\n", "yaml"},
		"list":             {"setup: [a]\n", "`setup` must be"},
		"number":           {"setup: 3\n", "`setup` must be"},
		"null":             {"setup:\n", "`setup` must be"},
		"empty":            {"setup: ''\n", "must not be empty"},
		"blank":            {"setup: |\n  \n", "must not be empty"},
		"empty local":      {"setup:\n  local: ' '\n", "`setup.local` must not be empty"},
		"null remote":      {"setup:\n  remote:\n", "`setup.remote` must be a command"},
		"list local":       {"setup:\n  local: [a]\n", "`setup.local` must be a command"},
		"unknown key":      {"setup:\n  mine: a\n", "unknown key `setup.mine`"},
		"non-string key":   {"setup:\n  ? [a]\n  : b\n", "yaml"},
		"duplicate key":    {"setup:\n  local: a\n  local: b\n", "already defined"},
		"replaced steps":   {"steps: []\n", "setup: |"},
		"steps with setup": {"steps: []\nsetup: a\n", "no longer supported"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(c.in))
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want ErrInvalid containing %q", err, c.want)
			}
		})
	}
}

func TestKindOther(t *testing.T) {
	if Local.Other() != Remote || Remote.Other() != Local {
		t.Error("Other must swap local and remote")
	}
}

func TestFingerprintCoversTheWholeFile(t *testing.T) {
	a, b := Fingerprint([]byte("setup: a\n")), Fingerprint([]byte("setup: a # note\n"))
	if a == b || a != Fingerprint([]byte("setup: a\n")) {
		t.Errorf("fingerprints = %q and %q, want stable and distinct", a, b)
	}
}
