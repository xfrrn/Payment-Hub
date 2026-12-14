package httpapi

import (
	"net/http"
	"payment-hub/internal/hub"
)

const documentPath = "/v1/merchant-onboarding/{scope}/documents"

func (s *Server) onboardingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/onboardings", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, `SELECT jsonb_build_object('application',a.name,'short_name',o.short_name,'state',o.state,'updated_at',o.updated_at,
      'attention',CASE
        WHEN o.state<>'FINISHED' THEN ''
        WHEN NOT a.active OR l.active IS NOT TRUE THEN '应用或商家关系已停用'
        WHEN (m.body->>'risk_blocked')::boolean THEN '存在交易风险限制'
        WHEN g.id IS NULL THEN '核对服务费协议与商家确认'
        WHEN COALESCE(m.body->>'verified_legal_name','')='' OR NOT (m.body->>'account_active')::boolean
          OR NOT (m.body->>'provider_bound')::boolean THEN '核实收款主体和服务商受理关系'
        WHEN NOT (m.body->>'appid_bound')::boolean OR NOT (m.body->>'payment_enabled')::boolean THEN '核实小程序关联及支付产品'
        WHEN NOT (m.body->>'split_product_enabled')::boolean OR NOT (m.body->>'split_authorized')::boolean THEN '检查分账产品和商户授权'
        WHEN m.body->>'verified_at' IS NULL OR (m.body->>'verified_at')::timestamptz < now()-interval '24 hours'
          OR m.body->>'verified_receiver' IS DISTINCT FROM g.body->>'receiver_account' THEN '重新核验分账比例与接收方'
        WHEN NOT (m.body->>'return_authorized')::boolean THEN '核实接收方回退授权'
        WHEN NOT l.can_refund OR NOT (m.body->>'api_refund_authorized')::boolean THEN '核实服务商和应用退款权限'
        ELSE '' END)
      FROM merchant_onboardings o JOIN applications a ON a.id=o.application_id
      LEFT JOIN merchants m ON m.id=o.merchant_id
      LEFT JOIN application_merchants l ON l.application_id=o.application_id AND l.merchant_id=m.id
      LEFT JOIN LATERAL (SELECT id,body FROM merchant_agreements
        WHERE application_id=o.application_id AND merchant_id=m.id AND effective_at<=now()
        ORDER BY effective_at DESC,version DESC LIMIT 1) g ON true
      ORDER BY o.updated_at DESC,o.application_id,o.scope`)
	}))
	mux.HandleFunc("GET /admin/applications/{id}/onboarding", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		policy, err := s.Hub.OnboardingPolicy(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, policy)
	}))
	mux.HandleFunc("PUT /admin/applications/{id}/onboarding", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var policy hub.OnboardingPolicy
		if err := decode(r, &policy); err != nil {
			return err
		}
		if err := s.Hub.SaveOnboardingPolicy(r.Context(), adminActor(r), r.PathValue("id"), policy); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"saved": true})
	}))
	mux.HandleFunc("GET /v1/merchant-onboarding/{scope}", s.app(func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.Hub.OnboardingStatus(r.Context(), application(r), r.PathValue("scope"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, out)
	}))
	mux.HandleFunc("POST "+documentPath, s.app(func(w http.ResponseWriter, r *http.Request) error {
		var d hub.DocumentInput
		if err := decode(r, &d); err != nil {
			return err
		}
		token, err := s.Hub.UploadDocument(r.Context(), application(r), r.PathValue("scope"), d)
		if err != nil {
			return err
		}
		return jsonResponse(w, 201, map[string]string{"receipt": token})
	}))
	mux.HandleFunc("POST /v1/merchant-onboarding/{scope}", s.app(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.OnboardingSubmission
		if err := decode(r, &in); err != nil {
			return err
		}
		out, err := s.Hub.SubmitOnboarding(r.Context(), application(r), r.PathValue("scope"), in)
		if err != nil {
			return err
		}
		return jsonResponse(w, 202, out)
	}))
}
