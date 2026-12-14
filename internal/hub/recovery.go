package hub

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
	"time"
)

func (h *Service) RefreshOperation(ctx context.Context, actor, id string) error {
	var paymentID string
	if err := h.Store.Pool.QueryRow(ctx, "SELECT payment_id FROM money_operations WHERE id=$1", id).Scan(&paymentID); err != nil {
		return err
	}
	p, err := store.Payment(ctx, h.Store.Pool, paymentID, false)
	if err != nil {
		return err
	}
	var request provider.Request
	found := false
	for _, o := range p.Operations {
		if o.ID == id {
			if len(o.Request) == 0 {
				return Conflict("资金操作尚未提交渠道")
			}
			if err = json.Unmarshal(o.Request, &request); err != nil {
				return err
			}
			found = true
			break
		}
	}
	if !found {
		return pgx.ErrNoRows
	}
	adapter, err := h.Providers.Get(p.Snapshot.Binding)
	if err != nil {
		return err
	}
	result, err := adapter.Query(ctx, request)
	if err != nil {
		return &Error{502, "原操作查单尚未获得可信结果"}
	}
	return h.Store.WithPayment(ctx, p.ID, func(tx pgx.Tx, current *domain.Payment) error {
		if err := h.ApplyResult(ctx, tx, current, id, result); err != nil {
			return err
		}
		return store.Audit(ctx, tx, actor, "operation.queried", id, map[string]any{"channel_status": result.Status})
	})
}

// RetryOperation requires a terminal channel failure; UNKNOWN operations always keep their original number.
func (h *Service) RetryOperation(ctx context.Context, actor, id, reason string) error {
	if len(reason) < 8 || len(reason) > 2000 {
		return Bad("重试说明须包含原操作失败的核验凭据（8 到 2000 字符）")
	}
	var paymentID string
	if err := h.Store.Pool.QueryRow(ctx, "SELECT payment_id FROM money_operations WHERE id=$1", id).Scan(&paymentID); err != nil {
		return err
	}
	p, err := store.Payment(ctx, h.Store.Pool, paymentID, false)
	if err != nil {
		return err
	}
	var original *domain.Operation
	for i := range p.Operations {
		if p.Operations[i].ID == id {
			original = &p.Operations[i]
		}
	}
	if original == nil || (original.Kind != domain.Split && original.Kind != domain.Return) || original.Status != domain.Failed {
		return Conflict("只有渠道已确认失败的分账或回退允许新建重试单")
	}
	var request provider.Request
	if err = json.Unmarshal(original.Request, &request); err != nil {
		return err
	}
	adapter, err := h.Providers.Get(p.Snapshot.Binding)
	if err != nil {
		return err
	}
	result, err := adapter.Query(ctx, request)
	if err != nil {
		return &Error{502, "原操作尚未获得可信的终态，不能创建新单"}
	}
	if result.Status != domain.Failed && result.Status != domain.Closed {
		return Conflict("渠道未确认原单最终失败；请继续查询原单")
	}
	return h.Store.WithPayment(ctx, p.ID, func(tx pgx.Tx, current *domain.Payment) error {
		if err := h.ApplyResult(ctx, tx, current, id, result); err != nil {
			return err
		}
		latest := current.Find(original.Kind)
		if latest == nil || latest.ID != id || latest.Status != domain.Failed {
			return Conflict("已有新的资金操作或原单状态已改变")
		}
		amount := latest.Amount
		if latest.Kind == domain.Split {
			if current.Find(domain.Unfreeze) != nil || current.Total(domain.Refund, false) != current.Total(domain.Refund, true) || (current.FreezeDeadline != nil && !time.Now().Before(*current.FreezeDeadline)) {
				return Conflict("退款尚未结束、资金已进入解冻或冻结期限已到，不能重新分账")
			}
			amount = domain.Fee(current.Amount-current.Total(domain.Refund, true), current.Snapshot.Agreement.RateBP) - current.Total(domain.Split, false)
		} else if amount > current.Total(domain.Split, true)-current.Total(domain.Return, false) {
			return Conflict("回退重试超过原接收方实际收到的剩余额度")
		}
		if amount <= 0 {
			return Conflict("没有需要执行的剩余金额")
		}
		next := domain.NewOperation(current, latest.Kind, amount, time.Now().UTC())
		next.Reason = latest.Reason
		current.Operations = append(current.Operations, next)
		if err := store.Schedule(ctx, tx, current.ID, time.Now()); err != nil {
			return err
		}
		return store.Audit(ctx, tx, actor, "operation.retry_after_confirmed_failure", next.ID, map[string]any{"original_operation_id": id, "reason": reason, "amount": amount})
	})
}
