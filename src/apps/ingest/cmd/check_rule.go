package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

func checkRuleCommand() *cobra.Command {
	var builtinID, filename, runnerPath string
	var receivedAt int64
	var sampleBytes int
	command := &cobra.Command{
		Use: "check-rule [sample ...]", Short: "Verify parsing samples against the OCSF catalog",
		Args: cobra.RangeArgs(1, 50),
		RunE: func(command *cobra.Command, paths []string) error {
			if sampleBytes < 1 || sampleBytes > 4*1024*1024 {
				return errors.New("sample bytes must be within the supported preview limit")
			}
			definition, err := ruleDefinition(builtinID, filename)
			if err != nil {
				return err
			}
			runnerPath, err = runnerExecutable(runnerPath)
			if err != nil {
				return err
			}
			catalog, err := event.LoadCatalog()
			if err != nil {
				return err
			}
			ctx := command.Context()
			runner, err := vrl.Open(ctx, runnerPath)
			if err != nil {
				return err
			}
			defer runner.Close()
			rule, err := parsingrule.Compile(ctx, runner, catalog, definition, sampleBytes)
			if err != nil {
				return err
			}

			verified := true
			eventCount := 0
			results := make([]parsingrule.SamplePreview, 0, len(paths))
			for index, path := range paths {
				sample, err := readBounded(path, int64(sampleBytes))
				if err != nil {
					return err
				}
				result, err := rule.Preview(ctx, sample, event.Context{
					InputID: "preview", Vendor: "SecPlexus", Product: "Ingest preview", ReceivedAtMS: receivedAt,
				}, index, false)
				if err != nil {
					return err
				}
				verified = verified && len(result.Diagnostics) == 0
				eventCount += len(result.Events)
				results = append(results, result)
			}
			encoder := json.NewEncoder(command.OutOrStdout())
			encoder.SetEscapeHTML(false)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(results); err != nil {
				return err
			}
			if !verified || eventCount == 0 {
				return errors.New("sample verification did not produce a valid event for every sample")
			}
			return nil
		},
	}
	command.Flags().StringVar(&builtinID, "builtin", "", "built-in rule ID")
	command.Flags().StringVar(&filename, "definition", "", "rule definition JSON file")
	command.Flags().StringVar(&runnerPath, "runner", "", "path to the pinned Ingest VRL executable")
	command.Flags().Int64Var(&receivedAt, "received-at-ms", 0, "UTC receive time in Unix milliseconds")
	command.Flags().IntVar(&sampleBytes, "sample-bytes", 65536, "maximum bytes per sample")
	command.MarkFlagsOneRequired("builtin", "definition")
	command.MarkFlagsMutuallyExclusive("builtin", "definition")
	_ = command.MarkFlagRequired("received-at-ms")
	return command
}

func ruleDefinition(id, path string) (parsingrule.Definition, error) {
	if path != "" {
		var definition parsingrule.Definition
		data, err := readBounded(path, 1024*1024)
		if err != nil {
			return definition, err
		}
		if len(data) > 1024*1024 {
			return definition, errors.New("rule definition exceeds the byte limit")
		}
		definition, err = parsingrule.DecodeDefinition(data)
		if err != nil {
			return definition, fmt.Errorf("read rule definition: %w", err)
		}
		return definition, nil
	}
	builtins, err := parsingrule.BuiltinRules()
	if err != nil {
		return parsingrule.Definition{}, err
	}
	for _, rule := range builtins {
		if rule.ID == id {
			return rule.Definition, nil
		}
	}
	return parsingrule.Definition{}, errors.New("built-in rule not found")
}

func readBounded(path string, max int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, max+1))
}
