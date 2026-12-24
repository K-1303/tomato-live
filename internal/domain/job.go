package domain

// Background job names and payloads, shared by the queue repo and the worker.
const (
	JobOfferOrder    = "dispatch:offer"        // find a rider for an order
	JobExpireOffer   = "dispatch:expire_offer" // free a rider whose offer lapsed
	JobSweepDispatch = "dispatch:sweep"        // re-queue stuck work (periodic)
)

type OfferOrderPayload struct {
	OrderID string `json:"order_id"`
}

type ExpireOfferPayload struct {
	OfferID string `json:"offer_id"`
}
