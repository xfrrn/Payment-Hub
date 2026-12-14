package hub

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"payment-hub/internal/security"
)

type virtualTransport func(*http.Request) (*http.Response, error)

func (f virtualTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestScopedVirtualPayments(t *testing.T) {
	f := setup(t)
	h, app := f.h, f.app.ID
	env := 0
	c := VirtualConnection{ApplicationID: app, AppID: "wx0000000000000002", Environment: &env, OfferID: "777", AppKey: "isolated-virtual-pay-key"}
	temp := filepath.Join(t.TempDir(), "virtual.json")
	write := func(list []VirtualConnection) {
		b, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(temp, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write([]VirtualConnection{c, c})
	if _, err := LoadVirtualPayments(temp); err == nil {
		t.Fatal("duplicate grant accepted")
	}
	incomplete := c
	incomplete.Environment = nil
	write([]VirtualConnection{incomplete})
	if _, err := LoadVirtualPayments(temp); err == nil {
		t.Fatal("missing environment defaulted to production")
	}
	write([]VirtualConnection{c})
	v, err := LoadVirtualPayments(temp)
	if err != nil {
		t.Fatal(err)
	}
	h.Virtual = v
	ctx := context.Background()
	in := VirtualRequest{AppID: c.AppID, OfferID: c.OfferID, ProductID: "course_1", TradeNo: strings.Repeat("a", 32), Price: 1290}
	if _, err = h.VirtualPayment(ctx, "other", "launch", in); err == nil {
		t.Fatal("unrelated app granted")
	}
	sandbox := in
	sandbox.Environment = 1
	if _, err = h.VirtualPayment(ctx, app, "launch", sandbox); err == nil {
		t.Fatal("production grant accepted for sandbox")
	}
	launch, err := h.VirtualPayment(ctx, app, "launch", in)
	if err != nil || launch.PaySig != virtualSignature(c.AppKey, "requestVirtualPayment&"+launch.SignData) || !strings.Contains(launch.SignData, `"goodsPrice":1290`) {
		t.Fatal("launch failed", err)
	}
	changed := in
	changed.Price++
	if _, err = h.VirtualPayment(ctx, app, "launch", changed); err == nil {
		t.Fatal("altered prior order")
	}
	secret, err := h.Vault.Open(f.app.WebhookSecret, app)
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte("payment-hub/xpay/v1\x00" + secret))
	vault, err := security.NewVault(base64.StdEncoding.EncodeToString(key[:]))
	if err != nil {
		t.Fatal(err)
	}
	seal := func(op string, at time.Time) string {
		raw, _ := json.Marshal(virtualSession{Token: "ephemeral-token", OpenID: "test-user", Timestamp: at.Unix()})
		b, err := vault.Seal(string(raw), app+":"+op+":"+in.AppID+":"+in.TradeNo+":0")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	delivered := 0
	fee := 1290
	v.client.Transport = virtualTransport(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		q := req.URL.Query()
		if req.URL.Host != "api.weixin.qq.com" || q.Get("access_token") != "ephemeral-token" || q.Get("pay_sig") != virtualSignature(c.AppKey, req.URL.Path+"&"+string(raw)) {
			t.Fatal("unexpected channel signature")
		}
		body := ""
		switch req.URL.Path {
		case "/xpay/query_order":
			if !strings.Contains(string(raw), "test-user") {
				t.Fatal("missing account")
			}
			body = fmt.Sprintf(`{"errcode":0,"order":{"order_id":"%s","wx_order_id":"confirmed","status":2,"order_type":7,"paid_fee":%d,"paid_time":1800000000}}`, in.TradeNo, fee)
		case "/xpay/notify_provide_goods":
			delivered++
			body = `{"errcode":0}`
		default:
			t.Fatal("unexpected channel operation")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	in.Credential = seal("query", time.Now().Add(-2*time.Minute))
	if _, err = h.VirtualPayment(ctx, app, "query", in); err == nil {
		t.Fatal("expired authorization")
	}
	in.Credential = seal("query", time.Now())
	if _, err = h.VirtualPayment(ctx, app, "deliver", in); err == nil {
		t.Fatal("used query grant to deliver")
	}
	result, err := h.VirtualPayment(ctx, app, "query", in)
	if err != nil || result.Order == nil || result.Order.PaidFee != 1290 {
		t.Fatal("query", err)
	}
	in.Credential = seal("deliver", time.Now())
	fee = 1
	if _, err = h.VirtualPayment(ctx, app, "deliver", in); err == nil || delivered != 0 {
		t.Fatal("wrong amount accepted")
	}
	fee = 1290
	result, err = h.VirtualPayment(ctx, app, "deliver", in)
	if err != nil || !result.Delivered || delivered != 1 {
		t.Fatal("delivery", err)
	}
}
