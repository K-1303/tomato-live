package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestSendsPaymentBodyUnchanged(t *testing.T) {
	want := []byte(`{"id":"event-1","type":"payment.succeeded"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		got, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read webhook body: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("body = %q, want %q", got, want)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	s := newSimulator(config{baseURL: server.URL})
	status, _, err := s.call(context.Background(), http.MethodPost, "/webhook", "", want, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d, want %d", status, http.StatusOK)
	}
}
