-- name: CreateUser :exec
INSERT INTO users (id, role) VALUES ($1, $2);

-- name: CreateRider :exec
INSERT INTO riders (user_id, capacity) VALUES ($1, $2);

-- name: CreateRestaurant :exec
INSERT INTO restaurants (user_id, lat, lng) VALUES ($1, $2, $3);

-- name: CreateCustomer :exec
INSERT INTO customers (user_id) VALUES ($1);
