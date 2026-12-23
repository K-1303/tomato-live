package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type ordersStub struct {
	order    domain.Order
	created  bool
	err      error
	called   bool
	gotInput usecase.CreateOrderInput
	gotTo    domain.OrderStatus
	gotID    string
	gotWho   domain.Principal
}

func (s *ordersStub) Create(_ context.Context, in usecase.CreateOrderInput) (domain.Order, bool, error) {
	s.called, s.gotInput = true, in
	return s.order, s.created, s.err
}
func (s *ordersStub) Get(_ context.Context, who domain.Principal, id string) (domain.Order, error) {
	s.called, s.gotWho, s.gotID = true, who, id
	return s.order, s.err
}
func (s *ordersStub) UpdateStatus(_ context.Context, who domain.Principal, id string, to domain.OrderStatus) (domain.Order, error) {
	s.called, s.gotWho, s.gotID, s.gotTo = true, who, id, to
	return s.order, s.err
}

const (
	restaurantID = "11111111-1111-4111-8111-111111111111"
	orderUUID    = "22222222-2222-4222-8222-222222222222"
	validOrder   = `{"restaurant_id":"` + restaurantID + `","items":[{"name":"dosa","qty":2,"price":10.5}],"drop":{"lat":12.9,"lng":77.6}}`
)

type orderEnv struct {
	router http.Handler
	stub   *ordersStub
	tokens map[domain.Role]string
}

func newOrderEnv(stub *ordersStub) orderEnv {
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	tokens := map[domain.Role]string{}
	for _, role := range []domain.Role{domain.RoleCustomer, domain.RoleRestaurant, domain.RoleRider, domain.RoleAdmin} {
		tokens[role], _ = auth.SignToken("user-"+string(role), role)
	}
	return orderEnv{router: NewRouter(Deps{Auth: auth, Orders: stub}), stub: stub, tokens: tokens}
}

func (e orderEnv) call(method, path string, role domain.Role, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if role != "" {
		req.Header.Set("Authorization", "Bearer "+e.tokens[role])
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

var withKey = map[string]string{"Idempotency-Key": "k-1"}

func sampleOrder() domain.Order {
	return domain.Order{
		ID: orderUUID, CustomerID: "c", RestaurantID: restaurantID, Status: domain.OrderPlaced, TotalCents: 2100,
		Items:   []domain.OrderItem{{Name: "dosa", Qty: 2, PriceCents: 1050}},
		DropLat: 12.9, DropLng: 77.6, CreatedAt: time.Unix(0, 0).UTC(), UpdatedAt: time.Unix(0, 0).UTC(),
	}
}

func TestCreateOrderIsCustomerOnlyAndNeedsLogin(t *testing.T) {
	env := newOrderEnv(&ordersStub{order: sampleOrder(), created: true})
	if rec := env.call("POST", "/api/orders", "", withKey, validOrder); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: got %d", rec.Code)
	}
	for _, role := range []domain.Role{domain.RoleRestaurant, domain.RoleRider, domain.RoleAdmin} {
		if rec := env.call("POST", "/api/orders", role, withKey, validOrder); rec.Code != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", role, rec.Code)
		}
	}
	if env.stub.called {
		t.Fatal("usecase must not run for rejected callers")
	}
}

func TestCreateOrderRejectsBadInputBeforeTheUsecase(t *testing.T) {
	item := func(s string) string {
		return `{"restaurant_id":"` + restaurantID + `","items":[` + s + `],"drop":{"lat":1,"lng":1}}`
	}
	tests := map[string]struct {
		headers map[string]string
		body    string
	}{
		"missing idempotency key": {nil, validOrder},
		"blank idempotency key":   {map[string]string{"Idempotency-Key": "   "}, validOrder},
		"restaurant not a uuid":   {withKey, strings.Replace(validOrder, restaurantID, "abc", 1)},
		"no items":                {withKey, `{"restaurant_id":"` + restaurantID + `","items":[],"drop":{"lat":1,"lng":1}}`},
		"no drop":                 {withKey, `{"restaurant_id":"` + restaurantID + `","items":[{"name":"a","qty":1,"price":1}]}`},
		"drop out of range":       {withKey, strings.Replace(validOrder, `"lat":12.9`, `"lat":91`, 1)},
		"blank name":              {withKey, item(`{"name":" ","qty":1,"price":1}`)},
		"zero qty":                {withKey, item(`{"name":"a","qty":0,"price":1}`)},
		"huge qty":                {withKey, item(`{"name":"a","qty":101,"price":1}`)},
		"zero price":              {withKey, item(`{"name":"a","qty":1,"price":0}`)},
		"negative price":          {withKey, item(`{"name":"a","qty":1,"price":-5}`)},
		"three decimals":          {withKey, item(`{"name":"a","qty":1,"price":1.005}`)},
		"unknown field":           {withKey, strings.Replace(validOrder, `"items"`, `"total":1,"items"`, 1)},
		"malformed json":          {withKey, `{`},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			env := newOrderEnv(&ordersStub{order: sampleOrder(), created: true})
			rec := env.call("POST", "/api/orders", domain.RoleCustomer, tc.headers, tc.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"INVALID_REQUEST"`) {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
			if env.stub.called {
				t.Fatal("usecase must not be called")
			}
		})
	}
}

func TestCreateOrderPassesInputAndReturns201(t *testing.T) {
	env := newOrderEnv(&ordersStub{order: sampleOrder(), created: true})
	rec := env.call("POST", "/api/orders", domain.RoleCustomer, withKey, validOrder)

	if rec.Code != http.StatusCreated || rec.Header().Get("Location") != "/api/orders/"+orderUUID {
		t.Fatalf("got %d, Location %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	in := env.stub.gotInput
	if in.CustomerID != "user-customer" || in.IdempotencyKey != "k-1" || in.RestaurantID != restaurantID ||
		len(in.Items) != 1 || in.Items[0].PriceCents != 1050 || in.Items[0].Qty != 2 || in.DropLat != 12.9 {
		t.Fatalf("usecase got %+v", in)
	}
	// id, status, total are a public contract
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["id"] != orderUUID || got["status"] != "PLACED" || got["total"] != 21.0 || got["rider_id"] != nil {
		t.Fatalf("unexpected body: %s", rec.Body)
	}
}

func TestCreateOrderReplayReturns200(t *testing.T) {
	env := newOrderEnv(&ordersStub{order: sampleOrder(), created: false})
	rec := env.call("POST", "/api/orders", domain.RoleCustomer, withKey, validOrder)
	if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" {
		t.Fatalf("got %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestGetOrder(t *testing.T) {
	env := newOrderEnv(&ordersStub{order: sampleOrder()})
	if rec := env.call("GET", "/api/orders/"+orderUUID, "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: got %d", rec.Code)
	}
	if rec := env.call("GET", "/api/orders/not-a-uuid", domain.RoleCustomer, nil, ""); rec.Code != http.StatusBadRequest {
		t.Errorf("bad id: got %d", rec.Code)
	}
	rec := env.call("GET", "/api/orders/"+strings.ToUpper(orderUUID), domain.RoleRider, nil, "")
	if rec.Code != http.StatusOK || env.stub.gotID != orderUUID || env.stub.gotWho.Role != domain.RoleRider {
		t.Fatalf("got %d id=%q who=%+v", rec.Code, env.stub.gotID, env.stub.gotWho)
	}
}

func TestUpdateStatusValidatesAndMapsErrors(t *testing.T) {
	path := "/api/orders/" + orderUUID + "/status"

	env := newOrderEnv(&ordersStub{order: sampleOrder()})
	for name, body := range map[string]string{"unknown status": `{"status":"FLYING"}`, "lowercase": `{"status":"ready"}`, "empty": `{}`} {
		if rec := env.call("POST", path, domain.RoleRestaurant, nil, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", name, rec.Code)
		}
	}
	if env.stub.called {
		t.Fatal("usecase must not be called for invalid status")
	}

	if rec := env.call("POST", path, domain.RoleRestaurant, nil, `{"status":"ACCEPTED"}`); rec.Code != http.StatusOK ||
		env.stub.gotTo != domain.OrderAccepted || env.stub.gotWho.UserID != "user-restaurant" {
		t.Fatalf("got %d to=%s who=%+v", rec.Code, env.stub.gotTo, env.stub.gotWho)
	}

	for _, tc := range []struct {
		err  *domain.AppError
		code int
	}{
		{domain.NewError(domain.ErrConflict, "an order cannot move from READY to PLACED"), http.StatusConflict},
		{domain.NewError(domain.ErrForbidden, "role customer cannot ..."), http.StatusForbidden},
		{domain.NewError(domain.ErrNotFound, "order not found"), http.StatusNotFound},
	} {
		env := newOrderEnv(&ordersStub{err: tc.err})
		if rec := env.call("POST", path, domain.RoleCustomer, nil, `{"status":"CANCELLED"}`); rec.Code != tc.code {
			t.Errorf("%v: got %d, want %d", tc.err, rec.Code, tc.code)
		}
	}
}
