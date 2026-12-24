// Package testredis gives integration tests a Redis client and a private key prefix.
// Tests skip unless TEST_REDIS_URL is set; keys with the prefix are deleted afterwards.
package testredis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"
)

func New(t *testing.T) (client *redis.Client, prefix string) {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set; skipping redis test")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client = redis.NewClient(opts)
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	prefix = "test:" + hex.EncodeToString(raw[:]) + ":"
	t.Cleanup(func() {
		ctx := context.Background()
		keys, _ := client.Keys(ctx, prefix+"*").Result()
		if len(keys) > 0 {
			client.Del(ctx, keys...)
		}
		_ = client.Close()
	})
	return client, prefix
}
