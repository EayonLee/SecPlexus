package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRunnerExecutable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := runnerExecutable(""); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing installed runner: %v", err)
	}

	name := "ingest-vrl"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := runnerExecutable(""); err != nil || got != path {
		t.Fatalf("installed runner: got %q, %v; want %q", got, err, path)
	}
}
