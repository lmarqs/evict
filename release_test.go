package main

import (
	"os"
	"strings"
	"testing"
)

// Homebrew deprecated `install:` blocks and `system_command` in a cask's postflight for `install_steps:` with `run`.
func TestReleaseCaskUsesInstallSteps(t *testing.T) {
	data, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "install_steps:") {
		t.Errorf("expected .goreleaser.yaml to use install_steps:")
	}
	if strings.Contains(content, "system_command") {
		t.Errorf("deprecated system_command found in .goreleaser.yaml")
	}
}
