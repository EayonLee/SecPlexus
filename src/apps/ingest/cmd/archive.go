package main

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/bootstrap"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/packages/go/configuration"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

func archiveCommands(filename *string) []*cobra.Command {
	ddl := &cobra.Command{Use: "event-ddl", Short: "Print the Event table DDL", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		s, err := eventstore.RenderDDL()
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(cmd.OutOrStdout(), s)
		return err
	}}
	cmds := []*cobra.Command{ddl}
	for _, name := range []string{"migrate-event-store", "check-event-store", "check-store-config", "store-events"} {
		cmds = append(cmds, &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) (err error) {
			cfg, err := config.Load(*filename)
			if err != nil {
				return err
			}
			if err := configuration.Validate(cfg.ClickHouse); err != nil {
				return err
			}
			s, err := eventstore.Open(cfg.ClickHouse)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.Close()) }()
			ctx := cmd.Context()
			switch name {
			case "migrate-event-store":
				return s.Migrate(ctx)
			case "check-event-store":
				if err := s.CheckWriter(ctx, false); err != nil {
					return err
				}
				return s.CheckWriter(ctx, true)
			}
			if err = configuration.Validate(cfg.Events); err != nil {
				return err
			}
			if err = configuration.Validate(cfg.Kafka); err != nil {
				return err
			}
			if _, err = kafka.Options(cfg.Kafka.Security); err != nil {
				return err
			}
			if name == "check-store-config" {
				return nil
			}
			log := cfg.Logging
			if log.File != "" {
				log.File = strings.TrimSuffix(log.File, filepath.Ext(log.File)) + ".store.log"
			}
			logger, closeLog, err := logging.Open(log, "ingest")
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, closeLog()) }()
			slog.SetDefault(logger)
			return bootstrap.StoreEvents(ctx, cfg, s)
		}})
	}
	return cmds
}
