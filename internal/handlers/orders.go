package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type OrdersUsecase interface {
	Create(ctx context.Context, in usecase.CreateOrderInput) (order domain.Order, created bool, err error)
	Get(ctx context.Context, caller domain.Principal, id string) (domain.Order, error)
	UpdateStatus(ctx context.Context, caller domain.Principal, id string, to domain.OrderStatus) (domain.Order, error)
}

type ordersHandler struct{ uc OrdersUsecase }

const (
	maxItems          = 50
	maxQty            = 100
	maxPrice          = 100000.0
	maxIdempotencyKey = 255
)

type createOrderRequest struct {
	RestaurantID string `json:"restaurant_id"`
	Items        []struct {
		Name  string  `json:"name"`
		Qty   int     `json:"qty"`
		Price float64 `json:"price"`
	} `json:"items"`
	Drop *struct {
		Lat *float64 `json:"lat"`
		Lng *float64 `json:"lng"`
	} `json:"drop"`
}

type updateStatusRequest struct {
	Status string `json:"status"`
}

type orderItemJSON struct {
	Name  string  `json:"name"`
	Qty   int     `json:"qty"`
	Price float64 `json:"price"`
}

type orderResponse struct {
	ID           string          `json:"id"`
	Status       string          `json:"status"`
	Total        float64         `json:"total"`
	Paid         bool            `json:"paid"`
	CustomerID   string          `json:"customer_id"`
	RestaurantID string          `json:"restaurant_id"`
	RiderID      *string         `json:"rider_id"`
	Items        []orderItemJSON `json:"items"`
	Drop         dropJSON        `json:"drop"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	DelayReason  *string         `json:"delay_reason,omitempty"`
}

type dropJSON struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func toOrderResponse(o domain.Order) orderResponse {
	resp := orderResponse{
		ID: o.ID, Status: string(o.Status), Total: centsToAmount(o.TotalCents), Paid: o.Paid,
		CustomerID: o.CustomerID, RestaurantID: o.RestaurantID,
		Items:     make([]orderItemJSON, 0, len(o.Items)),
		Drop:      dropJSON{Lat: o.DropLat, Lng: o.DropLng},
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
	}
	if o.RiderID != "" {
		resp.RiderID = &o.RiderID
	}
	if o.DelayReason != "" {
		v := string(o.DelayReason)
		resp.DelayReason = &v
	}
	for _, it := range o.Items {
		resp.Items = append(resp.Items, orderItemJSON{it.Name, it.Qty, centsToAmount(it.PriceCents)})
	}
	return resp
}

func centsToAmount(cents int64) float64 { return float64(cents) / 100 }

func (r createOrderRequest) toInput(customerID, key string) (usecase.CreateOrderInput, error) {
	invalid := func(msg string) error { return domain.NewError(domain.ErrInvalid, "%s", msg) }
	if !domain.IsUUID(r.RestaurantID) {
		return usecase.CreateOrderInput{}, invalid("restaurant_id must be a UUID")
	}
	if len(r.Items) == 0 || len(r.Items) > maxItems {
		return usecase.CreateOrderInput{}, invalid("items must contain between 1 and 50 entries")
	}
	if r.Drop == nil || r.Drop.Lat == nil || r.Drop.Lng == nil {
		return usecase.CreateOrderInput{}, invalid("drop.lat and drop.lng are required")
	}
	if *r.Drop.Lat < -90 || *r.Drop.Lat > 90 || *r.Drop.Lng < -180 || *r.Drop.Lng > 180 {
		return usecase.CreateOrderInput{}, invalid("drop coordinates are out of range")
	}
	items := make([]domain.OrderItem, 0, len(r.Items))
	for _, it := range r.Items {
		name := strings.TrimSpace(it.Name)
		cents, exact := domain.ToCents(it.Price)
		switch {
		case name == "" || len(name) > 100:
			return usecase.CreateOrderInput{}, invalid("each item needs a name of 1 to 100 characters")
		case it.Qty < 1 || it.Qty > maxQty:
			return usecase.CreateOrderInput{}, invalid("each item qty must be between 1 and 100")
		case !exact || it.Price <= 0 || it.Price > maxPrice:
			return usecase.CreateOrderInput{}, invalid("each item price must be positive, at most 100000, with at most 2 decimals")
		}
		items = append(items, domain.OrderItem{Name: name, Qty: it.Qty, PriceCents: cents})
	}
	return usecase.CreateOrderInput{
		CustomerID:     customerID,
		IdempotencyKey: key,
		RestaurantID:   strings.ToLower(r.RestaurantID),
		Items:          items,
		DropLat:        *r.Drop.Lat,
		DropLng:        *r.Drop.Lng,
	}, nil
}

func (h ordersHandler) create(w http.ResponseWriter, r *http.Request) {
	caller, _ := PrincipalFrom(r.Context())
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" || len(key) > maxIdempotencyKey {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "An Idempotency-Key header of 1 to 255 characters is required")
		return
	}
	var req createOrderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	input, err := req.toInput(caller.UserID, key)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	order, created, err := h.uc.Create(r.Context(), input)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	status := http.StatusOK // replay
	if created {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/orders/"+order.ID)
	}
	writeJSON(w, status, toOrderResponse(order))
}

func (h ordersHandler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := orderID(w, r)
	if !ok {
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	order, err := h.uc.Get(r.Context(), caller, id)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	resp := toOrderResponse(order)
	if caller.Role != domain.RoleAdmin {
		resp.DelayReason = nil
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h ordersHandler) updateStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := orderID(w, r)
	if !ok {
		return
	}
	var req updateStatusRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	to := domain.OrderStatus(req.Status)
	if !to.Valid() {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST",
			"status must be one of PLACED, ACCEPTED, READY, PICKED_UP, DELIVERED, CANCELLED")
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	order, err := h.uc.UpdateStatus(r.Context(), caller, id, to)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrderResponse(order))
}

// orderID reads the {id} path parameter; on failure it writes the 400.
func orderID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	if !domain.IsUUID(id) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "order id must be a UUID")
		return "", false
	}
	return strings.ToLower(id), true
}
