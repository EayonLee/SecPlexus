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

func TestRuleWritesValidateTheSubmittedSamples(t *testing.T) {
	client := fakeIAM(t, http.StatusOK)
	server := httptest.NewServer(router.Handler(&handler.Server{}, router.Deps{ParsingRules: &handler.ParsingRules{Store: &fakeStore{}}, IAM: client}))
	t.Cleanup(server.Close)
	const definition = `{"contract_version":"v1","description":"Network activity","parse":{"mode":"json"},"branches":[{"id":"network","name":"Network","class_uid":4001,"field_map":{"src":"src_endpoint.ip"},"constants":{"activity_id":6}}]}`
	for _, test := range []struct {
		samples string
		want    int
	}{
		{`[]`, http.StatusBadRequest},
		{`["invalid JSON"]`, http.StatusBadRequest},
		{`["{\"src\":\"192.0.2.1\"}","{\"src\":false}"]`, http.StatusBadRequest},
		{`["{\"src\":false}","{\"src\":\"192.0.2.1\"}"]`, http.StatusBadRequest},
		{`["{\"src\":\"192.0.2.1\"}"]`, http.StatusCreated},
	} {
		request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/ingest/parsing-rules", strings.NewReader(`{"name":"Network","vendor":"Example","product":"Firewall","definition":`+definition+`,"samples":`+test.samples+`}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CSRF-Token", "csrf-token")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != test.want {
			t.Errorf("samples %s: got HTTP %d, want %d", test.samples, response.StatusCode, test.want)
		}
	}
}

func TestParsingRuleSampleTextRemainsUTF8(t *testing.T) {
	client := fakeIAM(t, http.StatusOK)
	server := httptest.NewServer(router.Handler(&handler.Server{}, router.Deps{ParsingRules: &handler.ParsingRules{Store: &fakeStore{}}, IAM: client}))
	defer server.Close()

	for endpoint, payload := range map[string]string{
		"extract":  `{"encoding":"GBK","parse":{"mode":"json"},"samples":["{\"label\":\"登录成功\"}"]}`,
		"validate": `{"definition":{"contract_version":"v1","encoding":"GBK","parse":{"mode":"json"}},"samples":["{\"label\":\"登录成功\"}"]}`,
	} {
		t.Run(endpoint, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/ingest/parsing-rules/"+endpoint, strings.NewReader(payload))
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
			var body struct {
				Data struct {
					Compiled bool
					Verified bool
					Previews []struct {
						Fields map[string]any
					}
				}
			}
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK || !body.Data.Compiled || body.Data.Verified || len(body.Data.Previews) != 1 ||
				body.Data.Previews[0].Fields["label"] != "登录成功" {
				t.Fatalf("unexpected result for unclassified UTF-8 sample: %+v", body.Data)
			}
		})
	}
}
