package eventstore

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

func TestProjectArchiveRejectsSpoofedContractAndRawLog(t *testing.T) {
	c, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	e, issue := c.Normalize(map[string]any{"class_uid": int64(0), "activity_id": int64(0), "severity_id": int64(0), "time": int64(1740000000000)}, event.Context{InputID: uuid.NewString(), EventID: uuid.NewString(), Product: "P", Vendor: "V", ReceivedAtMS: 1740000000000})
	if issue != nil {
		t.Fatal(issue)
	}
	check := func(ok bool) {
		t.Helper()
		data, _ := json.Marshal(e)
		_, err := Project(c, data)
		if (err == nil) != ok {
			t.Fatalf("projection: %v", err)
		}
	}
	check(true)
	e["raw_data"] = "sensitive"
	check(false)
	delete(e, "raw_data")
	e["category_uid"] = 88
	check(false)
}

func TestSourceRecordSizeAndRetention(t *testing.T) {
	const day int64 = 86400000
	r := SourceRecord{InputID: uuid.New(), ID: uuid.New(), ReceivedAt: 1700000000000, Raw: []byte{0, 0xff}}
	check := func(ok bool) {
		t.Helper()
		payload, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeSource(payload)
		if (err == nil) != ok || ok && string(got.Raw) != string(r.Raw) {
			t.Fatalf("unexpected result, err=%v", err)
		}
	}
	r.ExpiresAt = r.ReceivedAt + day
	check(true)
	r.ExpiresAt = r.ReceivedAt + 365*day + 1
	check(false)
	r.ExpiresAt = r.ReceivedAt + 365*day
	r.Raw = make([]byte, 512*1024)
	check(true)
	r.Raw = append(r.Raw, 0)
	check(false)
}

func TestHTTPArchiveValidatesNestedPathAndDerivedMethod(t *testing.T) {
	c, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"url": map[string]any{"path": "/fixture"}}
	doc, issue := c.Normalize(map[string]any{"class_uid": int64(4002), "activity_id": int64(0), "time": int64(1740000000000), "severity_id": int64(0), "http_request": request}, event.Context{EventID: uuid.NewString(), InputID: uuid.NewString(), Product: "P", Vendor: "V", ReceivedAtMS: 1740000000000})
	if issue != nil {
		t.Fatal(issue)
	}
	check := func(ok bool) {
		t.Helper()
		raw, _ := json.Marshal(doc)
		_, err := Project(c, raw)
		if (err == nil) != ok {
			t.Fatalf("HTTP projection: %v", err)
		}
	}
	check(true)
	request["url"] = map[string]any{"path": 42}
	check(false)
	request["url"] = map[string]any{"path": "/fixture"}
	request["http_method"] = "GET"
	check(false)
}

func TestRawEnvelopeRequiresTimestampsAndBase64String(t *testing.T) {
	id := uuid.NewString()
	base := map[string]any{"input_id": id, "source_record_id": id, "received_at": 0, "expires_at": 86400000, "raw_data": "AA=="}
	for _, mutate := range []func(map[string]any){func(r map[string]any) { delete(r, "received_at") }, func(r map[string]any) { r["raw_data"] = []int{1, 2} }, func(r map[string]any) { r["raw_data"] = "AA==\n" }} {
		v := maps.Clone(base)
		mutate(v)
		data, _ := json.Marshal(v)
		if _, err := DecodeSource(data); err == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
}
