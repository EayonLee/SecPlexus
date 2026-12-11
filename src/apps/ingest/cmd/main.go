// Command ingest 分发 Ingest 的运维命令和规则诊断。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	root := &cobra.Command{Use: "ingest", SilenceUsage: true, SilenceErrors: true}
	var filename string
	root.PersistentFlags().StringVar(&filename, "config", "", "Ingest YAML configuration file")
	root.AddCommand(archiveCommands(&filename)...)
	root.AddCommand(serveCommand(&filename), kafkaCommand("check-kafka", &filename), kafkaCommand("init-event-topics", &filename), checkRuleCommand(), checkRunnerCommand(), checkConfigCommand(&filename),
		databaseCommand("migrate", &filename), databaseCommand("check-database", &filename))
	err := root.ExecuteContext(ctx)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
