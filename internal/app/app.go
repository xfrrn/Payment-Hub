package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"payment-hub/internal/config"
	"payment-hub/internal/hub"
	"payment-hub/internal/provider"
	"payment-hub/internal/provider/mock"
	"payment-hub/internal/provider/wechat_partner"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

func Open(ctx context.Context) (*hub.Service, config.Config, error) {
	c, err := config.Load()
	if err != nil {
		return nil, c, err
	}
	vault, err := security.NewVault(c.MasterKey)
	if err != nil {
		return nil, c, err
	}
	s, err := store.Open(ctx, c.DatabaseURL)
	if err != nil {
		return nil, c, err
	}
	success := false
	defer func() {
		if !success {
			s.Pool.Close()
		}
	}()
	var migrated bool
	if err = s.Pool.QueryRow(ctx, `SELECT to_regclass('public.money_operations') IS NOT NULL
 AND to_regclass('public.onboarding_policies') IS NOT NULL
 AND to_regclass('public.merchant_onboardings') IS NOT NULL`).Scan(&migrated); err != nil {
		return nil, c, err
	}
	if !migrated {
		return nil, c, errors.New("数据库尚未迁移，请先运行 go run ./cmd/migrate")
	}
	var mixedEnvironment bool
	if err = s.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM applications WHERE environment<>$1)", c.Environment).Scan(&mixedEnvironment); err != nil {
		return nil, c, err
	}
	if mixedEnvironment {
		return nil, c, errors.New("数据库包含其他环境的应用，请为不同环境使用独立数据库")
	}
	registry := provider.Registry{}
	switch c.Provider {
	case config.ProviderDisabled:
		// Never strand existing payment, onboarding or delivery work by disabling
		// an installation that has already been put into use.
		var used bool
		if err = s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM applications)
 OR EXISTS(SELECT 1 FROM merchants) OR EXISTS(SELECT 1 FROM payment_intents)
 OR EXISTS(SELECT 1 FROM merchant_onboardings) OR EXISTS(SELECT 1 FROM outbox)`).Scan(&used); err != nil {
			return nil, c, err
		}
		if used {
			return nil, c, errors.New("已有接入应用、商户或交易数据，不能切换为未启用模式")
		}
	case "mock":
		registry["mock"] = &mock.Mock{Pool: s.Pool}
	case "wechat":
		data, err := os.ReadFile(c.WechatConnectionsFile)
		if err != nil {
			return nil, c, errors.New("无法读取微信凭证文件")
		}
		var connections []wechat_partner.Config
		if err = json.Unmarshal(data, &connections); err != nil {
			return nil, c, errors.New("微信凭证文件 JSON 格式错误")
		}
		if len(connections) == 0 {
			return nil, c, errors.New("至少配置一个微信服务商接入身份")
		}
		for _, connection := range connections {
			if _, exists := registry[connection.ID]; exists {
				return nil, c, errors.New("微信接入身份 ID 重复")
			}
			adapter, err := wechat_partner.New(ctx, connection)
			if err != nil {
				return nil, c, err
			}
			registry[connection.ID] = adapter
		}
	}
	virtual, err := hub.LoadVirtualPayments(os.Getenv("WECHAT_VIRTUAL_CONNECTIONS_FILE"))
	if err != nil {
		return nil, c, err
	}
	if virtual != nil && c.Provider != "wechat" {
		return nil, c, errors.New("模拟渠道不能配置真实微信虚拟支付")
	}
	success = true
	return &hub.Service{Virtual: virtual, Store: s, Vault: vault, Providers: registry, Environment: c.Environment, NotifyBaseURL: c.NotifyBaseURL, RefundFunding: c.RefundFunding}, c, nil
}
