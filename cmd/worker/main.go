package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"payment-hub/internal/app"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, _, err := app.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer h.Store.Pool.Close()
	log.Print("Payment Hub Worker 已启动")
	if err = h.RunWorker(ctx); err != nil {
		log.Fatal(err)
	}
}
