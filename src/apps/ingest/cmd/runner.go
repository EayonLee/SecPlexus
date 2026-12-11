package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
)

// runnerExecutable 允许诊断命令指定路径，其余场景使用 PATH 中安装的执行器。
func runnerExecutable(path string) (string, error) {
	if path != "" {
		return filepath.Abs(path)
	}
	path, err := exec.LookPath("ingest-vrl")
	if err != nil {
		return "", fmt.Errorf("install the SecPlexus ingest-vrl executable on PATH (see the Ingest README): %w", err)
	}
	return path, nil
}

func checkRunnerCommand() *cobra.Command {
	var runnerPath string
	var printPath bool
	command := &cobra.Command{Use: "check-runner", Short: "Verify the installed VRL runner", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		path, err := runnerExecutable(runnerPath)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
		defer cancel()
		runner, err := vrl.Open(ctx, path)
		if err != nil {
			return fmt.Errorf("could not verify ingest-vrl; install the runner built for this checkout (see the Ingest README): %w", err)
		}
		runner.Close()
		if printPath {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), path)
		}
		return err
	}}
	command.Flags().StringVar(&runnerPath, "runner", "", "path to the pinned Ingest VRL executable")
	command.Flags().BoolVar(&printPath, "print-path", false, "print the verified executable path")
	return command
}
