package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

func TestInputManagementNeverReturnsConfigurationSecrets(t *testing.T) {
	r := repository.Input{ID: uuid.New(), Protocol: enum.InputHTTP, Configuration: json.RawMessage(`{"token_sha256":"private-digest"}`)}
	m, err := presentInput(r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err = json.Unmarshal(data, &obj); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private-digest") || obj["configuration"] != nil || string(obj["kafka_brokers"]) != "[]" || string(obj["observations_ready"]) != "false" {
		t.Fatalf("unsafe or invalid summary %s", data)
	}
}

func TestUpdateInputRejectsImmutableConfiguration(t *testing.T) {
	for _, field := range []string{`"protocol":"kafka"`, `"syslog_port":1514`, `"kafka_topic":"other"`, `"kafka_start_position":"earliest"`} {
		engine := gin.New()
		engine.PATCH("/inputs/:id", (&Inputs{}).Update)
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PATCH", "/inputs/"+uuid.NewString(), strings.NewReader("{"+field+"}"))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)
		if w.Code != 400 {
			t.Fatalf("immutable property %s status=%d", field, w.Code)
		}
	}
}
