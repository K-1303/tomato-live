.PHONY: generate test run

generate:
	sqlc generate

test:
	go test ./...

run:
	go run ./cmd/server
