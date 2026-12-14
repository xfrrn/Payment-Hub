package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"payment-hub/internal/app"
	"payment-hub/internal/config"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, cfg, err := app.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer h.Store.Pool.Close()
	if cfg.Provider == config.ProviderDisabled {
		log.Print("支付渠道未启用，Worker 暂停任务调度")
		<-ctx.Done()
		return
	}
	log.Print("Payment Hub Worker 已启动")
	if err = h.RunWorker(ctx); err != nil {
		log.Fatal(err)
	}
}
