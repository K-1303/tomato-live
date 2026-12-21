# Tomato Live backend

Phase 1 foundation for the order-dispatch and live-tracking service. It follows the handler → usecase → repo flow; PostgreSQL stores actor records, Redis is included for later GEO and queue work, and JWTs carry the actor ID and role.

```text
cmd/server/
internal/
  domain/       independent entities and roles
  handlers/     HTTP, auth middleware and request/response types
  usecase/      actor transaction orchestration
  repo/         PostgreSQL persistence
  platform/     config and database/cache connections
db/
  migrations/
  queries/
```

## Run locally

Requirements: Go 1.23+, Docker Compose.

```sh
cp .env.example .env
export JWT_SECRET="$(openssl rand -hex 32)"
docker compose up --build
```

The API listens on `http://localhost:8080`. PostgreSQL and Redis are required at startup; the base actor schema is applied automatically.

## API docs

- Swagger UI: `GET /docs`
- OpenAPI JSON: `GET /openapi.json`
- Readiness: `GET /healthz`
- Evaluation actors: `POST /api/eval/actors` (only when `EVAL_ACTORS_ENABLED=true`)

All API errors use `{"error":{"code":"...","message":"..."}}`.

### Evaluation actors

```sh
curl -X POST http://localhost:8080/api/eval/actors \
  -H 'Content-Type: application/json' \
  -d '{"riders":2,"restaurants":1,"customers":1,"near":{"lat":37.7749,"lng":-122.4194},"rider_capacity":2}'
```

The response contains the created actor IDs and role-scoped JWTs. Keep evaluation mode off on deployments that do not need this test hook.

## Admin token

Create an admin JWT using the same `JWT_SECRET` as the API:

```sh
go run ./cmd/admin-token 00000000-0000-4000-8000-000000000001
```

## Tests

```sh
go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.28.0
sqlc generate
go test ./...
```

This phase provides the shared auth and error foundation, schema, API docs, and actor-fixture endpoint. Order lifecycle, payment processing, location ingestion, dispatch, tracking, and support are implemented in later phases.
