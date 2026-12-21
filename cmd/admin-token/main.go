package main

import (
	"fmt"
	"os"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/handlers"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: admin-token <user-id>")
		os.Exit(2)
	}
	secret := []byte(os.Getenv("JWT_SECRET"))
	token, err := handlers.SignToken(os.Args[1], domain.RoleAdmin, secret, time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "create admin token: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(token)
}
