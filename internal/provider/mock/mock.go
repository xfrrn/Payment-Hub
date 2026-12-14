package mock

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/security"
)

type Mock struct{ Pool *pgxpool.Pool }

func (m *Mock) Binding() domain.Binding {
	return domain.Binding{ConnectionID: "mock", Provider: "mock", SPMchID: "1900000001", SPAppID: "wx0000000000000001"}
}

func result(r provider.Request, status domain.Status) provider.Result {
	b := r.Snapshot.Binding
	evidence, _ := json.Marshal(map[string]any{"mock": true, "number": r.Number, "status": status, "amount": r.Amount, "sub_mchid": b.SubMchID})
	return provider.Result{Status: status, Amount: r.Amount, Total: r.Total, Currency: "CNY", SPMchID: b.SPMchID, SubMchID: b.SubMchID, SPAppID: b.SPAppID, SubAppID: b.SubAppID, TransactionID: r.TransactionID, Evidence: evidence, OccurredAt: time.Now().UTC()}
}

func (m *Mock) Submit(ctx context.Context, r provider.Request) (provider.Result, error) {
	if r.Kind == domain.Close {
		return m.close(ctx, r)
	}
	res := result(r, domain.Processing)
	if r.Kind == domain.Pay {
		res.Launch, _ = json.Marshal(map[string]any{"mock": true, "scene": r.Scene, "number": r.Number, "message": "在管理台确认 Mock 渠道付款"})
	}
	request, err := json.Marshal(r)
	if err != nil {
		return res, err
	}
	data, err := json.Marshal(res)
	if err != nil {
		return res, err
	}
	_, err = m.Pool.Exec(ctx, "INSERT INTO mock_channel_operations(number,kind,request,result) VALUES($1,$2,$3,$4) ON CONFLICT(number) DO NOTHING", r.Number, r.Kind, request, data)
	if err != nil {
		return res, err
	}
	var old []byte
	if err = m.Pool.QueryRow(ctx, "SELECT request,result FROM mock_channel_operations WHERE number=$1", r.Number).Scan(&old, &data); err != nil {
		return res, err
	}
	var stored provider.Request
	if err = json.Unmarshal(old, &stored); err != nil {
		return res, err
	}
	if stored.Number != r.Number || stored.Amount != r.Amount || stored.Kind != r.Kind || !stored.Snapshot.Binding.Equal(r.Snapshot.Binding) {
		return res, errors.New("mock channel idempotency conflict")
	}
	err = json.Unmarshal(data, &res)
	return res, err
}

func (m *Mock) Query(ctx context.Context, r provider.Request) (provider.Result, error) {
	var data []byte
	var res provider.Result
	err := m.Pool.QueryRow(ctx, "SELECT result FROM mock_channel_operations WHERE number=$1", r.Number).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, provider.ErrNotFound
	}
	if err != nil {
		return res, err
	}
	if err = json.Unmarshal(data, &res); err != nil {
		return res, err
	}
	if r.Kind != domain.Pay && !res.Status.Terminal() {
		res = result(r, domain.Succeeded)
		data, err = json.Marshal(res)
		if err != nil {
			return res, err
		}
		_, err = m.Pool.Exec(ctx, "UPDATE mock_channel_operations SET result=$2 WHERE number=$1 AND result->>'status'='PROCESSING'", r.Number, data)
	}
	return res, err
}

func (m *Mock) CompletePayment(ctx context.Context, number string) error {
	tx, err := m.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var data []byte
	var request provider.Request
	if err = tx.QueryRow(ctx, "SELECT request FROM mock_channel_operations WHERE number=$1 AND kind='PAY' FOR UPDATE", number).Scan(&data); err != nil {
		return err
	}
	if err = json.Unmarshal(data, &request); err != nil {
		return err
	}
	var old []byte
	if err = tx.QueryRow(ctx, "SELECT result FROM mock_channel_operations WHERE number=$1", number).Scan(&old); err != nil {
		return err
	}
	var previous provider.Result
	if err = json.Unmarshal(old, &previous); err != nil {
		return err
	}
	if previous.Status == domain.Closed {
		return errors.New("mock payment already closed")
	}
	if previous.Status == domain.Succeeded {
		return tx.Commit(ctx)
	}
	res := result(request, domain.Succeeded)
	res.TransactionID = "mock_tx_" + number
	data, err = json.Marshal(res)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE mock_channel_operations SET result=$2 WHERE number=$1", number, data); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (m *Mock) close(ctx context.Context, r provider.Request) (provider.Result, error) {
	tx, err := m.Pool.Begin(ctx)
	if err != nil {
		return provider.Result{}, err
	}
	defer tx.Rollback(ctx)
	var data []byte
	if err = tx.QueryRow(ctx, "SELECT result FROM mock_channel_operations WHERE number=$1 FOR UPDATE", r.PaymentNumber).Scan(&data); errors.Is(err, pgx.ErrNoRows) {
		return provider.Result{}, provider.ErrNotFound
	} else if err != nil {
		return provider.Result{}, err
	}
	var payment provider.Result
	if err = json.Unmarshal(data, &payment); err != nil {
		return provider.Result{}, err
	}
	res := result(r, domain.Succeeded)
	if payment.Status == domain.Succeeded {
		res = payment
		res.Amount = 0
		res.Status = domain.Failed
		res.Reason = "PAYMENT_ALREADY_SUCCEEDED"
	} else {
		payment.Status = domain.Closed
		data, err = json.Marshal(payment)
		if err != nil {
			return res, err
		}
		if _, err = tx.Exec(ctx, "UPDATE mock_channel_operations SET result=$2 WHERE number=$1", r.PaymentNumber, data); err != nil {
			return res, err
		}
	}
	req, err := json.Marshal(r)
	if err != nil {
		return res, err
	}
	data, err = json.Marshal(res)
	if err != nil {
		return res, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO mock_channel_operations(number,kind,request,result) VALUES($1,$2,$3,$4) ON CONFLICT(number) DO NOTHING", r.Number, r.Kind, req, data); err != nil {
		return res, err
	}
	return res, tx.Commit(ctx)
}

func (m *Mock) Verify(_ context.Context, merchant domain.Merchant, a domain.Agreement) (provider.Verification, error) {
	if !merchant.SplitAuthorized {
		return provider.Verification{}, errors.New("mock split authorization revoked")
	}
	evidence, _ := json.Marshal(map[string]any{"mock": true, "sub_mchid": merchant.Binding.SubMchID, "receiver": a.ReceiverAccount, "max_ratio": 3000})
	return provider.Verification{MaxRatioBP: 3000, Evidence: evidence}, nil
}

func (m *Mock) VerifyNotification(context.Context, *http.Request) (provider.Notification, error) {
	return provider.Notification{}, errors.New("Mock 渠道只通过持久化查单恢复，不接受公开模拟回调")
}

func yuan(n int64) string { return fmt.Sprintf("%d.%02d", n/100, n%100) }

func (m *Mock) Bills(ctx context.Context, b domain.Binding, date string, includeSharing bool) (provider.Bill, error) {
	rows, err := m.Pool.Query(ctx, "SELECT request,result FROM mock_channel_operations WHERE request->'snapshot'->'binding'->>'sub_mchid'=$1 AND result->>'status'='SUCCEEDED' AND ((result->>'occurred_at')::timestamptz AT TIME ZONE 'Asia/Shanghai')::date=$2::date", b.SubMchID, date)
	if err != nil {
		return provider.Bill{}, err
	}
	defer rows.Close()
	var trade, sharing strings.Builder
	tw, sw := csv.NewWriter(&trade), csv.NewWriter(&sharing)
	tw.Write([]string{"交易时间", "特约商户号", "微信订单号", "商户订单号", "交易状态", "商户退款单号", "退款状态", "订单金额", "申请退款金额", "手续费", "货币种类"})
	sw.Write([]string{"分账方商户号", "业务类型", "商户分账单号", "商户回退单号", "分账金额", "回退金额", "分账接收方帐号"})
	for rows.Next() {
		var reqData, resData []byte
		if err = rows.Scan(&reqData, &resData); err != nil {
			return provider.Bill{}, err
		}
		var r provider.Request
		var res provider.Result
		if err = json.Unmarshal(reqData, &r); err != nil {
			return provider.Bill{}, err
		}
		if err = json.Unmarshal(resData, &res); err != nil {
			return provider.Bill{}, err
		}
		switch r.Kind {
		case domain.Pay:
			tw.Write([]string{res.OccurredAt.Format(time.RFC3339), b.SubMchID, res.TransactionID, r.Number, "SUCCESS", "0", "", yuan(r.Total), "0.00", "0.00", "CNY"})
		case domain.Refund:
			tw.Write([]string{res.OccurredAt.Format(time.RFC3339), b.SubMchID, r.TransactionID, r.PaymentNumber, "REFUND", r.Number, "SUCCESS", yuan(r.Total), yuan(r.Amount), "0.00", "CNY"})
		case domain.Split:
			sw.Write([]string{b.SubMchID, "分账", r.Number, "", yuan(r.Amount), "0.00", r.Snapshot.Agreement.ReceiverAccount})
		case domain.Return:
			sw.Write([]string{b.SubMchID, "分账回退", r.OriginalSplitNo, r.Number, "0.00", yuan(r.Amount), r.Snapshot.Agreement.ReceiverAccount})
		}
	}
	if err = rows.Err(); err != nil {
		return provider.Bill{}, err
	}
	tw.Flush()
	sw.Flush()
	if err = tw.Error(); err != nil {
		return provider.Bill{}, err
	}
	if err = sw.Error(); err != nil {
		return provider.Bill{}, err
	}
	return provider.Bill{Trade: []byte(trade.String()), Sharing: []byte(sharing.String()), TradeHash: security.Hash(trade.String()), SharingHash: security.Hash(sharing.String()), TradeSource: "DOWNLOADED", SharingSource: "DOWNLOADED"}, nil
}
