package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if file, err := Load(dir); file != nil || err != nil {
		t.Fatalf("Load = %v, %v, want nothing for an absent file", file, err)
	}
	body := []byte("setup: make\n")
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if file.Path != path || file.Checksum != Fingerprint(body) || file.Config.Local != "make" {
		t.Errorf("file = %+v", file)
	}
}

func TestLoadNamesAnInvalidFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, []byte("steps: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), path) {
		t.Errorf("err = %v, want ErrInvalid naming %s", err, path)
	}
}

func TestLoadRejectsASymlinkToADevice(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("/dev/zero", filepath.Join(dir, ConfigFileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestLoadReportsAnUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, []byte("setup: a\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want a read failure", err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := Load(dir); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want a stat failure", err)
	}
}
