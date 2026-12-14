package hub

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"testing"
	"time"
)

type blockedSplit struct{ provider.Provider }

func (b blockedSplit) Submit(ctx context.Context, r provider.Request) (provider.Result, error) {
	if r.Kind == domain.Split {
		return provider.Result{}, &provider.NotSubmitted{Err: errors.New("ratio decreased before POST")}
	}
	return b.Provider.Submit(ctx, r)
}

func TestPostgresUnsubmittedSplitYieldsToRefundAndDeadline(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.h.Providers["mock"] = blockedSplit{f.adapter}
	p := f.create(t, "preflight")
	f.paid(t, p.ID)
	p = f.get(t, p.ID)
	split := p.Find(domain.Split)
	if split == nil || split.Status != domain.Queued || split.SubmitCount != 0 || len(split.Request) != 0 {
		t.Fatalf("blocked preflight became uncertain: %+v", split)
	}
	if _, err := f.h.CreateRefund(ctx, f.app.ID, "preflight-refund-key", RefundInput{PaymentID: p.ID, BusinessRefundNo: "r1", Amount: 4000}); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 5)
	p = f.get(t, p.ID)
	if p.Total(domain.Refund, true) != 4000 {
		t.Fatal("refund blocked by unsubmitted split")
	}
	var amount int64
	if err := f.h.Store.Pool.QueryRow(ctx, "SELECT amount FROM money_operations WHERE id=$1", split.ID).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	if amount != 300 {
		t.Fatalf("SQL amount stale after recomputation: %d", amount)
	}
	if err := f.h.Store.WithPayment(ctx, p.ID, func(tx pgx.Tx, p *domain.Payment) error {
		past := time.Now().Add(-time.Minute)
		p.FreezeDeadline = &past
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 4)
	p = f.get(t, p.ID)
	if p.Commission.UnfreezeStatus != "SUCCEEDED" || p.Commission.Outstanding != 300 {
		t.Fatal(p.Commission)
	}
}

func TestPostgresRetryOnlyAfterOriginalChannelFailure(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "split-retry")
	if err := f.adapter.CompletePayment(ctx, p.Find(domain.Pay).ChannelNo); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 2)
	p = f.get(t, p.ID)
	split := p.Find(domain.Split)
	if split == nil || split.Status != domain.Processing {
		t.Fatal(split)
	}
	if f.h.RetryOperation(ctx, "test", split.ID, "not allowed while processing") == nil {
		t.Fatal("unknown split got a new number")
	}
	if _, err := f.h.Store.Pool.Exec(ctx, `UPDATE mock_channel_operations SET result=jsonb_set(result,'{status}','"FAILED"') WHERE number=$1`, split.ChannelNo); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 1)
	if err := f.h.RetryOperation(ctx, "test", split.ID, "confirmed failed receiver repaired in channel"); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 6)
	p = f.get(t, p.ID)
	if p.Commission.Collected != 500 || p.Commission.UnfreezeStatus != "SUCCEEDED" || p.Find(domain.Split).ChannelNo == split.ChannelNo {
		t.Fatal(p.Commission)
	}
	var splits int
	if err := f.h.Store.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM fund_facts WHERE payment_id=$1 AND kind='SPLIT'", p.ID).Scan(&splits); err != nil || splits != 1 {
		t.Fatal(splits, err)
	}
}

func TestPostgresReturnFirstRetryFinishesBeforeConsumerRefund(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "return-first-retry")
	f.paid(t, p.ID)
	r, err := f.h.CreateRefund(ctx, f.app.ID, "return-first-retry-key", RefundInput{PaymentID: p.ID, BusinessRefundNo: "r1", Amount: 4000})
	if err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 1)
	p = f.get(t, p.ID)
	ret := p.Find(domain.Return)
	if ret == nil {
		t.Fatal("return not planned")
	}
	if _, err = f.h.Store.Pool.Exec(ctx, `UPDATE mock_channel_operations SET result=jsonb_set(result,'{status}','"FAILED"') WHERE number=$1`, ret.ChannelNo); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 1)
	if err = f.h.RetryOperation(ctx, "test", ret.ID, "receiver balance replenished and original failure confirmed"); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 2)
	o, p, err := f.h.Refund(ctx, f.app.ID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != domain.Queued || p.Commission.Returned != 200 {
		t.Fatal("consumer refund bypassed return-first strategy", o.Status, p.Commission)
	}
	f.tick(t, p.ID, 3)
	o, _, err = f.h.Refund(ctx, f.app.ID, r.ID)
	if err != nil || o.Status != domain.Succeeded {
		t.Fatal(o, err)
	}
}

func TestPostgresCancelDiscoversPaymentWithoutCallback(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "cancel-paid")
	if err := f.adapter.CompletePayment(ctx, p.Find(domain.Pay).ChannelNo); err != nil {
		t.Fatal(err)
	}
	if err := f.h.Cancel(ctx, f.app.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 7)
	p = f.get(t, p.ID)
	if p.Status != domain.Succeeded || p.Find(domain.Pay).Status != domain.Succeeded || p.Commission.Collected != 500 {
		t.Fatalf("close query lost real payment: %+v", p)
	}
}
