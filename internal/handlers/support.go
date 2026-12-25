package handlers

import (
	"context"
	"net/http"
	"strings"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type SupportUsecase interface {
	Ask(ctx context.Context, caller domain.Principal, orderID, question string) (usecase.SupportAnswer, error)
}

type supportHandler struct {
	uc SupportUsecase
}

type supportRequest struct {
	OrderID  string `json:"order_id"`
	Question string `json:"question"`
}

type supportResponse struct {
	OrderID     string  `json:"order_id"`
	Status      string  `json:"status"`
	ETASeconds  *int    `json:"eta_seconds"`
	Answer      string  `json:"answer"`
	DelayReason *string `json:"delay_reason,omitempty"`
}

func (h supportHandler) ask(w http.ResponseWriter, r *http.Request) {
	var req supportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.OrderID = strings.ToLower(strings.TrimSpace(req.OrderID))
	if !domain.IsUUID(req.OrderID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "order_id must be a UUID")
		return
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "question must not be empty")
		return
	}
	if len(question) > 500 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "question must be at most 500 characters")
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	answer, err := h.uc.Ask(r.Context(), caller, req.OrderID, question)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	resp := supportResponse{
		OrderID: answer.OrderID, Status: string(answer.Status),
		ETASeconds: answer.ETASeconds, Answer: answer.Answer,
	}
	if answer.DelayReason != nil {
		v := string(*answer.DelayReason)
		resp.DelayReason = &v
	}
	writeJSON(w, http.StatusOK, resp)
}
