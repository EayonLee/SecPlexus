package service

import (
	"errors"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

func TestVerifiedRuleEditChecksAnySamplesSupplied(t *testing.T) {
	request := SaveParsingRuleInput{
		Name: "HTTP", Vendor: "Example", Product: "Proxy",
		Definition: []byte(`{"contract_version":"v1","description":"HTTP requests","parse":{"mode":"json"},"branches":[{"id":"http","name":"HTTP","class_uid":4002,"field_map":{"path":"http_request.url.path"}}]}`),
	}
	params, engine, err := PrepareParsingRuleWrite(request)
	if err != nil {
		t.Fatal(err)
	}
	current := repository.ParsingRule{Definition: params.Definition, Vendor: params.Vendor, Product: params.Product, Verification: &parsingrule.Verification{SampleCount: 2, Passed: 2}}
	verification, err := verifyParsingRuleWrite(t.Context(), params, engine, current, nil)
	if err != nil || verification != current.Verification {
		t.Fatalf("metadata edit lost verification: %+v, %v", verification, err)
	}
	_, err = verifyParsingRuleWrite(t.Context(), params, engine, current, []string{`{"path":"/health"}`, `{"path":1}`})
	var issue *parsingrule.Issue
	if !errors.As(err, &issue) || issue.Field != "samples.1" || issue.Code != "sample_not_verified" {
		t.Fatalf("invalid sample in verified edit: %v", err)
	}
}
