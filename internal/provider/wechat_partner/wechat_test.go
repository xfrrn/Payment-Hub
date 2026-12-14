package wechat_partner

import (
	"encoding/json"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"testing"
	"time"
)

func TestPayQueryOptionalCurrency(t *testing.T) {
	for _, tt := range []struct{ field, want string }{{"", "CNY"}, {`,"currency":"CNY"`, "CNY"}, {`,"currency":"USD"`, "USD"}} {
		got, _, err := parsePay(json.RawMessage(`{"out_trade_no":"p","trade_state":"NOTPAY","amount":{"total":100` + tt.field + `}}`))
		if err != nil || got.Currency != tt.want || got.Amount != 100 {
			t.Fatalf("optional currency %q: %+v, %v", tt.field, got, err)
		}
	}
}

func TestFinishedSharingRequiresSuccessfulReceiver(t *testing.T) {
	r := provider.Request{Kind: domain.Split, Number: "split1", TransactionID: "tx", Amount: 500, Snapshot: domain.Snapshot{Binding: domain.Binding{SubMchID: "m"}, Agreement: domain.Agreement{ReceiverAccount: "platform"}}}
	for _, tt := range []struct {
		receiver string
		want     domain.Status
		wantErr  bool
	}{
		{`[{"type":"MERCHANT_ID","account":"platform","amount":500,"result":"CLOSED","fail_reason":"NO_AUTH"}]`, domain.Failed, false},
		{`[{"type":"MERCHANT_ID","account":"platform","amount":500,"result":"SUCCESS"}]`, domain.Succeeded, false},
		{`[]`, "", true},
	} {
		data := json.RawMessage(`{"sub_mchid":"m","transaction_id":"tx","out_order_no":"split1","state":"FINISHED","receivers":` + tt.receiver + `}`)
		got, err := parseSharing(r, data)
		if (err != nil) != tt.wantErr {
			t.Fatalf("%s: unexpected error: %v", tt.receiver, err)
		}
		if got.Status != tt.want {
			t.Fatalf("%s -> %s", tt.receiver, got.Status)
		}
	}
}

func TestSharingFactsUseChannelFinishTime(t *testing.T) {
	r := provider.Request{Kind: domain.Split, Number: "s", TransactionID: "tx", Amount: 500, Snapshot: domain.Snapshot{Binding: domain.Binding{SubMchID: "m"}, Agreement: domain.Agreement{ReceiverAccount: "p"}}}
	got, err := parseSharing(r, json.RawMessage(`{"sub_mchid":"m","transaction_id":"tx","out_order_no":"s","state":"FINISHED","receivers":[{"type":"MERCHANT_ID","account":"p","amount":500,"result":"SUCCESS","finish_time":"2026-11-01T23:58:00+08:00"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want, err := time.Parse(time.RFC3339, "2026-11-01T23:58:00+08:00")
	if err != nil {
		t.Fatal(err)
	}
	if !got.OccurredAt.Equal(want) {
		t.Fatal("late query changed ledger date", got.OccurredAt)
	}
}

func TestAbnormalRefundKeepsReservation(t *testing.T) {
	r := provider.Request{Number: "r", PaymentNumber: "p"}
	got, err := parseRefund(r, json.RawMessage(`{"out_refund_no":"r","out_trade_no":"p","status":"ABNORMAL","amount":{"refund":4000,"total":10000}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.Processing {
		t.Fatal("abnormal refund released reservation")
	}
}
