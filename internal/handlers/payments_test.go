package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
)

type paymentsStub struct {
	err       error
	called    bool
	gotBody   []byte
	gotHeader string
}

func (s *paymentsStub) HandleWebhook(_ context.Context, raw []byte, signature string) error {
	s.called, s.gotBody, s.gotHeader = true, raw, signature
	return s.err
}

func webhook(stub *paymentsStub, body string, headers map[string]string) (code int, resp string) {
	h := NewRouter(Deps{Payments: stub})
	req := newRequest(http.MethodPost, "/api/payments/webhook", body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := serveRequest(h, req)
	return rec.Code, rec.Body.String()
}

func TestWebhookPassesRawBodyAndSignatureUntouched(t *testing.T) {
	stub := &paymentsStub{}
	body := "{ \"id\" :\"e1\",\n\t\"type\":\"payment.succeeded\", \"data\":{\"order_id\":\"x\",\"amount\":1.50} }\n"
	code, resp := webhook(stub, body, map[string]string{"X-Signature": "t=1,v1=abc"})

	if code != http.StatusOK || !strings.Contains(resp, `"status":"ok"`) {
		t.Fatalf("got %d %s", code, resp)
	}
	if string(stub.gotBody) != body || stub.gotHeader != "t=1,v1=abc" {
		t.Fatalf("usecase got body %q header %q", stub.gotBody, stub.gotHeader)
	}
}

func TestWebhookNeedsNoLogin(t *testing.T) {
	stub := &paymentsStub{}
	if code, _ := webhook(stub, `{}`, nil); code != http.StatusOK || !stub.called {
		t.Fatalf("the webhook is called by the payment provider, not a user: got %d", code)
	}
}

func TestWebhookMapsUsecaseErrors(t *testing.T) {
	tests := []struct {
		err  error
		code int
	}{
		{domain.NewError(domain.ErrUnauthenticated, "invalid signature"), http.StatusUnauthorized},
		{domain.NewError(domain.ErrConflict, "this event was already processed"), http.StatusConflict},
		{domain.NewError(domain.ErrInvalid, "amount does not match"), http.StatusBadRequest},
		{domain.NewError(domain.ErrNotFound, "order not found"), http.StatusNotFound},
		{errors.New("db exploded"), http.StatusInternalServerError},
	}
	for _, tc := range tests {
		if code, resp := webhook(&paymentsStub{err: tc.err}, `{}`, nil); code != tc.code || !strings.Contains(resp, `"error":{"code"`) {
			t.Errorf("%v: got %d %s, want %d", tc.err, code, resp, tc.code)
		}
	}
}

func TestWebhookRejectsOversizedBody(t *testing.T) {
	stub := &paymentsStub{}
	if code, _ := webhook(stub, strings.Repeat("a", 65*1024), nil); code != http.StatusBadRequest || stub.called {
		t.Fatalf("got %d, called=%v", code, stub.called)
	}
}

func TestWebhookIsPostOnly(t *testing.T) {
	rec := serveRequest(NewRouter(Deps{Payments: &paymentsStub{}}), newRequest(http.MethodGet, "/api/payments/webhook", ""))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("got %d", rec.Code)
	}
}
