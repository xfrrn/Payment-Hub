package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"payment-hub/internal/domain"
)

type Store struct{ Pool *pgxpool.Pool }

type Queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 12
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err = p.Ping(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return &Store{Pool: p}, nil
}

func (s *Store) Tx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func Payment(ctx context.Context, q Queryer, id string, lock bool) (*domain.Payment, error) {
	query := "SELECT body FROM payment_intents WHERE id=$1"
	if lock {
		query += " FOR UPDATE"
	}
	var b []byte
	if err := q.QueryRow(ctx, query, id).Scan(&b); err != nil {
		return nil, err
	}
	var p domain.Payment
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT body FROM money_operations WHERE payment_id=$1 ORDER BY created_at,id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var o domain.Operation
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &o); err != nil {
			return nil, err
		}
		p.Operations = append(p.Operations, o)
	}
	p.Refresh()
	return &p, rows.Err()
}

func SavePayment(ctx context.Context, tx pgx.Tx, p *domain.Payment) error {
	p.UpdatedAt = time.Now().UTC()
	p.Refresh()
	copy := *p
	copy.Operations = nil
	b, err := json.Marshal(copy)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO payment_intents(id,application_id,merchant_id,business_order_no,amount,status,body,created_at)
	VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO UPDATE SET status=EXCLUDED.status,body=EXCLUDED.body`, p.ID, p.ApplicationID, p.MerchantID, p.BusinessOrderNo, p.Amount, p.Status, b, p.CreatedAt)
	if err != nil {
		return err
	}
	for _, o := range p.Operations {
		b, err = json.Marshal(o)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO money_operations(id,payment_id,kind,channel_no,business_key,amount,status,body,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(id) DO UPDATE SET amount=EXCLUDED.amount,status=EXCLUDED.status,body=EXCLUDED.body`, o.ID, p.ID, o.Kind, o.ChannelNo, o.BusinessKey, o.Amount, o.Status, b, o.CreatedAt)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) WithPayment(ctx context.Context, id string, fn func(pgx.Tx, *domain.Payment) error) error {
	return s.Tx(ctx, func(tx pgx.Tx) error {
		p, err := Payment(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if err = fn(tx, p); err != nil {
			return err
		}
		return SavePayment(ctx, tx, p)
	})
}

func Merchant(ctx context.Context, q Queryer, id string, lock bool) (domain.Merchant, error) {
	var m domain.Merchant
	var b []byte
	query := "SELECT body FROM merchants WHERE id=$1"
	if lock {
		query += " FOR UPDATE"
	}
	err := q.QueryRow(ctx, query, id).Scan(&b)
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

func Agreement(ctx context.Context, q Queryer, appID, merchantID string) (domain.Agreement, error) {
	return AgreementAt(ctx, q, appID, merchantID, time.Time{})
}

func AgreementAt(ctx context.Context, q Queryer, appID, merchantID string, at time.Time) (domain.Agreement, error) {
	var a domain.Agreement
	var b []byte
	err := q.QueryRow(ctx, `SELECT body FROM merchant_agreements WHERE application_id=$1 AND merchant_id=$2 AND effective_at<=COALESCE($3,now()) ORDER BY effective_at DESC,version DESC LIMIT 1`, appID, merchantID, nullableTime(at)).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if err = json.Unmarshal(b, &a); err != nil {
		return a, err
	}
	return ResolveFees(ctx, q, a, at)
}

func App(ctx context.Context, q Queryer, id string) (domain.Application, error) {
	var a domain.Application
	err := q.QueryRow(ctx, `SELECT id,name,environment,active,key_hash,webhook_url,webhook_secret,created_at FROM applications WHERE id=$1`, id).Scan(&a.ID, &a.Name, &a.Environment, &a.Active, &a.KeyHash, &a.WebhookURL, &a.WebhookSecret, &a.CreatedAt)
	return a, err
}

func Schedule(ctx context.Context, tx pgx.Tx, id string, when time.Time) error {
	return schedule(ctx, tx, id, &when)
}

func ScheduleNow(ctx context.Context, tx pgx.Tx, id string) error {
	return schedule(ctx, tx, id, nil)
}

func schedule(ctx context.Context, tx pgx.Tx, id string, when *time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO jobs(payment_id,next_at) VALUES($1,COALESCE($2::timestamptz,now()))
		ON CONFLICT(payment_id) DO UPDATE SET next_at=LEAST(jobs.next_at,EXCLUDED.next_at)`, id, when)
	return err
}

func Audit(ctx context.Context, tx pgx.Tx, actor, action, subject string, metadata any) error {
	b, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO audit_log(actor,action,subject,metadata) VALUES($1,$2,$3,$4)", actor, action, subject, b)
	return err
}
