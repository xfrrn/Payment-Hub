package hub

import (
	"context"
	"testing"
	"time"

	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
)

type missingTradeBill struct{ provider.Provider }

func (b missingTradeBill) Bills(ctx context.Context, binding domain.Binding, date string, includeSharing bool) (provider.Bill, error) {
	bill, err := b.Provider.Bills(ctx, binding, date, includeSharing)
	bill.TradeSource = "NO_STATEMENT_EXIST"
	bill.Trade = []byte(provider.EmptyTradeBill)
	return bill, err
}

func TestPostgresMissingBillCannotHideMoneyOrPoisonRetry(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	date := time.Now().In(china).Format("2006-01-02")
	if err := f.h.validateMissingBills(ctx, provider.Bill{TradeSource: "NO_STATEMENT_EXIST"}, f.merchant.ID, date, f.merchant.Binding); err != nil {
		t.Fatal("quiet day should allow no statement", err)
	}
	p := f.create(t, "missing-bill")
	ids, err := f.h.createReconciliation(ctx, "test", f.merchant.ID, date)
	if err != nil {
		t.Fatal(err)
	}
	f.h.Providers["mock"] = missingTradeBill{f.adapter}
	for _, phase := range []string{"uncertain payment", "successful payment"} {
		if phase == "successful payment" {
			f.paid(t, p.ID)
		}
		if err = f.h.reconcile(ctx, ids[0], f.merchant.ID, date, f.merchant.Binding); err == nil {
			t.Fatal(phase, "accepted a missing statement")
		}
		var cached int
		if err = f.h.Store.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM channel_bills WHERE run_id=$1", ids[0]).Scan(&cached); err != nil || cached != 0 {
			t.Fatal("missing statement poisoned later retry", cached, err)
		}
	}
	f.h.Providers["mock"] = f.adapter
	if err = f.h.reconcile(ctx, ids[0], f.merchant.ID, date, f.merchant.Binding); err != nil {
		t.Fatal("real statement could not recover", err)
	}
	var status string
	if err = f.h.Store.Pool.QueryRow(ctx, "SELECT status FROM reconciliation_runs WHERE id=$1", ids[0]).Scan(&status); err != nil || status != "SUCCEEDED" {
		t.Fatal(status, err)
	}
}
