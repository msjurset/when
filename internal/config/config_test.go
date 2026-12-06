package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultAndWriteLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "when", "config.toml")
	if _, err := WriteDefault(p, false); err != nil {
		t.Fatalf("WriteDefault failed: %v", err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.Since.Brew || !cfg.Since.Downloads || !cfg.Since.History || cfg.Since.Desktop || cfg.Since.Dotfiles {
		t.Errorf("unexpected default toggles: %+v", cfg.Since)
	}
}

func TestCustomTOMLAndOnlyFilter(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	content := `
max_per_source = 25
[since]
brew = false
dotfiles = true
wake = true
`
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.MaxPerSrc != 25 || cfg.Since.Brew || !cfg.Since.Dotfiles || !cfg.Since.Wake {
		t.Errorf("unexpected parsed config: %+v", cfg)
	}

	only, err := ApplyOnlyFilter("brew,dotfiles,crashes,mac_updates,local_bin")
	if err != nil {
		t.Fatalf("ApplyOnlyFilter failed: %v", err)
	}
	if !only.Brew || !only.Dotfiles || !only.Crashes || !only.MacUpdates || !only.LocalBin || only.Git || only.Downloads {
		t.Errorf("unexpected ApplyOnlyFilter result: %+v", only)
	}
	if _, err := ApplyOnlyFilter("not_a_source"); err == nil {
		t.Error("expected error for unknown source")
	}
}
