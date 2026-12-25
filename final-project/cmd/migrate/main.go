package main

import (
	"fmt"
	"log"
	"os"

	"example.com/order-service/migrations"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down") {
		log.Fatal("usage: migrate up|down")
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	if err := migrations.Run(databaseURL, os.Args[1]); err != nil {
		log.Fatalf("migration failed: %v", err)
	}
	fmt.Printf("migrations %s complete\n", os.Args[1])
}
