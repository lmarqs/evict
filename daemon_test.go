package main

import "testing"

func TestDaemonRejectsUnexpectedArgument(t *testing.T) {
	if code := cmdDaemon([]string{"--config", "/dev/null", "bogus"}); code != 2 {
		t.Fatalf("expected exit 2 for unexpected daemon subcommand after flag, got %d", code)
	}
}
