package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type supportStub struct {
	answer usecase.SupportAnswer
	err    error
	called bool
}

func (s *supportStub) Ask(context.Context, domain.Principal, string, string) (usecase.SupportAnswer, error) {
	s.called = true
	return s.answer, s.err
}

func TestSupportHandlerValidationAndAuth(t *testing.T) {
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	token, _ := auth.SignToken("customer", domain.RoleCustomer)
	stub := &supportStub{answer: usecase.SupportAnswer{OrderID: "22222222-2222-4222-8222-222222222222", Status: domain.OrderReady}}
	router := NewRouter(Deps{Auth: auth, Support: stub})
	call := func(body string, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/support/ask", strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	if rec := call(`{"order_id":"22222222-2222-4222-8222-222222222222","question":"where?"}`, ""); rec.Code != 401 {
		t.Fatalf("no token: %d", rec.Code)
	}
	tests := []string{
		`{"order_id":"bad","question":"where?"}`,
		`{"order_id":"22222222-2222-4222-8222-222222222222","question":" "}`,
		`{"order_id":"22222222-2222-4222-8222-222222222222","question":"` + strings.Repeat("x", 501) + `"}`,
		`{"order_id":"22222222-2222-4222-8222-222222222222","question":"x","extra":1}`,
	}
	for _, body := range tests {
		if rec := call(body, token); rec.Code != 400 {
			t.Fatalf("got %d for %s", rec.Code, body[:min(40, len(body))])
		}
	}
}
