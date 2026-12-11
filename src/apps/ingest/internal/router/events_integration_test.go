//go:build integration

package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// 通过真实 ClickHouse、公开 HTTP 路由和 IAM 协议检查二进制下载及失败时保密。
func TestArchivedEventAndRawHTTP(t *testing.T) {
	store, err := eventstore.Open(testutil.ClickHouse(t))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	expires := now.Add(time.Hour).UnixMilli()
	id, input, record := uuid.New(), uuid.New(), uuid.New()
	raw := []byte{0xde, 0xad, 0, 0xff}
	src := eventstore.SourceRecord{ID: record, InputID: input, Raw: raw, ReceivedAt: now.UnixMilli(), ExpiresAt: expires}
	if err = store.InsertSources(t.Context(), []eventstore.SourceRecord{src}); err != nil {
		t.Fatal(err)
	}
	e, issue := catalog.Normalize(map[string]any{"class_uid": int64(0), "severity_id": int64(1), "activity_id": int64(0), "time": now.UnixMilli()}, event.Context{EventID: id.String(), InputID: input.String(), Vendor: "Sensor", Product: "Service", ReceivedAtMS: now.UnixMilli()})
	if issue != nil {
		t.Fatal(issue)
	}
	spx := e["metadata"].(map[string]any)["spx"].(map[string]any)
	spx["source_record_id"], spx["raw_data_status"], spx["raw_data_expires_at"] = record.String(), "queued", expires
	document, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := eventstore.Project(catalog, document)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.InsertEvents(t.Context(), []eventstore.Row{projected}); err != nil {
		t.Fatal(err)
	}

	actor := iamclient.Principal{UserID: uuid.NewString(), SessionID: uuid.NewString()}
	denyAudit := false
	var audits []iamclient.AuditEvent
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/iam/authorize":
			result.Success(w, iamclient.CapabilityDecision{Allowed: true, DecisionID: uuid.NewString(), Principal: actor})
		case "/api/v1/iam/audit-events":
			var fact iamclient.AuditEvent
			if err := json.NewDecoder(r.Body).Decode(&fact); err != nil {
				t.Error(err)
			}
			audits = append(audits, fact)
			if denyAudit {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	iam, err := iamclient.New(upstream.URL, strings.Repeat("x", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer iam.Close()
	engine := middleware.NewEngine()
	const base = "/api/v1/ingest"
	RegisterEventReads(engine.Group(base), iam, store, nil, catalog, nil)
	q := url.Values{"from": {now.Format(time.RFC3339Nano)}, "to": {now.Add(time.Second).Format(time.RFC3339Nano)}}.Encode()
	read := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", base+path, nil))
		return w
	}
	eventPath := "/events/" + id.String()
	dataPath := fmt.Sprintf("/inputs/%s/source-records/%s", input, record)
	if w := read(eventPath + "?format=ocsf&" + q); w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte("spx")) || !bytes.Contains(w.Body.Bytes(), []byte(id.String())) {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	if w := read(eventPath + "/raw-data?" + q); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"status":"binary"`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"raw_data":null`)) {
		t.Fatalf("binary preview: %d %s", w.Code, w.Body)
	}
	received := fmt.Sprintf("?received_at=%d", now.UnixMilli())
	for _, p := range []string{eventPath + "/raw-data/download?" + q, dataPath + "/download" + received} {
		w := read(p)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !bytes.Equal(w.Body.Bytes(), raw) {
			t.Fatalf("download %s: %d", p, w.Code)
		}
	}
	if len(audits) != 3 || audits[2].TargetID != input.String() || audits[2].Metadata["source_record_id"] != record.String() || audits[2].Metadata["user_id"] != actor.UserID {
		t.Fatalf("audit missing trusted resource or actor: %+v", audits)
	}
	denyAudit = true
	if w := read(dataPath + "/download" + received); w.Code != 503 || bytes.Contains(w.Body.Bytes(), raw) {
		t.Fatalf("download released without confirmed audit: %d", w.Code)
	}
}
