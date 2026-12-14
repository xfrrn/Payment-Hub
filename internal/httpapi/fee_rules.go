package httpapi

import (
	"net/http"

	"payment-hub/internal/domain"
	"payment-hub/internal/hub"
)

func (s *Server) feeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/fee-settings", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.Hub.FeeSettings(r.Context(), r.URL.Query().Get("application_id"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, out)
	}))
	mux.HandleFunc("GET /admin/fee-rules", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		return s.list(w, r, "SELECT body FROM fee_rules WHERE application_id=$1 ORDER BY revision DESC", r.URL.Query().Get("application_id"))
	}))
	mux.HandleFunc("POST /admin/fee-rules", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		var rule domain.FeeRule
		if err := decode(r, &rule); err != nil {
			return err
		}
		out, err := s.Hub.PublishFeeRule(r.Context(), adminActor(r), rule)
		if err != nil {
			return err
		}
		return jsonResponse(w, 201, out)
	}))
	mux.HandleFunc("POST /v1/merchant-onboarding/{scope}/accept-fees", s.app(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.FeeAcceptance
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.Hub.AcceptFees(r.Context(), application(r), r.PathValue("scope"), in); err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]bool{"accepted": true})
	}))
}
