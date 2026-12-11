//go:build integration && ingest_vrl_runner

package parsingrule

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

func TestSkyeyeEventsMatchReferenceOutput(t *testing.T) {
	path := os.Getenv("SPX_TEST_VRL_RUNNER")
	if path == "" {
		t.Fatal("SPX_TEST_VRL_RUNNER must point to the built Ingest VRL runner")
	}
	client, err := vrl.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	rules, err := BuiltinRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 2 {
		t.Fatalf("built-in rules = %d", len(rules))
	}
	cases := map[string]string{"kafka": "kafka-json", "syslog": "syslog-kv"}
	for _, rule := range rules {
		t.Run(rule.Protocol, func(t *testing.T) {
			compiled, err := Compile(t.Context(), client, catalog, rule.Definition, 65536)
			if err != nil {
				t.Fatal(err)
			}
			base := filepath.Join("..", "..", "..", "schema", "parsing_rules", "testdata", "skyeye", cases[rule.Protocol])
			entries, err := filepath.Glob(filepath.Join(base, "*.input.log"))
			if err != nil || len(entries) < 13 {
				t.Fatalf("reference fixtures = %d, %v", len(entries), err)
			}
			for _, entry := range entries {
				t.Run(filepath.Base(entry), func(t *testing.T) {
					testSample(t, t.Context(), compiled, entry)
				})
			}
		})
	}
}

func testSample(t *testing.T, ctx context.Context, compiled *Rule, entry string) {
	t.Helper()
	sample, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(strings.TrimSuffix(entry, ".input.log") + ".expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected struct {
		Fields map[string]any `json:"fields"`
		Absent []string       `json:"absent"`
	}
	if err := json.Unmarshal(fixture, &expected); err != nil {
		t.Fatal(err)
	}
	const receivedAt = int64(1_787_000_000_000)
	output, err := compiled.Parse(ctx, vrl.Record{Message: sample, ReceivedAtMS: receivedAt})
	if err != nil || output.Code != "" || len(output.Candidates) != 1 || output.Candidates[0].Issue != nil {
		t.Fatalf("parse result = %+v, %v", output, err)
	}
	doc, issue := compiled.Normalize(output.Candidates[0].Fields, event.Context{
		InputID: "f4cfe036-5200-4d01-9927-16cb43cc9446",
		Vendor:  "奇安信", Product: "天眼流量传感器", ReceivedAtMS: receivedAt,
	})
	if issue != nil {
		t.Fatal(issue)
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var comparable map[string]any
	if err := json.Unmarshal(encoded, &comparable); err != nil {
		t.Fatal(err)
	}
	for key, want := range expected.Fields {
		if got, exists := event.ValueAt(comparable, key); !exists || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	for _, key := range expected.Absent {
		if got, exists := event.ValueAt(comparable, key); exists {
			t.Errorf("%s = %v, want absent", key, got)
		}
	}
	if timestamp, _ := event.Integer(doc["time"]); timestamp != receivedAt {
		t.Errorf("time = %v, want %d", doc["time"], receivedAt)
	}
}
