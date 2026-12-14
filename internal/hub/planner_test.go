package hub

import (
	"payment-hub/internal/domain"
	"testing"
	"time"
)

func TestQueuedSplitPausesAndRecalculatesForRefund(t *testing.T) {
	now := time.Now()
	due := now.Add(-time.Minute)
	p := domain.Payment{Amount: 10000, Status: domain.Succeeded, Snapshot: domain.Snapshot{Agreement: domain.Agreement{Mode: "REQUIRED_SPLIT", RateBP: 500, Trigger: "AFTER_PAYMENT"}}, SplitDueAt: &due, Operations: []domain.Operation{{Kind: domain.Pay, Status: domain.Succeeded}, {Kind: domain.Split, Amount: 500, Status: domain.Queued}, {Kind: domain.Refund, Amount: 4000, Status: domain.Queued}}}
	o, _ := plan(&p, now)
	if o == nil || o.Kind != domain.Refund {
		t.Fatal("unsubmitted split did not yield to refund", o)
	}
	o.Status = domain.Succeeded
	o, _ = plan(&p, now)
	if o == nil || o.Kind != domain.Split || o.Amount != 300 {
		t.Fatal("split did not use cumulative net amount", o)
	}
}

func TestUnknownSplitBlocksRefundUntilKnown(t *testing.T) {
	p := domain.Payment{Amount: 10000, Status: domain.Succeeded, Operations: []domain.Operation{{Kind: domain.Pay, Status: domain.Succeeded}, {Kind: domain.Split, Amount: 500, Status: domain.Unknown, SubmitCount: 1}, {Kind: domain.Refund, Amount: 10000, Status: domain.Queued}}}
	o, _ := plan(&p, time.Now())
	if o == nil || o.Kind != domain.Split {
		t.Fatal("refund raced an unknown split", o)
	}
}
