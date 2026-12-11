package main

import (
	"errors"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/bootstrap"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

func serveCommand(filename *string) *cobra.Command {
	var runner string
	cmd := &cobra.Command{Use: "serve", Short: "Serve device events and management APIs", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) (outcome error) {
		cfg, err := config.Load(*filename)
		if err != nil {
			return err
		}
		path, err := runnerExecutable(runner)
		if err != nil {
			return err
		}
		logger, closeLogger, err := logging.Open(cfg.Logging, "ingest")
		if err != nil {
			return err
		}
		defer func() { outcome = errors.Join(outcome, closeLogger()) }()
		slog.SetDefault(logger)
		return bootstrap.Serve(cmd.Context(), cfg, path)
	}}
	cmd.Flags().StringVar(&runner, "runner", "", "path to the pinned Ingest VRL executable")
	return cmd
}
