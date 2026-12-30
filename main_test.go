package main

import (
	"os"
	"testing"
)

func TestMainExitCode(t *testing.T) {
	origArgs, origExit := os.Args, exit
	t.Cleanup(func() { os.Args, exit = origArgs, origExit })
	code := -1
	exit = func(c int) { code = c }

	os.Args = []string{"dongxi", "--help"}
	if main(); code != 0 {
		t.Errorf("--help exited with %d", code)
	}
	os.Args = []string{"dongxi", "no-such-command"}
	if main(); code != 1 {
		t.Errorf("an unknown command exited with %d", code)
	}
}
