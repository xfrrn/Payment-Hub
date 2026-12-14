package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/app"
	"payment-hub/internal/domain"
	"payment-hub/internal/hub"
	"payment-hub/internal/provider/mock"
	"payment-hub/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx := context.Background()
	h, c, err := app.Open(ctx)
	if err != nil {
		return err
	}
	defer h.Store.Pool.Close()
	if c.Environment == "production" || c.Provider != "mock" {
		return fmt.Errorf("演示种子只允许在开发 Mock 环境运行")
	}
	var count int
	if err = h.Store.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM applications").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("数据库已有应用，未写入演示数据；请使用现有应用或单独的开发数据库")
	}
	credentials, err := h.CreateApplication(ctx, "demo-seed", hub.ApplicationInput{Name: "轻舟商家 SaaS · Mock"})
	if err != nil {
		return err
	}
	var merchants []domain.Merchant
	for i, name := range []string{"青禾生活 · Mock", "山岚咖啡 · Mock", "自营数字商店 · Mock"} {
		m := domain.Merchant{Name: name, Binding: domain.Binding{ConnectionID: "mock", SubMchID: fmt.Sprintf("190000010%d", i+1), SubAppID: fmt.Sprintf("wx00000000000000%02d", i+2), Scenes: []string{"JSAPI", "NATIVE"}}, AccountActive: true, ProviderBound: true, AppIDBound: true, PaymentEnabled: true, SplitProductEnabled: true, SplitAuthorized: true, ReturnAuthorized: true, Evidence: "Mock 演示核验凭据，不代表真实商户授权"}
		m, err = h.SaveMerchant(ctx, "demo-seed", m)
		if err != nil {
			return err
		}
		if err = h.LinkMerchant(ctx, "demo-seed", credentials.Application.ID, m.ID, true, true); err != nil {
			return err
		}
		mode := "REQUIRED_SPLIT"
		rate := int64(500)
		if i == 2 {
			mode = "NO_COMMISSION"
			rate = 0
		}
		_, err = h.CreateAgreement(ctx, "demo-seed", domain.Agreement{ApplicationID: credentials.Application.ID, MerchantID: m.ID, Mode: mode, RateBP: rate, Trigger: "AFTER_PAYMENT", ReceiverAccount: "1900000888", ReceiverName: "Mock 平台公司", EffectiveAt: time.Now().Add(-time.Hour), Evidence: "Mock 服务费协议，按累计剩余成交金额计费并退费"})
		if err != nil {
			return err
		}
		if mode == "REQUIRED_SPLIT" {
			if err = h.VerifyMerchant(ctx, "demo-seed", credentials.Application.ID, m.ID); err != nil {
				return err
			}
		}
		merchants = append(merchants, m)
	}
	adapter := h.Providers["mock"].(*mock.Mock)
	for i, amount := range []int64{10000, 26800, 6800, 39800, 15600, 8900, 12800, 24600} {
		m := merchants[i%len(merchants)]
		number := fmt.Sprintf("DEMO-%04d", i+1)
		p, err := h.CreateIntent(ctx, credentials.Application.ID, "seed-create-"+number, hub.CreateIntent{MerchantID: m.ID, BusinessOrderNo: number, Amount: amount, Currency: "CNY", Description: []string{"生活好物订单", "咖啡订购", "自营服务订阅"}[i%3]})
		if err != nil {
			return err
		}
		if _, err = h.CreateAttempt(ctx, credentials.Application.ID, p.ID, hub.AttemptInput{Scene: "JSAPI", OpenID: "mock_demo_openid"}); err != nil {
			return err
		}
		if err = tick(ctx, h, p.ID, 1); err != nil {
			return err
		}
		if i < 6 {
			p, err = h.Payment(ctx, credentials.Application.ID, p.ID)
			if err != nil {
				return err
			}
			if err = adapter.CompletePayment(ctx, p.Find(domain.Pay).ChannelNo); err != nil {
				return err
			}
			if err = tick(ctx, h, p.ID, 7); err != nil {
				return err
			}
		}
		if i == 0 {
			if _, err = h.CreateRefund(ctx, credentials.Application.ID, "seed-partial-refund", hub.RefundInput{PaymentID: p.ID, BusinessRefundNo: "DEMO-REFUND-01", Amount: 4000, Reason: "Mock 部分退款演示"}); err != nil {
				return err
			}
			if err = tick(ctx, h, p.ID, 7); err != nil {
				return err
			}
		}
	}
	if err = os.MkdirAll(".cache", 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(map[string]any{"credentials": credentials, "merchants": merchants}, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(".cache/demo-credentials.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return err
	}
	fmt.Println("已创建 3 个 Mock 商家、8 笔演示订单及分账后部分退款。应用接入凭证保存在 .cache/demo-credentials.json。")
	return nil
}

func tick(ctx context.Context, h *hub.Service, id string, count int) error {
	for i := 0; i < count; i++ {
		if err := h.Store.Tx(ctx, func(tx pgx.Tx) error { return store.Schedule(ctx, tx, id, time.Now()) }); err != nil {
			return err
		}
		if _, err := h.ProcessOne(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
