package iamclient

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

func TestServiceContractFixtures(t *testing.T) {
	raw, err := os.ReadFile("../../../apps/iam/schema/service/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Allowed result.Result[CapabilityDecision] `json:"allowed"`
		Audit   AuditEvent                        `json:"audit"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if fixtures.Allowed.Code != result.CodeOK || !fixtures.Allowed.Data.Allowed ||
		fixtures.Allowed.Data.Principal.UserID != "00000000-0000-4000-8000-000000000003" {
		t.Fatal("unexpected authorization result")
	}
	if fixtures.Audit.Outcome != string(AuditOutcomeFailure) ||
		fixtures.Audit.Action != PermissionIngestParsingRuleWrite ||
		fixtures.Audit.EventID != "00000000-0000-4000-8000-000000000005" {
		t.Fatal("unexpected audit fixture")
	}
}
