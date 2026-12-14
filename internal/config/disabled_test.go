package config

import (
	"strings"
	"testing"
)

func TestDisabledProductionRequiresExplicitConfiguration(t *testing.T) {
	t.Setenv("HUB_ENV", "production")
	t.Setenv("PAYMENT_PROVIDER", ProviderDisabled)
	t.Setenv("DATABASE_URL", "postgres://localhost/isolated")
	t.Setenv("ADMIN_TOKEN", strings.Repeat("a", 40))
	t.Setenv("ADMIN_CONFIRMATION_TOKEN", strings.Repeat("b", 40))
	t.Setenv("HUB_MASTER_KEY", strings.Repeat("x", 44))
	t.Setenv("NOTIFY_BASE_URL", "https://pay.example.test")
	t.Setenv("REFUND_FUNDING", "")
	t.Setenv("WECHAT_CONNECTIONS_FILE", "")
	t.Setenv("WECHAT_VIRTUAL_CONNECTIONS_FILE", "")
	c, err := Load()
	if err != nil || c.Provider != ProviderDisabled || c.Environment != "production" {
		t.Fatal("explicit production configuration", err)
	}
	for _, item := range []struct{ key, value string }{
		{"PAYMENT_PROVIDER", ""},
		{"PAYMENT_PROVIDER", "mock"},
		{"PAYMENT_PROVIDER", "wechat"},
		{"PAYMENT_PROVIDER", "unknown"},
		{"WECHAT_CONNECTIONS_FILE", "unexpected.json"},
		{"WECHAT_VIRTUAL_CONNECTIONS_FILE", "unexpected.json"},
		{"NOTIFY_BASE_URL", "http://pay.example.test"},
	} {
		t.Run(item.key+"="+item.value, func(t *testing.T) {
			t.Setenv(item.key, item.value)
			if _, err := Load(); err == nil {
				t.Fatal("unsafe channel configuration accepted")
			}
		})
	}
}
