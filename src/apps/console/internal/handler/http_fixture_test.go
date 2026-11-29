package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/console/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/console/internal/router"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// fakeIAM 提供最小授权端点，按用例决定允许、拒绝或返回畸形范围。
func fakeIAM(t *testing.T, respond func(w http.ResponseWriter)) *iamclient.Client {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		respond(w)
	}))
	t.Cleanup(server.Close)

	client, err := iamclient.New(server.URL, strings.Repeat("c", 32))
	if err != nil {
		t.Fatal(err)
	}

	return client
}

const upstreamRequestID = "11111111-2222-4333-8444-555555555555"

func decisionBody(t *testing.T, decision iamclient.CapabilityDecision) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"code": "ok", "message": "", "data": decision, "request_id": upstreamRequestID,
	})
	if err != nil {
		t.Fatal(err)
	}

	return body
}

func rejectionBody(code result.Code) []byte {
	return []byte(`{"code":"` + string(code) + `","message":"rejected","data":null,"request_id":"` + upstreamRequestID + `"}`)
}

func get(t *testing.T, server *handler.Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	router.Handler(server, server.IAM).ServeHTTP(recorder, request)
	return recorder
}
