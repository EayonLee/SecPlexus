package pipeline

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
)

func TestPanicEscalatesWithinDegradedWindow(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(old)
	var d parseDiagnostics
	s := input.Entry{ID: "src", ParsingRuleID: "rule", ParsingRuleVersion: 1}
	d.observe(t.Context(), s, Outcome{Status: StatusError, Stage: StageDecode, Reason: ReasonFormatMismatch})
	for range 2 {
		d.observe(t.Context(), s, Outcome{Status: StatusError, Stage: StageMap, Reason: ReasonEnginePanic})
	}
	d.observe(t.Context(), s, Outcome{Status: StatusOK})
	d.report(t.Context())
	if strings.Count(out.String(), `"level":"ERROR"`) != 1 || !strings.Contains(out.String(), `"engine_panic":2`) {
		t.Fatal(out.String())
	}
}
