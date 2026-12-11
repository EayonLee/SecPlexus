package event

import (
	"encoding/json"
	"testing"
)

func TestHTTPActivityUsesCatalogAndChecksConflicts(t *testing.T) {
	catalog, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"class_uid": json.Number("4002"), "severity_id": json.Number("0"),
		"time": json.Number("1787000000000"), "http_request": map[string]any{"http_method": "POST"},
	}
	context := Context{Vendor: "Vendor", Product: "Product"}
	got, issue := catalog.Normalize(doc, context)
	if issue != nil {
		t.Fatalf("normalize: %+v", issue)
	}
	activity := got["activity_id"]
	if activity != int64(6) || got["type_uid"] != int64(400206) {
		t.Fatalf("HTTP activity and type = %v and %v", activity, got["type_uid"])
	}
	doc = map[string]any{
		"class_uid": json.Number("4002"), "severity_id": json.Number("0"),
		"time": json.Number("1787000000000"), "activity_id": json.Number("1"),
		"http_request": map[string]any{"http_method": "POST"},
	}
	if _, issue := catalog.Normalize(doc, context); issue == nil || issue.Code != "invalid_field" || issue.Field != "activity_id" {
		t.Fatalf("conflicting HTTP activity: %+v", issue)
	}
}
