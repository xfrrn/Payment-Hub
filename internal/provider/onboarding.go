package provider

import (
	"context"
	"errors"
)

// Only a real partner connection may offer this capability. No simulated approvals.
type Onboarding interface {
	UploadDocument(context.Context, []byte, string) (string, error)
	Apply(context.Context, string, Application) (int64, error)
	ApplicationStatus(context.Context, string) (ApplicationStatus, error)
}

var ErrInvalidApplication = errors.New("微信支付未接受申请资料")

type Application struct {
	AppID          string        `json:"app_id"`
	SubjectType    string        `json:"subject_type"`
	LegalName      string        `json:"legal_name"`
	CreditCode     string        `json:"credit_code"`
	Representative string        `json:"representative"`
	ShortName      string        `json:"short_name"`
	ServicePhone   string        `json:"service_phone"`
	Mobile         string        `json:"mobile"`
	Email          string        `json:"email"`
	License        string        `json:"license"`
	IDFront        string        `json:"id_front"`
	IDBack         string        `json:"id_back"`
	IDNumber       string        `json:"id_number"`
	Address        string        `json:"address"`
	Begin          string        `json:"begin"`
	End            string        `json:"end"`
	Bank           string        `json:"bank"`
	Branch         string        `json:"branch"`
	Personal       bool          `json:"personal"`
	AccountNumber  string        `json:"account_number"`
	Industry       string        `json:"industry"`
	SettlementID   string        `json:"-"`
	Qualifications []string      `json:"qualifications"`
	Screenshots    []string      `json:"screenshots"`
	SoleOwner      bool          `json:"sole_owner"`
	Beneficiaries  []Beneficiary `json:"beneficiaries"`
}

type Beneficiary struct {
	Name     string `json:"name"`
	IDNumber string `json:"id_number"`
	Address  string `json:"address"`
	Begin    string `json:"begin"`
	End      string `json:"end"`
	Front    string `json:"front"`
	Back     string `json:"back"`
}

type ApplicationStatus struct {
	Code     string  `json:"business_code"`
	ID       int64   `json:"applyment_id"`
	State    string  `json:"applyment_state"`
	SubMchID string  `json:"sub_mchid"`
	SignURL  string  `json:"sign_url"`
	Issues   []Issue `json:"audit_detail"`
}

type Issue struct {
	Field  string `json:"field_name"`
	Reason string `json:"reject_reason"`
}
