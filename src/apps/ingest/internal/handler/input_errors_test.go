package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

type unavailableList struct {
	InputStore
	err error
}

func (s unavailableList) ListInputPage(context.Context, repository.InputListFilter) (repository.Page[repository.Input], error) {
	return repository.Page[repository.Input]{}, s.err
}

func TestListDatabaseFailures(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{{context.DeadlineExceeded, 503}, {errors.New("unexpected database failure"), 500}} {
		a := Inputs{Store: unavailableList{err: tt.err}}
		r := gin.New()
		r.GET("/inputs", a.ListInputs)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/inputs", nil))
		if w.Code != tt.want {
			t.Errorf("status %d want %d", w.Code, tt.want)
		}
	}
}

func TestInvalidRuleDefinitionIsARequestError(t *testing.T) {
	var admin ParsingRules
	router := gin.New()
	router.POST("/rules", admin.CreateParsingRule)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/rules", strings.NewReader(`{"name":"probe","vendor":"probe","product":"probe","definition":{"parse":{"mode":"unrecognized"}}}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status %d", response.Code)
	}
}
