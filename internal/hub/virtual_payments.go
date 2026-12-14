package hub

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

// XPay uses mini-program specific offers and keys, never the ordinary JSAPI
// merchant binding. Each deployment grant belongs to exactly one Hub app.
type VirtualConnection struct {
	ApplicationID string `json:"application_id"`
	AppID         string `json:"app_id"`
	Environment   *int   `json:"env"`
	OfferID       string `json:"offer_id"`
	AppKey        string `json:"app_key"`
}

type VirtualPayments struct {
	grants map[string]VirtualConnection
	client *http.Client
}

var virtualID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var tradeID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func LoadVirtualPayments(file string) (*VirtualPayments, error) {
	if file == "" {
		return nil, nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.New("无法读取虚拟支付渠道配置")
	}
	var list []VirtualConnection
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&list); err != nil || len(list) == 0 || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return nil, errors.New("虚拟支付渠道配置格式无效")
	}
	v := &VirtualPayments{grants: map[string]VirtualConnection{}, client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, c := range list {
		if !virtualID.MatchString(c.ApplicationID) || !appIDPattern.MatchString(c.AppID) || !virtualID.MatchString(c.OfferID) || c.Environment == nil || *c.Environment < 0 || *c.Environment > 1 ||
			len(c.AppKey) < 16 || len(c.AppKey) > 256 || strings.ContainsAny(c.AppKey, " \r\n\t") || v.grants[c.AppID].AppID != "" {
			return nil, errors.New("虚拟支付授权缺失或小程序重复")
		}
		v.grants[c.AppID] = c
	}
	return v, nil
}

type VirtualRequest struct {
	AppID       string `json:"app_id"`
	OfferID     string `json:"offer_id"`
	Environment int    `json:"env"`
	ProductID   string `json:"product_id"`
	TradeNo     string `json:"order_id"`
	Price       int64  `json:"price_fen"`
	Credential  string `json:"credential,omitempty"`
}

type virtualEvidence struct {
	OrderID      string `json:"order_id"`
	ChannelOrder string `json:"wx_order_id"`
	Status       int    `json:"status"`
	OrderType    int    `json:"order_type"`
	PaidFee      int64  `json:"paid_fee"`
	PaidTime     int64  `json:"paid_time"`
}

type VirtualResult struct {
	SignData  string           `json:"sign_data,omitempty"`
	PaySig    string           `json:"pay_sig,omitempty"`
	Order     *virtualEvidence `json:"order,omitempty"`
	Delivered bool             `json:"delivered,omitempty"`
}

func virtualSignature(key, raw string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(raw))
	return hex.EncodeToString(mac.Sum(nil))
}

var virtualUnavailable = &Error{502, "微信虚拟支付结果暂不可核实"}

func (v *VirtualPayments) call(ctx context.Context, c VirtualConnection, token, path string, input any) (*virtualEvidence, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, virtualUnavailable
	}
	// Official server protocol only. Never propagate a URL, raw response or transport error.
	params := url.Values{"access_token": {token}, "pay_sig": {virtualSignature(c.AppKey, path+"&"+string(body))}}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.weixin.qq.com"+path+"?"+params.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, virtualUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, virtualUnavailable
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (32<<10)+1))
	var result struct {
		ErrorCode *int             `json:"errcode"`
		Order     *virtualEvidence `json:"order"`
	}
	if err != nil || len(raw) > 32<<10 || resp.StatusCode != 200 || json.Unmarshal(raw, &result) != nil || result.ErrorCode == nil || *result.ErrorCode != 0 {
		return nil, virtualUnavailable
	}
	return result.Order, nil
}

type virtualSession struct {
	Token     string `json:"token"`
	OpenID    string `json:"openid"`
	Timestamp int64  `json:"timestamp"`
}

func (h *Service) virtualSession(ctx context.Context, app, operation string, in VirtualRequest) (virtualSession, error) {
	var auth virtualSession
	a, err := store.App(ctx, h.Store.Pool, app)
	if err != nil {
		return auth, err
	}
	secret, err := h.Vault.Open(a.WebhookSecret, app)
	if err != nil {
		return auth, Forbidden
	}
	key := sha256.Sum256([]byte("payment-hub/xpay/v1\x00" + secret))
	vault, err := security.NewVault(base64.StdEncoding.EncodeToString(key[:]))
	if err != nil {
		return auth, err
	}
	raw, err := vault.Open(in.Credential, fmt.Sprintf("%s:%s:%s:%s:%d", app, operation, in.AppID, in.TradeNo, in.Environment))
	now := time.Now().Unix()
	if err != nil || json.Unmarshal([]byte(raw), &auth) != nil || auth.Timestamp < now-60 || auth.Timestamp > now+60 || len(auth.Token) == 0 || len(auth.Token) > 4096 || auth.OpenID == "" || len(auth.OpenID) > 128 {
		return virtualSession{}, Forbidden
	}
	return auth, nil
}

func (h *Service) VirtualPayment(ctx context.Context, app, operation string, in VirtualRequest) (VirtualResult, error) {
	var out VirtualResult
	v := h.Virtual
	if v == nil {
		return out, Forbidden
	}
	c, ok := v.grants[in.AppID]
	if !ok || app != c.ApplicationID || in.OfferID != c.OfferID || in.Environment != *c.Environment {
		return out, Forbidden
	}
	if !tradeID.MatchString(in.TradeNo) || !virtualID.MatchString(in.ProductID) || in.Price < 1 || in.Price > 100000000 {
		return out, Bad("虚拟支付订单参数无效")
	}
	if operation != "launch" && operation != "query" && operation != "deliver" {
		return out, Bad("虚拟支付操作无效")
	}
	var auth virtualSession
	if operation != "launch" {
		var err error
		auth, err = h.virtualSession(ctx, app, operation, in)
		if err != nil {
			return out, err
		}
	}
	in.Credential = ""
	// Reserve the same immutable facts also for historical orders first seen on query.
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		key := "xpay:" + in.TradeNo
		hash, id, err := idem(ctx, tx, app, key, in)
		if err != nil || id != "" {
			return err
		}
		if err = saveIdem(ctx, tx, app, key, hash, in.TradeNo); err != nil {
			return err
		}
		return store.Audit(ctx, tx, app, "virtual.order_registered", in.TradeNo, map[string]any{"app_id": in.AppID, "env": in.Environment, "amount": in.Price})
	})
	if err != nil {
		return out, err
	}
	if operation == "launch" {
		data, err := json.Marshal(map[string]any{"offerId": c.OfferID, "buyQuantity": 1, "env": in.Environment, "currencyType": "CNY", "productId": in.ProductID, "goodsPrice": in.Price, "outTradeNo": in.TradeNo})
		if err != nil {
			return out, err
		}
		out.SignData = string(data)
		out.PaySig = virtualSignature(c.AppKey, "requestVirtualPayment&"+out.SignData)
		return out, nil
	}
	order, err := v.call(ctx, c, auth.Token, "/xpay/query_order", map[string]any{"openid": auth.OpenID, "order_id": in.TradeNo, "env": in.Environment})
	if err != nil || order == nil || order.OrderID != in.TradeNo {
		return out, virtualUnavailable
	}
	paid := order.Status >= 2 && order.Status <= 4
	if paid && (order.PaidFee != in.Price || order.PaidTime <= 0 || order.ChannelOrder == "" || (order.OrderType != 0 && order.OrderType != 7)) {
		return out, Conflict("虚拟支付凭据不匹配")
	}
	if operation == "query" {
		out.Order = order
		return out, nil
	}
	if !paid {
		return out, Conflict("虚拟支付订单未确认付款")
	}
	if order.Status != 4 {
		if _, err = v.call(ctx, c, auth.Token, "/xpay/notify_provide_goods", map[string]any{"order_id": in.TradeNo, "env": in.Environment}); err != nil {
			return out, err
		}
	}
	out.Delivered = true
	return out, nil
}
