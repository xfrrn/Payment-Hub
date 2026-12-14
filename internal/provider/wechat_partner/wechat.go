package wechat_partner

import (
	"context"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wechatpay-apiv3/wechatpay-go/core"
	"github.com/wechatpay-apiv3/wechatpay-go/core/auth/validators"
	"github.com/wechatpay-apiv3/wechatpay-go/core/auth/verifiers"
	"github.com/wechatpay-apiv3/wechatpay-go/core/notify"
	"github.com/wechatpay-apiv3/wechatpay-go/core/option"
	"github.com/wechatpay-apiv3/wechatpay-go/utils"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
)

const apiBase = "https://api.mch.weixin.qq.com"

type Config struct {
	ID                string `json:"id"`
	SPMchID           string `json:"sp_mchid"`
	SPAppID           string `json:"sp_appid"`
	CertificateSerial string `json:"certificate_serial"`
	PrivateKeyPath    string `json:"private_key_path"`
	PublicKeyID       string `json:"public_key_id"`
	PublicKeyPath     string `json:"public_key_path"`
	APIV3Key          string `json:"api_v3_key"`
}

type Wechat struct {
	cfg       Config
	client    *core.Client
	publicKey *rsa.PublicKey
	notify    *notify.Handler
}

func New(ctx context.Context, c Config) (*Wechat, error) {
	if c.ID == "" || c.SPMchID == "" || c.SPAppID == "" || c.CertificateSerial == "" || len(c.APIV3Key) != 32 || c.PublicKeyID == "" {
		return nil, errors.New("微信服务商配置不完整")
	}
	key, err := utils.LoadPrivateKeyWithPath(c.PrivateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("load merchant key: %w", err)
	}
	pub, err := utils.LoadPublicKeyWithPath(c.PublicKeyPath)
	if err != nil {
		return nil, fmt.Errorf("load Wechat Pay public key: %w", err)
	}
	httpClient := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("WeChat redirect rejected") }}
	client, err := core.NewClient(ctx, option.WithWechatPayPublicKeyAuthCipher(c.SPMchID, c.CertificateSerial, key, c.PublicKeyID, pub), option.WithHTTPClient(httpClient))
	if err != nil {
		return nil, err
	}
	handler, err := notify.NewRSANotifyHandler(c.APIV3Key, verifiers.NewSHA256WithRSAPubkeyVerifier(c.PublicKeyID, *pub))
	if err != nil {
		return nil, err
	}
	return &Wechat{c, client, pub, handler}, nil
}

func (w *Wechat) Binding() domain.Binding {
	return domain.Binding{ConnectionID: w.cfg.ID, Provider: "wechat_partner", SPMchID: w.cfg.SPMchID, SPAppID: w.cfg.SPAppID}
}

func (w *Wechat) call(ctx context.Context, method, path string, query url.Values, body any, sensitive bool) (json.RawMessage, error) {
	headers := http.Header{}
	if sensitive {
		headers.Set("Wechatpay-Serial", w.cfg.PublicKeyID)
	}
	r, err := w.client.Request(ctx, method, apiBase+path, headers, query, body, "application/json")
	if err != nil {
		var api *core.APIError
		if errors.As(err, &api) {
			if strings.HasPrefix(path, applymentPath) {
				switch api.Code {
				case "APPLYMENT_NOT_EXIST", "APPLYMENT_NOTEXIST":
					return nil, provider.ErrNotFound
				case "PARAM_ERROR", "INVALID_REQUEST":
					return nil, provider.ErrInvalidApplication
				}
			}
			switch api.Code {
			case "NO_STATEMENT_EXIST", "NO_STATEMENT_EXISTS":
				return nil, provider.ErrNoStatement
			case "ORDER_NOT_EXIST", "ORDER_NOT_EXISTS", "RESOURCE_NOT_EXISTS", "RESOURCE_NOT_EXIST", "REFUND_NOT_EXIST":
				return nil, provider.ErrNotFound
			}
			return nil, fmt.Errorf("WeChat HTTP %d %s", api.StatusCode, api.Code)
		}
		return nil, fmt.Errorf("WeChat transport or signature validation: %T", err)
	}
	defer r.Response.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Response.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		b = []byte(`{}`)
	}
	if !json.Valid(b) {
		return nil, errors.New("WeChat response is not JSON")
	}
	return b, nil
}

func baseResult(r provider.Request, b json.RawMessage) provider.Result {
	return provider.Result{Status: domain.Processing, Amount: r.Amount, Total: r.Total, Currency: "CNY", SPMchID: r.Snapshot.Binding.SPMchID, SubMchID: r.Snapshot.Binding.SubMchID, SPAppID: r.Snapshot.Binding.SPAppID, SubAppID: r.Snapshot.Binding.SubAppID, TransactionID: r.TransactionID, Evidence: b, OccurredAt: time.Now().UTC()}
}

func (w *Wechat) Submit(ctx context.Context, r provider.Request) (provider.Result, error) {
	s := r.Snapshot
	b := s.Binding
	switch r.Kind {
	case domain.Pay:
		body := map[string]any{"sp_appid": b.SPAppID, "sp_mchid": b.SPMchID, "sub_appid": b.SubAppID, "sub_mchid": b.SubMchID, "description": r.Description, "out_trade_no": r.Number, "time_expire": r.ExpiresAt.Format(time.RFC3339), "notify_url": s.NotifyURL, "amount": map[string]any{"total": r.Total, "currency": "CNY"}, "settle_info": map[string]bool{"profit_sharing": s.Agreement.Mode == "REQUIRED_SPLIT"}}
		path := "/v3/pay/partner/transactions/native"
		if r.Scene == "JSAPI" {
			path = "/v3/pay/partner/transactions/jsapi"
			body["payer"] = map[string]string{"sub_openid": r.OpenID}
		}
		data, err := w.call(ctx, http.MethodPost, path, nil, body, false)
		if err != nil {
			return provider.Result{}, err
		}
		var prepay struct {
			PrepayID string `json:"prepay_id"`
			CodeURL  string `json:"code_url"`
		}
		if err = json.Unmarshal(data, &prepay); err != nil {
			return provider.Result{}, err
		}
		result := baseResult(r, data)
		if r.Scene == "JSAPI" {
			if prepay.PrepayID == "" {
				return result, errors.New("prepay_id missing")
			}
			nonce, err := utils.GenerateNonce()
			if err != nil {
				return result, err
			}
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			pkg := "prepay_id=" + prepay.PrepayID
			signature, err := w.client.Sign(ctx, b.SubAppID+"\n"+ts+"\n"+nonce+"\n"+pkg+"\n")
			if err != nil {
				return result, err
			}
			result.Launch, err = json.Marshal(map[string]string{"appId": b.SubAppID, "timeStamp": ts, "nonceStr": nonce, "package": pkg, "signType": "RSA", "paySign": signature.Signature})
			if err != nil {
				return result, err
			}
		} else {
			if prepay.CodeURL == "" {
				return result, errors.New("code_url missing")
			}
			result.Launch, _ = json.Marshal(map[string]string{"code_url": prepay.CodeURL})
		}
		return result, nil
	case domain.Refund:
		body := map[string]any{"sub_mchid": b.SubMchID, "out_trade_no": r.PaymentNumber, "out_refund_no": r.Number, "reason": r.Description, "notify_url": s.NotifyURL, "amount": map[string]any{"refund": r.Amount, "total": r.Total, "currency": "CNY"}}
		if r.FundsAccount != "" {
			body["funds_account"] = r.FundsAccount
		}
		data, err := w.call(ctx, http.MethodPost, "/v3/refund/domestic/refunds", nil, body, false)
		if err != nil {
			return provider.Result{}, err
		}
		return parseRefund(r, data)
	case domain.Split:
		if err := w.checkSplitCapacity(ctx, r); err != nil {
			return provider.Result{}, &provider.NotSubmitted{Err: err}
		}
		name, err := utils.EncryptOAEPWithPublicKey(s.Agreement.ReceiverName, w.publicKey)
		if err != nil {
			return provider.Result{}, err
		}
		body := map[string]any{"sub_mchid": b.SubMchID, "appid": b.SPAppID, "sub_appid": b.SubAppID, "transaction_id": r.TransactionID, "out_order_no": r.Number, "unfreeze_unsplit": false, "receivers": []any{map[string]any{"type": "MERCHANT_ID", "account": s.Agreement.ReceiverAccount, "name": name, "amount": r.Amount, "description": r.Description}}}
		data, err := w.call(ctx, http.MethodPost, "/v3/profitsharing/orders", nil, body, true)
		if err != nil {
			return provider.Result{}, err
		}
		return parseSharing(r, data)
	case domain.Return:
		body := map[string]any{"sub_mchid": b.SubMchID, "out_order_no": r.OriginalSplitNo, "out_return_no": r.Number, "return_mchid": s.Agreement.ReceiverAccount, "amount": r.Amount, "description": r.Description}
		data, err := w.call(ctx, http.MethodPost, "/v3/profitsharing/return-orders", nil, body, false)
		if err != nil {
			return provider.Result{}, err
		}
		return parseReturn(r, data)
	case domain.Unfreeze:
		body := map[string]any{"sub_mchid": b.SubMchID, "transaction_id": r.TransactionID, "out_order_no": r.Number, "description": "解冻商家剩余资金"}
		data, err := w.call(ctx, http.MethodPost, "/v3/profitsharing/orders/unfreeze", nil, body, false)
		if err != nil {
			return provider.Result{}, err
		}
		return parseSharing(r, data)
	case domain.Close:
		payment, err := w.queryPay(ctx, r)
		if err != nil {
			return provider.Result{}, err
		}
		if payment.Status == domain.Succeeded {
			return closePaid(r, payment), nil
		}
		if payment.Status == domain.Closed {
			result := baseResult(r, payment.Evidence)
			result.Status = domain.Succeeded
			return result, nil
		}
		data, err := w.call(ctx, http.MethodPost, "/v3/pay/partner/transactions/out-trade-no/"+url.PathEscape(r.PaymentNumber)+"/close", nil, map[string]string{"sp_mchid": b.SPMchID, "sub_mchid": b.SubMchID}, false)
		if err != nil {
			return provider.Result{}, err
		}
		return baseResult(r, data), nil
	}
	return provider.Result{}, errors.New("unsupported WeChat operation")
}

func (w *Wechat) Query(ctx context.Context, r provider.Request) (provider.Result, error) {
	b := r.Snapshot.Binding
	q := url.Values{"sub_mchid": {b.SubMchID}}
	switch r.Kind {
	case domain.Pay:
		return w.queryPay(ctx, r)
	case domain.Refund:
		data, err := w.call(ctx, http.MethodGet, "/v3/refund/domestic/refunds/"+url.PathEscape(r.Number), q, nil, false)
		if err != nil {
			return provider.Result{}, err
		}
		return parseRefund(r, data)
	case domain.Split, domain.Unfreeze:
		q.Set("transaction_id", r.TransactionID)
		data, err := w.call(ctx, http.MethodGet, "/v3/profitsharing/orders/"+url.PathEscape(r.Number), q, nil, false)
		if err != nil {
			return provider.Result{}, err
		}
		return parseSharing(r, data)
	case domain.Return:
		q.Set("out_order_no", r.OriginalSplitNo)
		data, err := w.call(ctx, http.MethodGet, "/v3/profitsharing/return-orders/"+url.PathEscape(r.Number), q, nil, false)
		if err != nil {
			return provider.Result{}, err
		}
		return parseReturn(r, data)
	case domain.Close:
		p, err := w.queryPay(ctx, r)
		if err != nil {
			return provider.Result{}, err
		}
		if p.Status == domain.Succeeded {
			return closePaid(r, p), nil
		}
		result := baseResult(r, p.Evidence)
		if p.Status == domain.Closed {
			result.Status = domain.Succeeded
		} else {
			return provider.Result{}, provider.ErrNotFound
		}
		return result, nil
	}
	return provider.Result{}, errors.New("unsupported WeChat query")
}

func closePaid(r provider.Request, p provider.Result) provider.Result {
	p.Status = domain.Failed
	p.Reason = "PAYMENT_ALREADY_SUCCEEDED"
	p.Amount = r.Amount
	return p
}

type payWire struct {
	SPMchID       string    `json:"sp_mchid"`
	SubMchID      string    `json:"sub_mchid"`
	SPAppID       string    `json:"sp_appid"`
	SubAppID      string    `json:"sub_appid"`
	TransactionID string    `json:"transaction_id"`
	OutTradeNo    string    `json:"out_trade_no"`
	TradeState    string    `json:"trade_state"`
	SuccessTime   time.Time `json:"success_time"`
	Amount        struct {
		Total    int64  `json:"total"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

func parsePay(data json.RawMessage) (provider.Result, string, error) {
	var p payWire
	if err := json.Unmarshal(data, &p); err != nil {
		return provider.Result{}, "", err
	}
	if p.Amount.Currency == "" {
		p.Amount.Currency = "CNY"
	}
	r := provider.Result{Status: domain.Processing, Amount: p.Amount.Total, Total: p.Amount.Total, Currency: p.Amount.Currency, SPMchID: p.SPMchID, SubMchID: p.SubMchID, SPAppID: p.SPAppID, SubAppID: p.SubAppID, TransactionID: p.TransactionID, Evidence: data, OccurredAt: p.SuccessTime}
	switch p.TradeState {
	case "SUCCESS", "REFUND":
		r.Status = domain.Succeeded
	case "CLOSED", "REVOKED", "PAYERROR":
		r.Status = domain.Closed
	}
	return r, p.OutTradeNo, nil
}

func (w *Wechat) queryPay(ctx context.Context, r provider.Request) (provider.Result, error) {
	b := r.Snapshot.Binding
	data, err := w.call(ctx, http.MethodGet, "/v3/pay/partner/transactions/out-trade-no/"+url.PathEscape(r.PaymentNumber), url.Values{"sp_mchid": {b.SPMchID}, "sub_mchid": {b.SubMchID}}, nil, false)
	if err != nil {
		return provider.Result{}, err
	}
	result, number, err := parsePay(data)
	if err != nil {
		return result, err
	}
	if number != r.PaymentNumber {
		return result, errors.New("WeChat payment number mismatch")
	}
	return result, nil
}

type refundWire struct {
	SubMchID      string    `json:"sub_mchid"`
	MchID         string    `json:"mchid"`
	SPMchID       string    `json:"sp_mchid"`
	OutRefundNo   string    `json:"out_refund_no"`
	OutTradeNo    string    `json:"out_trade_no"`
	TransactionID string    `json:"transaction_id"`
	Status        string    `json:"status"`
	RefundStatus  string    `json:"refund_status"`
	SuccessTime   time.Time `json:"success_time"`
	Amount        struct {
		Total    int64  `json:"total"`
		Refund   int64  `json:"refund"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

func parseRefund(r provider.Request, data json.RawMessage) (provider.Result, error) {
	var p refundWire
	if err := json.Unmarshal(data, &p); err != nil {
		return provider.Result{}, err
	}
	if p.OutRefundNo != r.Number || p.OutTradeNo != r.PaymentNumber {
		return provider.Result{}, errors.New("WeChat refund reference mismatch")
	}
	result := baseResult(r, data)
	result.Amount = p.Amount.Refund
	result.Total = p.Amount.Total
	result.TransactionID = p.TransactionID
	result.OccurredAt = p.SuccessTime
	if p.Amount.Currency != "" {
		result.Currency = p.Amount.Currency
	}
	if p.SubMchID != "" {
		result.SubMchID = p.SubMchID
	}
	if p.MchID != "" {
		result.SPMchID = p.MchID
	}
	if p.SPMchID != "" {
		result.SPMchID = p.SPMchID
	}
	status := p.Status
	if status == "" {
		status = p.RefundStatus
	}
	switch status {
	case "SUCCESS":
		result.Status = domain.Succeeded
	case "CLOSED":
		result.Status = domain.Closed
	case "ABNORMAL":
		result.Reason = "退款异常，请通过微信支付原退款单处理，保留金额预占"
	}
	return result, nil
}

func parseSharing(r provider.Request, data json.RawMessage) (provider.Result, error) {
	var p struct {
		SubMchID      string `json:"sub_mchid"`
		TransactionID string `json:"transaction_id"`
		OutOrderNo    string `json:"out_order_no"`
		State         string `json:"state"`
		Receivers     []struct {
			Type       string    `json:"type"`
			Account    string    `json:"account"`
			Amount     int64     `json:"amount"`
			Result     string    `json:"result"`
			FailReason string    `json:"fail_reason"`
			FinishTime time.Time `json:"finish_time"`
		} `json:"receivers"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return provider.Result{}, err
	}
	if p.SubMchID != r.Snapshot.Binding.SubMchID || p.OutOrderNo != r.Number || p.TransactionID != r.TransactionID {
		return provider.Result{}, errors.New("WeChat sharing reference mismatch")
	}
	result := baseResult(r, data)
	if r.Kind == domain.Unfreeze {
		if p.State == "FINISHED" {
			result.Status = domain.Succeeded
		}
		return result, nil
	}
	for _, receiver := range p.Receivers {
		if receiver.Type == "MERCHANT_ID" && receiver.Account == r.Snapshot.Agreement.ReceiverAccount {
			if receiver.Amount != r.Amount {
				return result, errors.New("WeChat receiver amount mismatch")
			}
			if receiver.Result == "SUCCESS" {
				result.Status = domain.Succeeded
				result.OccurredAt = receiver.FinishTime
			} else if receiver.Result == "CLOSED" || receiver.Result == "FAIL" || receiver.Result == "FAILED" {
				result.Status = domain.Failed
				result.Reason = receiver.FailReason
			}
			return result, nil
		}
	}
	if p.State == "FINISHED" {
		return provider.Result{}, errors.New("分账单未返回目标接收方结果，必须继续查询原单")
	}
	return result, nil
}

func parseReturn(r provider.Request, data json.RawMessage) (provider.Result, error) {
	var p struct {
		SubMchID    string    `json:"sub_mchid"`
		OutReturnNo string    `json:"out_return_no"`
		OutOrderNo  string    `json:"out_order_no"`
		ReturnMchID string    `json:"return_mchid"`
		Amount      int64     `json:"amount"`
		Result      string    `json:"result"`
		FailReason  string    `json:"fail_reason"`
		FinishTime  time.Time `json:"finish_time"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return provider.Result{}, err
	}
	if p.SubMchID != r.Snapshot.Binding.SubMchID || p.OutReturnNo != r.Number || p.OutOrderNo != r.OriginalSplitNo || p.ReturnMchID != r.Snapshot.Agreement.ReceiverAccount {
		return provider.Result{}, errors.New("WeChat return reference mismatch")
	}
	result := baseResult(r, data)
	result.Amount = p.Amount
	switch p.Result {
	case "SUCCESS":
		result.Status = domain.Succeeded
		result.OccurredAt = p.FinishTime
	case "FAILED":
		result.Status = domain.Failed
		result.Reason = p.FailReason
	}
	return result, nil
}

func (w *Wechat) Verify(ctx context.Context, m domain.Merchant, a domain.Agreement) (provider.Verification, error) {
	b := m.Binding
	data, err := w.call(ctx, http.MethodGet, "/v3/profitsharing/merchant-configs/"+url.PathEscape(b.SubMchID), nil, nil, false)
	if err != nil {
		return provider.Verification{}, err
	}
	var ratio struct {
		SubMchID string `json:"sub_mchid"`
		MaxRatio int64  `json:"max_ratio"`
	}
	if err = json.Unmarshal(data, &ratio); err != nil {
		return provider.Verification{}, err
	}
	if ratio.SubMchID != b.SubMchID || ratio.MaxRatio < 0 || ratio.MaxRatio > 10000 {
		return provider.Verification{}, errors.New("invalid merchant ratio evidence")
	}
	name, err := utils.EncryptOAEPWithPublicKey(a.ReceiverName, w.publicKey)
	if err != nil {
		return provider.Verification{}, err
	}
	receiver, err := w.call(ctx, http.MethodPost, "/v3/profitsharing/receivers/add", nil, map[string]string{"sub_mchid": b.SubMchID, "appid": b.SPAppID, "sub_appid": b.SubAppID, "type": "MERCHANT_ID", "account": a.ReceiverAccount, "name": name, "relation_type": "SERVICE_PROVIDER"}, true)
	if err != nil {
		return provider.Verification{}, err
	}
	var rel struct {
		SubMchID string `json:"sub_mchid"`
		Type     string `json:"type"`
		Account  string `json:"account"`
	}
	if err = json.Unmarshal(receiver, &rel); err != nil {
		return provider.Verification{}, err
	}
	if rel.SubMchID != b.SubMchID || rel.Type != "MERCHANT_ID" || rel.Account != a.ReceiverAccount {
		return provider.Verification{}, errors.New("receiver relationship mismatch")
	}
	evidence, _ := json.Marshal(map[string]json.RawMessage{"ratio": data, "receiver": receiver})
	return provider.Verification{MaxRatioBP: ratio.MaxRatio, Evidence: evidence}, nil
}

func (w *Wechat) checkSplitCapacity(ctx context.Context, r provider.Request) error {
	verification, err := w.Verify(ctx, domain.Merchant{Binding: r.Snapshot.Binding}, r.Snapshot.Agreement)
	if err != nil {
		return err
	}
	data, err := w.call(ctx, http.MethodGet, "/v3/profitsharing/transactions/"+url.PathEscape(r.TransactionID)+"/amounts", nil, nil, false)
	if err != nil {
		return err
	}
	var amount struct {
		TransactionID string `json:"transaction_id"`
		Unsplit       int64  `json:"unsplit_amount"`
	}
	if err = json.Unmarshal(data, &amount); err != nil {
		return err
	}
	// Use the current net frozen amount as the conservative cap, including channel fees and prior refunds.
	if amount.TransactionID != r.TransactionID || r.Amount > amount.Unsplit || r.Amount > amount.Unsplit*verification.MaxRatioBP/10000 {
		return errors.New("服务费超过当前净额分账上限，保留差额并等待处理")
	}
	return nil
}

func (w *Wechat) VerifyNotification(ctx context.Context, request *http.Request) (provider.Notification, error) {
	var data json.RawMessage
	envelope, err := w.notify.ParseNotifyRequest(ctx, request, &data)
	if err != nil {
		return provider.Notification{}, errors.New("微信通知验签或解密失败")
	}
	n := provider.Notification{ID: envelope.ID}
	if envelope.EventType == "TRANSACTION.SUCCESS" {
		n.Kind = domain.Pay
		n.Result, n.Number, err = parsePay(data)
		return n, err
	}
	if strings.HasPrefix(envelope.EventType, "REFUND.") {
		var p refundWire
		if err = json.Unmarshal(data, &p); err != nil {
			return n, err
		}
		// Refund notifications carry both merchant identities; match the stored request before applying.
		sp := p.SPMchID
		if sp == "" {
			sp = p.MchID
		}
		r := provider.Request{Number: p.OutRefundNo, PaymentNumber: p.OutTradeNo, Snapshot: domain.Snapshot{Binding: domain.Binding{SPMchID: sp, SubMchID: p.SubMchID}}}
		n.Kind = domain.Refund
		n.Number = p.OutRefundNo
		n.Result, err = parseRefund(r, data)
		return n, err
	}
	return n, errors.New("不支持的微信通知类型；分账与解冻通过原单查询确认")
}

func (w *Wechat) Bills(ctx context.Context, b domain.Binding, date string, includeSharing bool) (provider.Bill, error) {
	bill := provider.Bill{TradeSource: "DOWNLOADED", SharingSource: "NOT_REQUIRED", Sharing: []byte(provider.EmptySharingBill)}
	var err error
	bill.Trade, bill.TradeHash, err = w.bill(ctx, "/v3/bill/tradebill", url.Values{"bill_date": {date}, "bill_type": {"ALL"}, "sub_mchid": {b.SubMchID}})
	if errors.Is(err, provider.ErrNoStatement) {
		bill.Trade = []byte(provider.EmptyTradeBill)
		bill.TradeSource = "NO_STATEMENT_EXIST"
	} else if err != nil {
		return bill, err
	}
	if includeSharing {
		bill.SharingSource = "DOWNLOADED"
		bill.Sharing, bill.SharingHash, err = w.bill(ctx, "/v3/profitsharing/bills", url.Values{"bill_date": {date}, "sub_mchid": {b.SubMchID}})
		if errors.Is(err, provider.ErrNoStatement) {
			bill.Sharing = []byte(provider.EmptySharingBill)
			bill.SharingSource = "NO_STATEMENT_EXIST"
		} else if err != nil {
			return bill, err
		}
	}
	return bill, nil
}

func (w *Wechat) bill(ctx context.Context, path string, q url.Values) ([]byte, string, error) {
	data, err := w.call(ctx, http.MethodGet, path, q, nil, false)
	if err != nil {
		return nil, "", err
	}
	var response struct {
		DownloadURL string `json:"download_url"`
		HashType    string `json:"hash_type"`
		HashValue   string `json:"hash_value"`
	}
	if err = json.Unmarshal(data, &response); err != nil {
		return nil, "", err
	}
	u, err := url.Parse(response.DownloadURL)
	if err != nil || u.Scheme != "https" || u.Host != "api.mch.weixin.qq.com" || u.Path != "/v3/billdownload/file" || u.User != nil {
		return nil, "", errors.New("untrusted bill download URL")
	}
	// Bill downloads have no response signature. The signed bill manifest supplies the required content digest.
	client := core.NewClientWithValidator(w.client, &validators.NullValidator{})
	result, err := client.Get(ctx, u.String())
	if err != nil {
		return nil, "", errors.New("bill download failed")
	}
	defer result.Response.Body.Close()
	b, err := io.ReadAll(io.LimitReader(result.Response.Body, (32<<20)+1))
	if err != nil {
		return nil, "", err
	}
	if len(b) > 32<<20 {
		return nil, "", errors.New("bill exceeds 32 MiB")
	}
	if response.HashType != "SHA1" {
		return nil, "", errors.New("unsupported bill digest")
	}
	digest := sha1.Sum(b)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), response.HashValue) {
		return nil, "", errors.New("bill digest mismatch")
	}
	return b, response.HashValue, nil
}
