package hub

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/store"
)

func lockRules(ctx context.Context, tx pgx.Tx, app string) (int64, error) {
	var active bool
	err := tx.QueryRow(ctx, "SELECT active FROM applications WHERE id=$1 FOR UPDATE", app).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !active {
		return 0, Conflict("应用不可用")
	}
	if err != nil {
		return 0, err
	}
	var rev int64
	err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(revision),0) FROM fee_rules WHERE application_id=$1", app).Scan(&rev)
	return rev, err
}

func (h *Service) PublishFeeRule(ctx context.Context, actor string, r domain.FeeRule) (domain.FeeRule, error) {
	r.Evidence = strings.TrimSpace(r.Evidence)
	r.ReceiverName = strings.TrimSpace(r.ReceiverName)
	if !field(r.Evidence, 1, 120) || r.ApplicationID == "" || r.RateBP < 0 || r.RateBP > 10000 {
		return r, Bad("请核对应用、费率和调价依据")
	}
	if r.Mode == "DEFAULT" {
		if r.AgreementID != "" || r.RateBP > r.CeilingBP || r.CeilingBP < 1 || r.CeilingBP > 10000 || !mchIDPattern.MatchString(r.ReceiverAccount) || !field(r.ReceiverName, 1, 80) || len(r.ReceiverName) > 200 {
			return r, Bad("请填写总部接收商户号、全称、默认费率和适用上限")
		}
	} else if r.AgreementID == "" || (r.Mode != "FIXED" && r.Mode != "FOLLOW" && r.Mode != "WAIVE") ||
		(r.Mode != "FIXED" && r.RateBP != 0) || r.ReceiverAccount != "" || r.ReceiverName != "" || r.CeilingBP != 0 {
		return r, Bad("逐店调价只能更改费率，不得修改接收方或授权上限")
	}
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		rev, err := lockRules(ctx, tx, r.ApplicationID)
		if err != nil {
			return err
		}
		if rev != r.Revision {
			return Conflict("收费设置已变动，请刷新并重新确认")
		}
		now := time.Now().UTC()
		if r.EffectiveAt.IsZero() {
			r.EffectiveAt = now
		} else if !r.EffectiveAt.After(now) {
			return Bad("定时生效时间必须晚于当前时间")
		}
		if r.Mode != "DEFAULT" {
			var a domain.Agreement
			err = tx.QueryRow(ctx, `SELECT body FROM merchant_agreements WHERE application_id=$1 AND id=$2`, r.ApplicationID, r.AgreementID).Scan(&a)
			if errors.Is(err, pgx.ErrNoRows) {
				return Conflict("应用没有该协议")
			}
			if err != nil {
				return err
			}
			m, err := store.Merchant(ctx, tx, a.MerchantID, true)
			if err != nil {
				return err
			}
			if err = Permission(ctx, tx, r.ApplicationID, a.MerchantID, false); err != nil {
				return err
			}
			var current string
			err = tx.QueryRow(ctx, `SELECT id FROM merchant_agreements WHERE application_id=$1 AND merchant_id=$2 AND effective_at<=$3 ORDER BY effective_at DESC,version DESC LIMIT 1`, r.ApplicationID, a.MerchantID, r.EffectiveAt).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && (current != a.ID || a.CeilingBP <= 0) {
				return Conflict("商家需先签署可调价协议")
			}
			if err != nil {
				return err
			}
			rate := r.RateBP
			if r.Mode == "FOLLOW" {
				d, err := store.FeeRuleAt(ctx, tx, r.ApplicationID, "", r.EffectiveAt)
				if err != nil {
					return err
				}
				if d.ID == "" || a.ReceiverAccount != d.ReceiverAccount || a.ReceiverName != d.ReceiverName {
					return Conflict("当前默认接收方与协议不一致")
				}
				rate = d.RateBP
			}
			if rate > a.CeilingBP || rate > 0 && (!m.SplitAuthorized || m.MaxRatioBP < rate || m.VerifiedReceiver != a.ReceiverAccount || m.VerifiedAt == nil || now.Sub(*m.VerifiedAt) > 24*time.Hour) {
				return Conflict("超出商家协议、分账授权或需要重新核验")
			}
		}
		r.ID = domain.NewID("rate")
		r.Revision++
		_, err = tx.Exec(ctx, `INSERT INTO fee_rules(id,application_id,agreement_id,revision,effective_at,body) VALUES($1,$2,NULLIF($3,''),$4,$5,$6)`, r.ID, r.ApplicationID, r.AgreementID, r.Revision, r.EffectiveAt, r)
		if err != nil {
			return err
		}
		return store.Audit(ctx, tx, actor, "fee_rule.published", r.ID, map[string]any{"application_id": r.ApplicationID, "agreement_id": r.AgreementID, "mode": r.Mode, "rate_bp": r.RateBP, "effective_at": r.EffectiveAt, "revision": r.Revision})
	})
	return r, err
}

type FeeMerchant struct {
	MerchantID   string `json:"merchant_id"`
	Name         string `json:"name"`
	AgreementID  string `json:"agreement_id"`
	RateBP       int64  `json:"rate_bp"`
	CeilingBP    int64  `json:"ceiling_bp"`
	Follow       bool   `json:"follow_default"`
	MaxRatioBP   int64  `json:"max_ratio_bp"`
	Receiver     string `json:"receiver_account"`
	ReceiverName string `json:"receiver_name"`
	Verified     bool   `json:"verified"`
}
type Fees struct {
	Revision int64          `json:"revision"`
	Default  domain.FeeRule `json:"current"`
	Stores   []FeeMerchant  `json:"stores"`
}

func (h *Service) FeeSettings(ctx context.Context, app string) (Fees, error) {
	out := Fees{Stores: []FeeMerchant{}}
	tx, err := h.Store.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(revision),0) FROM fee_rules WHERE application_id=$1", app).Scan(&out.Revision); err != nil {
		return out, err
	}
	out.Default, err = store.FeeRuleAt(ctx, tx, app, "", time.Time{})
	if err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT m.body FROM merchants m JOIN application_merchants l ON l.merchant_id=m.id WHERE l.application_id=$1 AND l.active ORDER BY m.name,m.id`, app)
	if err != nil {
		return out, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[domain.Merchant])
	if err != nil {
		return out, err
	}
	for _, m := range list {
		a, err := store.Agreement(ctx, tx, app, m.ID)
		if err != nil {
			return out, err
		}
		out.Stores = append(out.Stores, FeeMerchant{MerchantID: m.ID, Name: m.Name, AgreementID: a.ID, RateBP: a.RateBP, CeilingBP: a.CeilingBP, Follow: a.FollowDefault, MaxRatioBP: m.MaxRatioBP, Receiver: a.ReceiverAccount, ReceiverName: a.ReceiverName, Verified: m.VerifiedAt != nil && time.Since(*m.VerifiedAt) <= 24*time.Hour && m.VerifiedReceiver == a.ReceiverAccount && m.SplitAuthorized})
	}
	return out, tx.Commit(ctx)
}
