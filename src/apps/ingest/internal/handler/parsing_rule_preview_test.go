package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

func TestPreviewRejectsOversizedScriptBeforeStartingRunner(t *testing.T) {
	service := parsingrule.NewPreviews(&vrl.Client{}, &event.Catalog{ContractVersion: "1"}, 1024, 1)
	router := gin.New()
	router.POST("/preview", (ParsingRules{Previews: service}).Preview)
	body := `{"phase":"fields","parser":{"type":"vrl","source":"` + strings.Repeat("x", 64*1024+1) + `"},"additional_fields":[],"samples":["event"]}`
	request := httptest.NewRequest(http.MethodPost, "/preview", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized script returned %d, want 413", response.Code)
	}
}
