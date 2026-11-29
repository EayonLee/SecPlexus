package pipeline_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule/normalizer"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/pipeline"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/schema/events"
)

// TestPublishedContractCorpus 将实际管道产物交给独立的上游 OCSF 校验。
func TestPublishedContractCorpus(t *testing.T) {
	cases := map[int]map[string]any{
		0:    nil,
		1001: {"activity_id": 1, "device.type_id": 1, "device.hostname": "host", "actor.user.name": "user", "file.name": "test", "file.type_id": 1},
		1007: {"activity_id": 1, "device.type_id": 1, "device.hostname": "host", "actor.user.name": "user", "process.pid": 42, "process.file.name": "test", "process.file.type_id": 1},
		2002: {"activity_id": 1, "finding_info.uid": "vulnerability-1", "vulnerabilities": []any{map[string]any{"cve": map[string]any{"uid": "CVE-2026-1234"}}}},
		2004: {"activity_id": 1, "finding_info.uid": "detection-1"},
		3001: {"activity_id": 1, "user.name": "user"},
		3002: {"activity_id": 1, "user.name": "user", "dst_endpoint.ip": "192.0.2.1"},
		3007: {"activity_id": 1, "user.name": "user"},
		4001: {"activity_id": 6, "connection_info.direction_id": 0, "src_endpoint.ip": "192.0.2.1"},
		4002: {"activity_id": 3, "http_response.code": 200, "http_request.url.path": "/"},
		4003: {"activity_id": 1, "query.hostname": "example.test", "dst_endpoint.ip": "192.0.2.1"},
		6003: {"activity_id": 1, "api.operation": "List", "actor.user.name": "user", "src_endpoint.ip": "192.0.2.1", "cloud.provider": "Example"},
	}
	// 使用同一批最低配置产生第二份带调查上下文的事件，交给独立上游校验。
	observations := map[int]map[string]any{
		1001: {
			"device.ip": "192.0.2.3", "actor.process.uid": "agent-process", "file.path": "/opt/example",
			"file.hashes": []any{map[string]any{"algorithm_id": 3, "value": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}},
		},
		1007: {"process.uid": "child-42", "process.parent_process.uid": "parent-7", "process.parent_process.pid": 7},
		2002: {
			"finding_info.title": "Dependency finding", "resources": []any{map[string]any{"uid": "asset-1"}},
			"vulnerabilities": []any{
				map[string]any{"advisory": map[string]any{"uid": "VENDOR-123"}, "affected_packages": []any{
					map[string]any{"name": "example", "version": "1.0"}, map[string]any{"name": "example-client", "version": "2.0"},
				}},
				map[string]any{"cwe": map[string]any{"uid": "CWE-79"}},
			},
		},
		2004: {"confidence_id": 1, "is_alert": false, "resources": []any{map[string]any{"uid": "asset-2"}}},
		3001: {"actor.user.name": "operator"},
		3002: {"service.uid": "identity-provider", "user.account.uid": "acct-1", "session.uid": "session-1", "is_mfa": false},
		3007: {"updated_user.uid": "acct-2", "privileges": []string{"read"}},
		4001: {"traffic.bytes_in": 0, "traffic.bytes_out": 99, "connection_info.uid": "flow-1"},
		4002: {"http_request.http_method": "GET", "http_request.body_length": 0, "http_response.body_length": 42},
		4003: {"answers": []any{map[string]any{"rdata": "alias.example.test", "type": "CNAME", "ttl": 0}, map[string]any{"rdata": "192.0.2.8", "type": "A", "ttl": 30}}},
		6003: {"actor.app_uid": "service-1", "api.request.uid": "request-1", "cloud.account.uid": "account-1", "cloud.region": "region-1", "resources": []any{map[string]any{"uid": "resource-1"}}},
	}
	catalog, err := events.Load()
	if err != nil {
		t.Fatal(err)
	}
	line := pipeline.New(pipeline.Options{}, &nullPublisher{})
	observed := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	corpus := make([]json.RawMessage, 0, len(cases))
	for _, class := range catalog.Classes() {
		fields, ok := cases[class.UID]
		if !ok {
			t.Fatalf("no corpus fixture for class %d", class.UID)
		}
		variants := []map[string]any{fields}
		if class.UID != 0 {
			details, ok := observations[class.UID]
			if !ok {
				t.Fatalf("no investigation fixture for class %d", class.UID)
			}
			rich := maps.Clone(fields)
			rich["metadata.original_event_uid"] = "vendor-record-123"
			maps.Copy(rich, details)
			variants = append(variants, rich)
		}
		for index, fields := range variants {
			source := input.Entry{ID: "a506dd06-f370-4400-8945-39cf658cc9ee", Name: "Fixture", Vendor: "Example", Product: "Fixture", Protocol: input.ProtocolHTTP}
			if class.UID != 0 {
				definition, err := json.Marshal(map[string]any{
					"contract_version": events.CurrentVersion, "parse": map[string]string{"mode": "json"},
					"branches": []map[string]any{{"id": "fixture", "name": "Fixture", "class_uid": class.UID, "constants": fields}},
				})
				if err != nil {
					t.Fatal(err)
				}
				source.ParsingRule, err = normalizer.CompileDefinition(definition)
				if err != nil {
					t.Fatalf("class %d could not compile: %v", class.UID, err)
				}
			}
			eventID := fmt.Sprintf("d228c5d2-1e97-4848-8840-%010d%02d", class.UID, index)
			event := line.Parse(source, []byte(`{"fixture":true}`), observed, eventID)
			var payload struct {
				ClassUID int `json:"class_uid"`
			}
			if err := json.Unmarshal(event.Body, &payload); err != nil || payload.ClassUID != class.UID {
				t.Fatalf("class %d produced class %d, outcome %v issues %v: %v", class.UID, payload.ClassUID, event.Outcome, event.Issues, err)
			}
			if index > 0 && len(event.Issues) != 0 {
				t.Fatalf("class %d lost investigation data: %v", class.UID, event.Issues)
			}
			corpus = append(corpus, event.Body)
		}
	}
	if file := os.Getenv("SPX_TEST_OCSF_CORPUS"); file != "" {
		body, err := json.Marshal(corpus)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
