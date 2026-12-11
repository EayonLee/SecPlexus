package main

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
)

func kafkaCommand(name string, filename *string) *cobra.Command {
	var store bool
	cmd := &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(c *cobra.Command, _ []string) error {
		cfg, err := config.Load(*filename)
		if err != nil {
			return err
		}
		if len(cfg.Kafka.Brokers) == 0 || cfg.Kafka.Namespace == "" || cfg.Kafka.RetentionDays < 1 || cfg.Kafka.RetentionDays > 3650 {
			return errors.New("invalid Kafka configuration")
		}
		opts, err := kafka.Options(cfg.Kafka.Security)
		if err != nil {
			return err
		}
		cl, err := kgo.NewClient(append(opts, kgo.SeedBrokers(cfg.Kafka.Brokers...))...)
		if err != nil {
			return err
		}
		defer cl.Close()
		topics, err := kafka.PlatformTopics(cfg.Kafka.Namespace)
		if err != nil {
			return err
		}
		admin := kafka.EventTopics{Topics: topics, RetentionDays: cfg.Kafka.RetentionDays}
		if name == "init-event-topics" {
			return admin.Create(c.Context(), cl)
		}
		return admin.Check(c.Context(), cl, store)
	}}
	if name == "check-kafka" {
		cmd.Flags().BoolVar(&store, "store", false, "verify archive consumer groups")
	}
	return cmd
}
