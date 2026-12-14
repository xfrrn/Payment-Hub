package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"payment-hub/internal/app"
	"payment-hub/internal/httpapi"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, c, err := app.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer h.Store.Pool.Close()
	server := &http.Server{Addr: c.HTTPAddr, Handler: (&httpapi.Server{Hub: h, Config: c}).Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		server.Shutdown(shutdown)
	}()
	log.Printf("Payment Hub API listening on %s (%s, %s)", c.HTTPAddr, c.Environment, c.Provider)
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
