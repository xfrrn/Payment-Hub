package config

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// ProviderDisabled is an explicit, pre-activation state. It never simulates a channel.
const ProviderDisabled = "disabled"

type Config struct {
	SSO                   AdminSSO
	DatabaseURL           string
	HTTPAddr              string
	Environment           string
	Provider              string
	AdminToken            string
	ConfirmationToken     string
	MasterKey             string
	NotifyBaseURL         string
	WechatConnectionsFile string
	WebDir                string
	RefundFunding         string
}

func ReadEnv() error {
	file, err := os.Open(".env")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return errors.New(".env 必须使用 KEY=value 格式")
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			value = value[1 : len(value)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err = os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func Load() (Config, error) {
	if err := ReadEnv(); err != nil {
		return Config{}, err
	}
	c := Config{DatabaseURL: os.Getenv("DATABASE_URL"), HTTPAddr: env("HTTP_ADDR", "127.0.0.1:18080"), Environment: env("HUB_ENV", "development"), Provider: env("PAYMENT_PROVIDER", "mock"), AdminToken: os.Getenv("ADMIN_TOKEN"), ConfirmationToken: os.Getenv("ADMIN_CONFIRMATION_TOKEN"), MasterKey: os.Getenv("HUB_MASTER_KEY"), NotifyBaseURL: strings.TrimRight(env("NOTIFY_BASE_URL", "http://127.0.0.1:18080"), "/"), WechatConnectionsFile: os.Getenv("WECHAT_CONNECTIONS_FILE"), WebDir: env("WEB_DIR", "web/admin/dist"), RefundFunding: os.Getenv("REFUND_FUNDING")}
	if c.DatabaseURL == "" {
		return c, errors.New("请配置 DATABASE_URL")
	}
	if c.Environment != "development" && c.Environment != "test" && c.Environment != "production" {
		return c, errors.New("HUB_ENV 必须为 development、test 或 production")
	}
	if len(c.AdminToken) < 32 || len(c.ConfirmationToken) < 32 || c.AdminToken == c.ConfirmationToken {
		return c, errors.New("管理 API 和敏感操作确认令牌必须分别配置，至少 32 字节且不能相同")
	}
	if c.MasterKey == "" {
		return c, errors.New("请配置 HUB_MASTER_KEY")
	}
	if c.Provider != "mock" && c.Provider != "wechat" && c.Provider != ProviderDisabled {
		return c, errors.New("PAYMENT_PROVIDER 必须为 disabled、mock 或 wechat")
	}
	if c.Provider == ProviderDisabled && (c.WechatConnectionsFile != "" || os.Getenv("WECHAT_VIRTUAL_CONNECTIONS_FILE") != "") {
		return c, errors.New("支付未启用时请留空微信及虚拟支付连接文件配置")
	}
	if c.Environment == "production" && c.Provider == "mock" {
		return c, errors.New("生产环境禁止启用 Mock 渠道")
	}
	if c.Provider == "wechat" && c.WechatConnectionsFile == "" {
		return c, errors.New("微信模式须配置 WECHAT_CONNECTIONS_FILE，凭证文件不得提交到版本库")
	}
	u, err := url.Parse(c.NotifyBaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, errors.New("NOTIFY_BASE_URL 不合法")
	}
	if (c.Provider == "wechat" || c.Environment == "production") && u.Scheme != "https" {
		return c, errors.New("生产环境和真实微信回调地址必须使用 HTTPS")
	}
	if c.SSO, err = c.adminSSO(os.Getenv); err != nil {
		return c, err
	}
	if c.RefundFunding != "" && c.RefundFunding != "AVAILABLE" {
		return c, fmt.Errorf("REFUND_FUNDING 仅支持留空自动处理，或为已确认的旧资金流商户指定 AVAILABLE")
	}
	return c, nil
}
