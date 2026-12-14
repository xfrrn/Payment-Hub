package reconciliation

import (
	"payment-hub/internal/domain"
	"testing"
)

func TestCentsNeverUsesFloat(t *testing.T) {
	for _, tt := range []struct {
		s    string
		want int64
	}{{"`0.01", 1}, {"100.10", 10010}, {"-0.06", -6}, {"1.5", 150}} {
		got, err := Cents(tt.s)
		if err != nil || got != tt.want {
			t.Fatal(tt, got, err)
		}
	}
	for _, s := range []string{"NaN", "1e2", "1.001", "+1", "-", "1."} {
		if _, err := Cents(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestBillParsingAndDifference(t *testing.T) {
	data := []byte("交易时间,特约商户号,商户订单号,交易状态,商户退款单号,退款状态,订单金额,申请退款金额,手续费,货币种类\n`2026-01-01,`123456,`p1,SUCCESS,0,,100.00,0.00,0.60,CNY\n2026-01-01,123456,p1,REFUND,r1,SUCCESS,100.00,40.00,-0.24,CNY\n总交易单数,订单总金额\n2,100\n")
	entries, err := ParseTrade(data, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Fee != 60 || entries[1].Amount != 4000 {
		t.Fatal(entries)
	}
	local := []Local{{Kind: domain.Pay, Number: "p1", Amount: 10000, Status: domain.Succeeded, ExpectedOnDate: true}, {Kind: domain.Refund, Number: "r1", Amount: 3000, Status: domain.Unknown}}
	diffs := Compare(local, entries)
	if len(diffs) != 1 || diffs[0].Kind != "LOCAL_PENDING" {
		t.Fatal(diffs)
	}
	if _, err = ParseTrade(data, "other"); err == nil {
		t.Fatal("wrong merchant accepted")
	}
	if _, err = ParseSharing([]byte("unrecognized,format\n"), "123456"); err == nil {
		t.Fatal("unknown format treated as reconciled")
	}
}
