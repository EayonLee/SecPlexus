package event

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

func TestInsertSafeFailure(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if timeout {
				_, _ = io.Copy(io.Discard, r.Body)
				<-r.Context().Done()
				return
			}
			w.Header().Set("X-ClickHouse-Exception-Code", "241")
			w.Header().Set("X-ClickHouse-Query-Id", "d6f6ca37-5c4b-4296-b48b-3699560ace6b")
			w.WriteHeader(500)
			_, _ = w.Write([]byte("secret-row"))
		}))
		store, err := NewStore(s.URL, "spx", "admin", "secret-key", 100*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		err = store.Insert(context.Background(), []byte("secret-row"))
		if err == nil {
			t.Fatal("insert succeeded")
		}
		fields := logging.Error(err).String()
		if strings.Contains(fields+err.Error(), "secret-") || strings.Contains(fields+err.Error(), "query=") {
			t.Fatal("private data disclosed")
		}
		if timeout {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Error("missing deadline")
			}
		} else if !strings.Contains(fields, "241") || !strings.Contains(fields, "d6f6ca37") {
			t.Errorf("missing protocol details: %s", fields)
		}
		store.Close()
		s.Close()
	}
}

func TestReadEventInvalidStoredJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "private-event-marker")
	}))
	defer server.Close()
	store, err := NewStore(server.URL, "spx", "reader", "private-password", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	_, err = store.ReadEvent(t.Context(), uuid.New(), now.Add(-time.Hour), now)
	if err == nil {
		t.Fatal("invalid stored event was accepted")
	}
	fields := logging.Error(err).String()
	if !strings.Contains(fields, "decode_event") || strings.Contains(fields+err.Error(), "private-") {
		t.Fatalf("unexpected diagnostic: %s", fields)
	}
}
