package main

import (
	"context"
	"log"
	"os"
	"payment-hub/db"
	"payment-hub/internal/config"
	"payment-hub/internal/store"
	"time"
)

func main() {
	if err := config.ReadEnv(); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := store.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer s.Pool.Close()
	if err = db.Migrate(ctx, s.Pool); err != nil {
		log.Fatal(err)
	}
	log.Print("数据库迁移完成")
}
