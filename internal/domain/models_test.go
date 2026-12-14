package domain

import (
	"testing"
	"time"
)

func TestCumulativeRefundFee(t *testing.T) {
	p := Payment{Amount: 101, Status: Succeeded, Snapshot: Snapshot{Agreement: Agreement{RateBP: 500}}}
	p.Operations = []Operation{{Kind: Split, Amount: 5, Status: Succeeded}}
	for _, n := range []int64{1, 1, 39, 60} {
		if err := p.ValidateRefund(n); err != nil {
			t.Fatal(err)
		}
		p.Operations = append(p.Operations, Operation{Kind: Refund, Amount: n, Status: Succeeded})
		p.Refresh()
		if p.Commission.Expected+p.Commission.ReturnDue != 5 {
			t.Fatalf("fee conservation: %+v", p.Commission)
		}
	}
	if p.Commission.Expected != 0 || p.Commission.ReturnDue != 5 {
		t.Fatal(p.Commission)
	}
	if p.ValidateRefund(1) == nil {
		t.Fatal("over-refund allowed")
	}
}

func TestUnknownRefundReservesFunds(t *testing.T) {
	p := Payment{Amount: 10000, Status: Succeeded, Operations: []Operation{{Kind: Refund, Amount: 6000, Status: Unknown}}}
	if p.ValidateRefund(4001) == nil {
		t.Fatal("unknown refund lost its reservation")
	}
	if err := p.ValidateRefund(4000); err != nil {
		t.Fatal(err)
	}
	p.Operations[0].Status = Closed
	if err := p.ValidateRefund(10000); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessSeparatesPaymentAndFee(t *testing.T) {
	now := time.Now()
	m := Merchant{Binding: Binding{SubMchID: "m", ConnectionID: "c", SubAppID: "a", Scenes: []string{"JSAPI"}}, AccountActive: true, ProviderBound: true, AppIDBound: true, PaymentEnabled: true}
	r := Ready(m, Agreement{}, now)
	if !r.CanAcceptPayment || r.CanCollectServiceFee {
		t.Fatal(r)
	}
}

func TestFeeRoundingAndLimit(t *testing.T) {
	for _, tt := range []struct{ amount, rate, want int64 }{{1, 500, 0}, {10, 500, 1}, {10000, 500, 500}, {MaxAmount, 10000, MaxAmount}} {
		if got := Fee(tt.amount, tt.rate); got != tt.want {
			t.Fatalf("Fee(%d,%d)=%d", tt.amount, tt.rate, got)
		}
	}
}
