package main

// Focused CLI tests asserting `meept branch fork` was removed while the
// retained branch family (list/summary/navigate/tree) stays intact
// (leaf 02-fork-surfaces/01).

import (
	"strings"
	"testing"
)

func TestBranchForkRemovedSubcommand(t *testing.T) {
	root := newBranchCmd()
	for _, c := range root.Commands() {
		if c.Name() == "fork" {
			t.Fatalf("`branch fork` subcommand still registered")
		}
	}
}

func TestBranchForkRemovedRetainedCommandsStay(t *testing.T) {
	root := newBranchCmd()
	have := map[string]bool{}
	for _, c := range root.Commands() {
		have[c.Name()] = true
	}
	for _, want := range []string{"list", "summary", "navigate", "tree"} {
		if !have[want] {
			t.Errorf("`branch %s` subcommand missing", want)
		}
	}
}

func TestBranchForkRemovedHelpText(t *testing.T) {
	root := newBranchCmd()
	if strings.Contains(root.Long, "meept branch fork") {
		t.Errorf("branch help still references `meept branch fork`")
	}
	if !strings.Contains(root.Long, "meept session fork") {
		t.Errorf("branch help does not point at `meept session fork`")
	}
}
