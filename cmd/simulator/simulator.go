package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	centerLat = 12.9716
	centerLng = 77.5946
)

type point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type actor struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type rider struct {
	actor
	Capacity int `json:"capacity"`
}

type actorFixture struct {
	Riders      []rider `json:"riders"`
	Restaurants []actor `json:"restaurants"`
	Customers   []actor `json:"customers"`
}

type riderState struct {
	actor    rider
	index    int
	start    point
	position point
	pings    int
}

type simulator struct {
	cfg        config
	client     *http.Client
	runID      int64
	riders     []riderState
	restaurant actor
	customers  []actor

	mu           sync.Mutex
	created      int
	ready        int
	pings        int
	failureCount int
	failures     []string
}

func newSimulator(cfg config) *simulator {
	return &simulator{
		cfg:    cfg,
		client: &http.Client{Timeout: 15 * time.Second},
		runID:  time.Now().UnixNano(),
	}
}

func (s *simulator) run(ctx context.Context) error {
	if err := s.createActors(ctx); err != nil {
		s.fail("create actors: " + err.Error())
		return err
	}

	riderCtx, stopRiders := context.WithCancel(ctx)
	var riderWG sync.WaitGroup
	defer func() {
		stopRiders()
		riderWG.Wait()
	}()
	for i := range s.riders {
		riderWG.Add(1)
		go s.moveRider(riderCtx, &s.riders[i], &riderWG)
	}

	start := time.Now()
	var orderWG sync.WaitGroup
	for i := range s.customers {
		due := start.Add(s.cfg.duration * time.Duration(i) / time.Duration(len(s.customers)))
		if err := sleepContext(ctx, time.Until(due)); err != nil {
			s.fail("order schedule stopped: " + err.Error())
			break
		}
		orderWG.Add(1)
		go func(index int) {
			defer orderWG.Done()
			if err := s.createOrder(ctx, index); err != nil {
				s.fail(fmt.Sprintf("order %d: %v", index+1, err))
			}
		}(i)
	}
	orderWG.Wait()

	if err := sleepContext(ctx, 5*time.Second); err != nil {
		s.fail("dispatch settle wait stopped: " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failureCount > 0 {
		return fmt.Errorf("%d simulator operation(s) failed", s.failureCount)
	}
	return nil
}

func (s *simulator) createActors(ctx context.Context) error {
	request := struct {
		Riders        int   `json:"riders"`
		Restaurants   int   `json:"restaurants"`
		Customers     int   `json:"customers"`
		RiderCapacity int   `json:"rider_capacity"`
		Near          point `json:"near"`
	}{
		Riders: s.cfg.riders, Restaurants: 1, Customers: s.cfg.orders,
		RiderCapacity: 2, Near: point{Lat: centerLat, Lng: centerLng},
	}
	status, body, err := s.call(ctx, http.MethodPost, "/api/eval/actors", "", request, nil)
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		return responseError(status, body)
	}
	var actors actorFixture
	if err := json.Unmarshal(body, &actors); err != nil {
		return fmt.Errorf("decode actor response: %w", err)
	}
	if len(actors.Riders) != s.cfg.riders || len(actors.Restaurants) != 1 ||
		len(actors.Customers) != s.cfg.orders {
		return fmt.Errorf("actor endpoint returned unexpected actor counts")
	}
	s.restaurant, s.customers = actors.Restaurants[0], actors.Customers
	s.riders = make([]riderState, len(actors.Riders))
	for i, rider := range actors.Riders {
		start := riderStart(i, len(actors.Riders))
		s.riders[i] = riderState{actor: rider, index: i, start: start, position: start}
	}
	return nil
}

func (s *simulator) createOrder(ctx context.Context, index int) error {
	customer, drop := s.customers[index], destination(index)
	request := struct {
		RestaurantID string `json:"restaurant_id"`
		Items        []struct {
			Name  string  `json:"name"`
			Qty   int     `json:"qty"`
			Price float64 `json:"price"`
		} `json:"items"`
		Drop point `json:"drop"`
	}{
		RestaurantID: s.restaurant.ID,
		Items: []struct {
			Name  string  `json:"name"`
			Qty   int     `json:"qty"`
			Price float64 `json:"price"`
		}{{Name: "simulator meal", Qty: 1, Price: 10}},
		Drop: drop,
	}
	key := fmt.Sprintf("sim-%d-%d", s.runID, index)
	status, body, err := s.call(ctx, http.MethodPost, "/api/orders", customer.Token, request,
		map[string]string{"Idempotency-Key": key})
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		return responseError(status, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		return fmt.Errorf("decode created order: %w", err)
	}
	if created.ID == "" {
		return fmt.Errorf("create order response has no id")
	}
	s.mu.Lock()
	s.created++
	s.mu.Unlock()

	if err := s.pay(ctx, created.ID, index); err != nil {
		return err
	}
	if err := s.updateStatus(ctx, created.ID, s.restaurant.Token, "ACCEPTED"); err != nil {
		return err
	}
	if err := sleepContext(ctx, time.Duration(index%5+1)*200*time.Millisecond); err != nil {
		return err
	}
	if err := s.updateStatus(ctx, created.ID, s.restaurant.Token, "READY"); err != nil {
		return err
	}
	s.mu.Lock()
	s.ready++
	s.mu.Unlock()
	return nil
}

func (s *simulator) pay(ctx context.Context, orderID string, index int) error {
	event := struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			OrderID string  `json:"order_id"`
			Amount  float64 `json:"amount"`
		} `json:"data"`
	}{ID: fmt.Sprintf("sim-%d-payment-%d", s.runID, index), Type: "payment.succeeded"}
	event.Data.OrderID, event.Data.Amount = orderID, 10
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode payment event: %w", err)
	}
	timestamp := time.Now().Unix()
	status, response, err := s.call(ctx, http.MethodPost, "/api/payments/webhook", "", body,
		map[string]string{"X-Signature": paymentSignature(body, s.cfg.webhookSecret, timestamp)})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return responseError(status, response)
	}
	return nil
}

func paymentSignature(body []byte, secret string, timestamp int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(fmt.Sprintf("%d.", timestamp)))
	_, _ = mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}

func (s *simulator) updateStatus(ctx context.Context, orderID, token, value string) error {
	status, body, err := s.call(ctx, http.MethodPost, "/api/orders/"+orderID+"/status", token,
		struct {
			Status string `json:"status"`
		}{Status: value}, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return responseError(status, body)
	}
	return nil
}

func (s *simulator) moveRider(ctx context.Context, rider *riderState, wg *sync.WaitGroup) {
	defer wg.Done()
	if err := s.ping(ctx, rider); err != nil {
		s.fail(fmt.Sprintf("rider %s: %v", rider.actor.ID, err))
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		angle := 2*math.Pi*float64(rider.index)/float64(len(s.riders)) + float64(rider.pings)*0.3
		rider.position = point{
			Lat: rider.start.Lat + 0.0003*math.Cos(angle),
			Lng: rider.start.Lng + 0.0003*math.Sin(angle),
		}
		if err := s.ping(ctx, rider); err != nil {
			s.fail(fmt.Sprintf("rider %s: %v", rider.actor.ID, err))
			return
		}
	}
}

func (s *simulator) ping(ctx context.Context, rider *riderState) error {
	status, body, err := s.call(ctx, http.MethodPost, "/api/riders/"+rider.actor.ID+"/location",
		rider.actor.Token, rider.position, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return responseError(status, body)
	}
	rider.pings++
	s.mu.Lock()
	s.pings++
	s.mu.Unlock()
	return nil
}

func (s *simulator) call(ctx context.Context, method, path, token string, body any, headers map[string]string) (int, []byte, error) {
	var raw []byte
	var err error
	if value, ok := body.([]byte); ok {
		raw = value
	} else if body != nil {
		if raw, err = json.Marshal(body); err != nil {
			return 0, nil, fmt.Errorf("encode %s: %w", path, err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.cfg.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	response, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, response, nil
}

func responseError(status int, body []byte) error {
	message := strings.TrimSpace(string(body))
	if message == "" {
		message = http.StatusText(status)
	}
	return fmt.Errorf("HTTP %d: %s", status, message)
}

func (s *simulator) fail(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failureCount++
	if len(s.failures) < 10 {
		s.failures = append(s.failures, message)
	}
}

func (s *simulator) report() {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Println("Tomato Live simulator")
	fmt.Printf("Orders: %d created, %d READY (requested %d)\n", s.created, s.ready, s.cfg.orders)
	fmt.Printf("Riders: %d; successful location pings: %d\n", len(s.riders), s.pings)
	if s.failureCount == 0 {
		fmt.Println("Result: PASS")
		return
	}
	fmt.Printf("Result: FAIL (%d errors; showing up to 10)\n", s.failureCount)
	for _, failure := range s.failures {
		fmt.Printf("- %s\n", failure)
	}
}

func riderStart(index, count int) point {
	angle := 2 * math.Pi * float64(index) / float64(count)
	radiusKm := 0.2 + 0.6*float64(index%7)/6
	return point{
		Lat: centerLat + radiusKm*math.Cos(angle)/111,
		Lng: centerLng + radiusKm*math.Sin(angle)/(111*math.Cos(centerLat*math.Pi/180)),
	}
}

func destination(index int) point {
	latOffset := (float64(index%19) - 9) * 0.0008
	lngOffset := (float64((index*7)%19) - 9) * 0.0008
	return point{Lat: centerLat + latOffset, Lng: centerLng + lngOffset}
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
