package router_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/router"
)

func TestExtractParsingRuleWithoutClassification(t *testing.T) {
	client := fakeIAM(t, http.StatusOK)
	server := httptest.NewServer(router.Handler(&handler.Server{}, router.Deps{ParsingRules: &handler.ParsingRules{Store: &fakeStore{}}, IAM: client}))
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/ingest/parsing-rules/extract", strings.NewReader(`{
		"parse":{"mode":"json"},"processors":[{"operation":"trim","source":"value","target":"trimmed"}],
		"samples":["{\"value\":\" test \",\"password\":1234,\"count\":42,\"active\":false,\"items\":[1],\"detail\":{\"key\":\"private\"},\"empty\":null}","invalid"]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", "csrf-token")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d", response.StatusCode)
	}
	var body struct {
		Data struct {
			Previews []struct {
				Fields map[string]any
				Reason string
				Types  map[string]string `json:"field_types"`
			}
		}
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Previews) != 2 || body.Data.Previews[0].Fields["trimmed"] != "test" ||
		body.Data.Previews[0].Fields["password"] == float64(1234) || body.Data.Previews[1].Reason != "format_mismatch" {
		t.Fatalf("unexpected extraction: %+v", body.Data)
	}
	preview := body.Data.Previews[0]
	for field, want := range map[string]string{"value": "string", "trimmed": "string", "count": "number", "active": "boolean", "items": "array", "detail.key": "string", "empty": "null"} {
		if preview.Types[field] != want {
			t.Fatalf("type of %s = %q, want %q", field, preview.Types[field], want)
		}
	}
	if _, shown := preview.Types["password"]; shown || preview.Fields["items"] != "[REDACTED]" {
		t.Fatal("preview exposed hidden values or a sensitive field type")
	}
}
