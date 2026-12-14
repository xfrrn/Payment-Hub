package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/hub"
	"payment-hub/internal/provider/mock"
	"payment-hub/internal/store"
)

func (s *Server) list(w http.ResponseWriter, r *http.Request, query string, args ...any) error {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		return hub.Bad("页码超过范围")
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if size < 1 {
		size = 25
	}
	if size > 100 {
		size = 100
	}
	n := len(args)
	query += " LIMIT $" + strconv.Itoa(n+1) + " OFFSET $" + strconv.Itoa(n+2)
	args = append(args, size+1, (page-1)*size)
	rows, err := s.Hub.Store.Pool.Query(r.Context(), query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0, size)
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		items = append(items, json.RawMessage(raw))
	}
	if err = rows.Err(); err != nil {
		return err
	}
	more := len(items) > size
	if more {
		items = items[:size]
	}
	return jsonResponse(w, 200, map[string]any{"items": items, "page": page, "page_size": size, "has_more": more})
}

func (s *Server) adminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/session", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return jsonResponse(w, 200, map[string]string{"environment": s.Config.Environment, "provider": s.Config.Provider, "actor": adminActor(r), "role": principal(r).Role})
	}))
	mux.HandleFunc("GET /admin/overview", s.admin(s.overview))
	mux.HandleFunc("GET /admin/connections", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		bindings := make([]domain.Binding, 0, len(s.Hub.Providers))
		for _, p := range s.Hub.Providers {
			bindings = append(bindings, p.Binding())
		}
		return jsonResponse(w, 200, map[string]any{"items": bindings})
	}))
	mux.HandleFunc("GET /admin/applications", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT jsonb_build_object('id',id,'name',name,'environment',environment,'active',active,'webhook_url',webhook_url,'created_at',created_at) FROM applications ORDER BY created_at DESC,id`)
	}))
	mux.HandleFunc("POST /admin/applications", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.ApplicationInput
		if err := decode(r, &in); err != nil {
			return err
		}
		out, err := s.Hub.CreateApplication(r.Context(), adminActor(r), in)
		if err != nil {
			return err
		}
		return jsonResponse(w, 201, out)
	}))
	mux.HandleFunc("PUT /admin/applications/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name       string `json:"name"`
			WebhookURL string `json:"webhook_url"`
			Active     bool   `json:"active"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.Hub.UpdateApplication(r.Context(), adminActor(r), r.PathValue("id"), in.Name, in.WebhookURL, in.Active); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"saved": true})
	}))
	mux.HandleFunc("POST /admin/applications/{id}/rotate-key", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		key, err := s.Hub.RotateApplicationKey(r.Context(), adminActor(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]string{"api_key": key})
	}))
	mux.HandleFunc("GET /admin/application-merchants", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT to_jsonb(am)||jsonb_build_object('application_name',a.name,'merchant_name',m.name) FROM application_merchants am JOIN applications a ON a.id=am.application_id JOIN merchants m ON m.id=am.merchant_id ORDER BY am.application_id,am.merchant_id`)
	}))
	mux.HandleFunc("POST /admin/application-merchants", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ApplicationID string `json:"application_id"`
			MerchantID    string `json:"merchant_id"`
			CanRefund     bool   `json:"can_refund"`
			Active        bool   `json:"active"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.Hub.LinkMerchant(r.Context(), adminActor(r), in.ApplicationID, in.MerchantID, in.CanRefund, in.Active); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"saved": true})
	}))
	mux.HandleFunc("GET /admin/merchants", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, "SELECT body FROM merchants ORDER BY body->>'created_at' DESC,id")
	}))
	mux.HandleFunc("POST /admin/merchants", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var m domain.Merchant
		if err := decode(r, &m); err != nil {
			return err
		}
		if m.ID != "" {
			return hub.Bad("新增商家不能指定 ID")
		}
		saved, err := s.Hub.SaveMerchant(r.Context(), adminActor(r), m)
		if err != nil {
			return err
		}
		return jsonResponse(w, 201, saved)
	}))
	mux.HandleFunc("PUT /admin/merchants/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var m domain.Merchant
		if err := decode(r, &m); err != nil {
			return err
		}
		m.ID = r.PathValue("id")
		saved, err := s.Hub.SaveMerchant(r.Context(), adminActor(r), m)
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, saved)
	}))
	mux.HandleFunc("GET /admin/merchants/{id}/readiness", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		appID := r.URL.Query().Get("application_id")
		m, err := store.Merchant(r.Context(), s.Hub.Store.Pool, r.PathValue("id"), false)
		if err != nil {
			return err
		}
		a, err := store.Agreement(r.Context(), s.Hub.Store.Pool, appID, m.ID)
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, struct {
			domain.Readiness
			Agreement domain.Agreement `json:"agreement"`
		}{domain.Ready(m, a, time.Now()), a})
	}))
	mux.HandleFunc("POST /admin/merchants/{id}/verify", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ApplicationID string `json:"application_id"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.Hub.VerifyMerchant(r.Context(), adminActor(r), in.ApplicationID, r.PathValue("id")); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"verified": true})
	}))
	mux.HandleFunc("GET /admin/agreements", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, "SELECT body FROM merchant_agreements ORDER BY effective_at DESC,version DESC,id")
	}))
	mux.HandleFunc("POST /admin/agreements", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var a domain.Agreement
		if err := decode(r, &a); err != nil {
			return err
		}
		saved, err := s.Hub.CreateAgreement(r.Context(), adminActor(r), a)
		if err != nil {
			return err
		}
		return jsonResponse(w, 201, saved)
	}))
	mux.HandleFunc("GET /admin/payments", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT body FROM payment_intents WHERE ($1='' OR business_order_no ILIKE '%'||$1||'%' OR id=$1) AND ($2='' OR merchant_id=$2) AND ($3='' OR status=$3) ORDER BY created_at DESC,id`, r.URL.Query().Get("q"), r.URL.Query().Get("merchant_id"), r.URL.Query().Get("status"))
	}))
	mux.HandleFunc("GET /admin/payments/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		p, err := store.Payment(r.Context(), s.Hub.Store.Pool, r.PathValue("id"), false)
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, p)
	}))
	mux.HandleFunc("POST /admin/payments/{id}/fulfillment", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		p, err := store.Payment(r.Context(), s.Hub.Store.Pool, r.PathValue("id"), false)
		if err != nil {
			return err
		}
		if err = s.Hub.ConfirmFulfillmentAs(r.Context(), p.ApplicationID, p.ID, adminActor(r)); err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("GET /admin/operations", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT o.body||jsonb_build_object('merchant_name',m.name,'business_order_no',p.business_order_no) FROM money_operations o JOIN payment_intents p ON p.id=o.payment_id JOIN merchants m ON m.id=p.merchant_id WHERE ($1='' OR o.kind=$1) AND ($2='' OR o.status=$2) ORDER BY o.created_at DESC,o.id`, r.URL.Query().Get("kind"), r.URL.Query().Get("status"))
	}))
	mux.HandleFunc("POST /admin/operations/{id}/query", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Hub.RefreshOperation(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"queried": true})
	}))
	mux.HandleFunc("POST /admin/operations/{id}/retry", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Reason string `json:"reason"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.Hub.RetryOperation(r.Context(), adminActor(r), r.PathValue("id"), in.Reason); err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("POST /admin/refunds", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.RefundInput
		if err := decode(r, &in); err != nil {
			return err
		}
		p, err := store.Payment(r.Context(), s.Hub.Store.Pool, in.PaymentID, false)
		if err != nil {
			return err
		}
		o, err := s.Hub.CreateRefund(r.Context(), p.ApplicationID, r.Header.Get("Idempotency-Key"), in)
		if err != nil {
			return err
		}
		if err = s.Hub.Store.Tx(r.Context(), func(tx pgx.Tx) error {
			return store.Audit(r.Context(), tx, adminActor(r), "refund.manually_requested", o.ID, map[string]any{"amount": in.Amount})
		}); err != nil {
			return err
		}
		return jsonResponse(w, 202, o)
	}))
	mux.HandleFunc("GET /admin/fund-facts", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT to_jsonb(f) FROM fund_facts f WHERE ($1='' OR payment_id=$1) ORDER BY created_at DESC,id`, r.URL.Query().Get("payment_id"))
	}))
	mux.HandleFunc("GET /admin/reconciliation-runs", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT to_jsonb(rr)-'lease_id'-'lease_until'||jsonb_build_object('merchant_name',m.name) FROM reconciliation_runs rr JOIN merchants m ON m.id=rr.merchant_id ORDER BY rr.created_at DESC,rr.id`)
	}))
	mux.HandleFunc("POST /admin/reconciliation-runs", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			MerchantID string `json:"merchant_id"`
			BillDate   string `json:"bill_date"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		ids, err := s.Hub.CreateReconciliation(r.Context(), adminActor(r), in.MerchantID, in.BillDate)
		if err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]any{"run_ids": ids})
	}))
	mux.HandleFunc("POST /admin/reconciliation-runs/{id}/retry", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Hub.RetryReconciliation(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("GET /admin/reconciliation-runs/{id}/bills/{kind}", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var b []byte
		if err := s.Hub.Store.Pool.QueryRow(r.Context(), "SELECT body FROM channel_bills WHERE run_id=$1 AND kind=$2", r.PathValue("id"), r.PathValue("kind")).Scan(&b); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=bill.csv")
		_, err := w.Write(b)
		return err
	}))
	mux.HandleFunc("GET /admin/differences", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT to_jsonb(d) FROM reconciliation_differences d WHERE ($1='' OR run_id=$1) ORDER BY created_at DESC,id`, r.URL.Query().Get("run_id"))
	}))
	mux.HandleFunc("POST /admin/differences/{id}/resolve", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Resolution string `json:"resolution"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.Hub.ResolveDifference(r.Context(), adminActor(r), r.PathValue("id"), in.Resolution); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"resolved": true})
	}))
	mux.HandleFunc("GET /admin/outbox", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, "SELECT to_jsonb(o)-'webhook_secret'-'lease_id'-'lease_until' FROM outbox o ORDER BY created_at DESC,id")
	}))
	mux.HandleFunc("POST /admin/outbox/{id}/retry", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Hub.RetryOutbox(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("GET /admin/inbox", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, "SELECT to_jsonb(i) FROM inbox i ORDER BY received_at DESC,event_id")
	}))
	mux.HandleFunc("GET /admin/audit", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, "SELECT to_jsonb(a) FROM audit_log a ORDER BY created_at DESC,id")
	}))
	if s.Config.Provider == "mock" && s.Config.Environment != "production" {
		mux.HandleFunc("POST /admin/mock/payments/{id}/complete", s.admin(func(w http.ResponseWriter, r *http.Request) error {
			p, err := store.Payment(r.Context(), s.Hub.Store.Pool, r.PathValue("id"), false)
			if err != nil {
				return err
			}
			o := p.Find(domain.Pay)
			if o == nil {
				return hub.Conflict("请先通过应用 API 创建支付尝试")
			}
			adapter, ok := s.Hub.Providers["mock"].(*mock.Mock)
			if !ok {
				return hub.Bad("Mock 未启用")
			}
			if err = adapter.CompletePayment(r.Context(), o.ChannelNo); err != nil {
				return err
			}
			if err = s.Hub.Store.Tx(r.Context(), func(tx pgx.Tx) error {
				if err := store.Schedule(r.Context(), tx, p.ID, time.Now()); err != nil {
					return err
				}
				return store.Audit(r.Context(), tx, adminActor(r), "mock.channel_payment_completed", p.ID, map[string]any{"mock": true})
			}); err != nil {
				return err
			}
			return jsonResponse(w, 202, map[string]bool{"accepted": true, "mock": true})
		}))
	}
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	var result []byte
	err := s.Hub.Store.Pool.QueryRow(r.Context(), `SELECT jsonb_build_object(
	'paid',COALESCE(SUM(amount) FILTER(WHERE kind='PAY'),0),'refunded',COALESCE(SUM(amount) FILTER(WHERE kind='REFUND'),0),
	'commission_collected',COALESCE(SUM(amount) FILTER(WHERE kind='SPLIT'),0),'commission_returned',COALESCE(SUM(amount) FILTER(WHERE kind='RETURN'),0),
	'payment_count',COUNT(*) FILTER(WHERE kind='PAY'),
	'pending_operations',(SELECT COUNT(*) FROM money_operations WHERE status IN ('UNKNOWN','PROCESSING') AND kind<>'PAY'),
	'failed_operations',(SELECT COUNT(*) FROM money_operations WHERE status='FAILED'),
	'open_differences',(SELECT COUNT(*) FROM reconciliation_differences WHERE status='OPEN'),
	'dead_webhooks',(SELECT COUNT(*) FROM outbox WHERE status='DEAD'),
	'merchant_count',(SELECT COUNT(*) FROM merchants),
	'channel_fees',(SELECT COALESCE(SUM((body->>'channel_fees')::bigint),0) FROM reconciliation_runs WHERE status IN ('SUCCEEDED','DIFFERENCES')),
	'commission_expected',(SELECT COALESCE(SUM((body->'commission'->>'expected')::bigint),0) FROM payment_intents WHERE status='SUCCEEDED')
	) FROM fund_facts`).Scan(&result)
	if err != nil {
		return err
	}
	var metrics map[string]any
	if err = json.Unmarshal(result, &metrics); err != nil {
		return err
	}
	var daily []byte
	err = s.Hub.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(jsonb_agg(row_to_json(d)),'[]') FROM (SELECT (occurred_at AT TIME ZONE 'Asia/Shanghai')::date AS date,
	COALESCE(SUM(amount) FILTER(WHERE kind='PAY'),0) AS paid,COALESCE(SUM(amount) FILTER(WHERE kind='REFUND'),0) AS refunded FROM fund_facts
	WHERE occurred_at>=now()-interval '14 days' GROUP BY date ORDER BY date) d`).Scan(&daily)
	if err != nil {
		return err
	}
	return jsonResponse(w, 200, map[string]any{"metrics": metrics, "daily": json.RawMessage(daily), "environment": s.Config.Environment, "provider": s.Config.Provider})
}
