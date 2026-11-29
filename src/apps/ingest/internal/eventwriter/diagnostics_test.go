package eventwriter

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/event"
)

func TestBatchFailureIdentifiesLastConfirmation(t *testing.T) {
	p, err := event.NewProjector()
	if err != nil {
		t.Fatal(err)
	}
	const raw = `{"time":1764172800123,"class_uid":0,"category_uid":0,"activity_id":0,"type_uid":0,"severity_id":0,"metadata":{"uid":"f0347ecd-9830-4eb8-8ae5-c304572c5b53","version":"1.10.0","spx":{"contract_version":"v1","parse.outcome":"error","received_at":1764172800456,"input_id":"ab1d8777-72bd-4262-81c5-b37b7e01439b","vendor":"Example","product":""}}}`
	for _, tt := range []struct {
		phase          string
		status, stored int
	}{{"insert", 500, 0}, {"commit_offsets", 200, 2}, {"quarantine", 200, 1}} {
		t.Run(tt.phase, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tt.status) }))
			defer s.Close()
			store, err := event.NewStore(s.URL, "spx", "", "", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			kafka, err := kgo.NewClient(kgo.ConsumerGroup("owned"), kgo.DisableAutoCommit())
			if err != nil {
				t.Fatal(err)
			}
			kafka.Close()
			records := []*kgo.Record{{Topic: "events", Partition: 1, Offset: 44, Value: []byte(raw)}, {Topic: "events", Partition: 0, Offset: 3, Value: []byte(raw)}}
			if tt.phase == "quarantine" {
				records[1].Value = []byte("secret-row")
			}
			var out bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
			defer slog.SetDefault(old)
			worker := Writer{Kafka: kafka, Store: store, Projector: p, MaxBytes: 1 << 20, FailureTopic: "failures"}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := worker.storeBatch(ctx, records); err == nil {
				t.Fatal("missing failure")
			}
			var e map[string]any
			if err := json.Unmarshal(out.Bytes(), &e); err != nil {
				t.Fatal(err)
			}
			if e["phase"] != tt.phase || e["stored_confirmed"] != float64(tt.stored) || e["quarantine_confirmed"] != float64(0) || e["first_partition"] != float64(1) || e["first_offset"] != float64(44) || e["records"] != float64(2) || bytes.Contains(out.Bytes(), []byte("secret-row")) {
				t.Errorf("incorrect batch report: %s", out.Bytes())
			}
		})
	}
}
