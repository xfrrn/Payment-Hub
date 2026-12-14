package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"payment-hub/internal/domain"
	"time"
)

var ErrNotFound = errors.New("channel operation not found")
var ErrNoStatement = errors.New("channel has not issued a statement")

const EmptyTradeBill = "特约商户号,商户订单号,交易状态,货币种类,订单金额,申请退款金额,手续费\n"
const EmptySharingBill = "分账方商户号,商户分账单号,商户回退单号,分账金额,回退金额,分账接收方帐号\n"

// NotSubmitted proves the adapter stopped before sending any request that can move money.
type NotSubmitted struct{ Err error }

func (e *NotSubmitted) Error() string { return e.Err.Error() }
func (e *NotSubmitted) Unwrap() error { return e.Err }

type Request struct {
	Kind            domain.Kind     `json:"kind"`
	Number          string          `json:"number"`
	Snapshot        domain.Snapshot `json:"snapshot"`
	PaymentNumber   string          `json:"payment_number"`
	TransactionID   string          `json:"transaction_id"`
	OriginalSplitNo string          `json:"original_split_no,omitempty"`
	Amount          int64           `json:"amount"`
	Total           int64           `json:"total"`
	Description     string          `json:"description"`
	Scene           string          `json:"scene,omitempty"`
	OpenID          string          `json:"openid,omitempty"`
	ExpiresAt       time.Time       `json:"expires_at"`
	FundsAccount    string          `json:"funds_account,omitempty"`
}

type Result struct {
	Status        domain.Status   `json:"status"`
	TransactionID string          `json:"transaction_id,omitempty"`
	Amount        int64           `json:"amount"`
	Total         int64           `json:"total"`
	Currency      string          `json:"currency"`
	SPMchID       string          `json:"sp_mchid"`
	SubMchID      string          `json:"sub_mchid"`
	SPAppID       string          `json:"sp_appid,omitempty"`
	SubAppID      string          `json:"sub_appid,omitempty"`
	Launch        json.RawMessage `json:"launch,omitempty"`
	Evidence      json.RawMessage `json:"evidence"`
	Reason        string          `json:"reason,omitempty"`
	OccurredAt    time.Time       `json:"occurred_at"`
}

type Notification struct {
	ID     string      `json:"id"`
	Number string      `json:"number"`
	Kind   domain.Kind `json:"kind"`
	Result Result      `json:"result"`
}

type Verification struct {
	MaxRatioBP int64
	Evidence   json.RawMessage
}

type Bill struct {
	Trade         []byte
	Sharing       []byte
	TradeHash     string
	SharingHash   string
	TradeSource   string
	SharingSource string
}

type Provider interface {
	Binding() domain.Binding
	Submit(context.Context, Request) (Result, error)
	Query(context.Context, Request) (Result, error)
	Verify(context.Context, domain.Merchant, domain.Agreement) (Verification, error)
	VerifyNotification(context.Context, *http.Request) (Notification, error)
	Bills(context.Context, domain.Binding, string, bool) (Bill, error)
}

type Registry map[string]Provider

func (r Registry) Get(b domain.Binding) (Provider, error) {
	p, ok := r[b.ConnectionID]
	if !ok {
		return nil, errors.New("原渠道接入身份未配置，不能替换历史交易账户")
	}
	c := p.Binding()
	if c.Provider != b.Provider || c.SPMchID != b.SPMchID || c.SPAppID != b.SPAppID {
		return nil, errors.New("渠道身份与订单快照不一致")
	}
	return p, nil
}
