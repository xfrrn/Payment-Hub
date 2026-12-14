package httpapi

import (
	"net/http"
	"payment-hub/internal/hub"
)

const documentPath = "/v1/merchant-onboarding/{scope}/documents"

func (s *Server) onboardingRoutes(mux *http.ServeMux) {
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
		if err := s.Hub.SaveOnboardingPolicy(r.Context(), r.PathValue("id"), policy); err != nil {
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
