FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.21
RUN addgroup -S app && adduser -S -G app app
WORKDIR /app
COPY --from=build /out/server /usr/local/bin/tomato-server
COPY --from=build /src/db/migrations ./db/migrations
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/tomato-server"]
