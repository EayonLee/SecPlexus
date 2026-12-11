//go:build integration && ingest_vrl_runner

package parsingrule

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

func TestDraftPreviewReportsUncoveredClassesInMappingOrder(t *testing.T) {
	client, err := vrl.Open(t.Context(), os.Getenv("SPX_TEST_VRL_RUNNER"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var definition Definition
	if err := json.Unmarshal([]byte(`{
	  "parser":{"type":"vrl","source":". = {\"class_uid\": 4002, \"fields\": {\"path\": \"/portal\"}}"},
	  "event_contract_version":"v1",
	  "output_mappings":[{"class_uid":4003,"fields":[]},{"class_uid":4002,"fields":[
	    {"target_path":"activity_id","default":{"type":"integer","value":"6"}},
	    {"target_path":"severity_id","default":{"type":"integer","value":"0"}},
	    {"target_path":"time","default":{"type":"received_at"}},
	    {"target_path":"http_request.url.path","source_path":"/path"}
	  ]},{"class_uid":4001,"fields":[]}]
	}`), &definition); err != nil {
		t.Fatal(err)
	}
	service := NewPreviews(client, catalog, 1024, 1)
	got, err := service.Evaluate(t.Context(), Draft{
		Definition: definition, Samples: []string{"example"}, Name: "Gateway", Vendor: "Example", Product: "Gateway",
	})
	if err != nil || !got.Verified || !slices.Equal(got.UncoveredClassUIDs, []int64{4003, 4001}) {
		t.Fatalf("draft preview = %+v, %v", got, err)
	}
}
