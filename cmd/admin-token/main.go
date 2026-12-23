package main

import (
	"fmt"
	"os"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: admin-token <user-id>")
		os.Exit(2)
	}
	secret := []byte(os.Getenv("JWT_SECRET"))
	token, err := usecase.NewAuth(secret).SignToken(os.Args[1], domain.RoleAdmin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create admin token: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(token)
}
