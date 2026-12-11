package main

import (
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

func databaseCommand(name string, filename *string) *cobra.Command {
	return &cobra.Command{
		Use: name, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) (err error) {
			settings, err := config.Load(*filename)
			if err != nil {
				return err
			}
			if err := settings.PostgreSQL.Validate(); err != nil {
				return err
			}
			logger, closeLogger, err := logging.Open(settings.Logging, "ingest")
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, closeLogger()) }()
			slog.SetDefault(logger)
			ctx := command.Context()
			store, err := repository.Open(ctx, settings.PostgreSQL.DSN())
			if err != nil {
				return err
			}
			defer store.Close()
			if name == "check-database" {
				return store.CheckMigrationBase(ctx)
			}
			rules, err := builtinRules()
			if err != nil {
				return err
			}
			return store.Migrate(ctx, rules)
		},
	}
}

func builtinRules() ([]repository.BuiltinRule, error) {
	assets, err := parsingrule.BuiltinRules()
	if err != nil {
		return nil, err
	}
	rules := make([]repository.BuiltinRule, 0, len(assets))
	for _, asset := range assets {
		id, err := uuid.Parse(asset.ID)
		if err != nil {
			return nil, errors.New("invalid built-in rule identifier")
		}
		definition, err := json.Marshal(asset.Definition)
		if err != nil {
			return nil, err
		}
		samples, err := json.Marshal(asset.Samples)
		if err != nil {
			return nil, err
		}
		rules = append(rules, repository.BuiltinRule{
			RuleWrite: repository.RuleWrite{
				ID: id, Name: asset.Name, VendorName: asset.VendorName, ProductName: asset.ProductName,
				Description: &asset.Description, Definition: definition, Samples: samples,
			},
			Protocol: &asset.Protocol,
		})
	}
	return rules, nil
}

func checkConfigCommand(filename *string) *cobra.Command {
	var printEndpoints bool
	command := &cobra.Command{Use: "check-config", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		settings, err := config.Load(*filename)
		if err != nil {
			return err
		}
		if err := settings.ValidateReceive(); err != nil {
			return err
		}
		if printEndpoints {
			return json.NewEncoder(command.OutOrStdout()).Encode(map[string]string{
				"public_addr": settings.App.Address(), "scheme": "http",
			})
		}
		return nil
	}}
	command.Flags().BoolVar(&printEndpoints, "print-endpoints", false, "print listen address without connecting dependencies")
	return command
}
