package handlers

import (
	"context"
	"io"
	"net/http"
)

type PaymentsUsecase interface {
	HandleWebhook(ctx context.Context, rawBody []byte, signature string) error
}

type paymentsHandler struct{ uc PaymentsUsecase }

// webhook passes the body through untouched: the signature covers its exact bytes.
func (h paymentsHandler) webhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "Request body could not be read (max 64 KiB)")
		return
	}
	if err := h.uc.HandleWebhook(r.Context(), raw, r.Header.Get("X-Signature")); err != nil {
		writeUseCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
