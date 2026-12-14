package domain

import "time"

// A rate revision may change only the amount within a signed ceiling. The
// recipient, refund method, legal identity and permissions stay independent.
type FeeRule struct {
	ID              string    `json:"id"`
	ApplicationID   string    `json:"application_id"`
	AgreementID     string    `json:"agreement_id,omitempty"`
	Revision        int64     `json:"revision"`
	Mode            string    `json:"mode"`
	RateBP          int64     `json:"rate_bp"`
	CeilingBP       int64     `json:"ceiling_bp"`
	ReceiverAccount string    `json:"receiver_account"`
	ReceiverName    string    `json:"receiver_name"`
	EffectiveAt     time.Time `json:"effective_at"`
	Evidence        string    `json:"evidence"`
}

type FeeOffer struct {
	RuleID       string `json:"rule_id"`
	RateBP       int64  `json:"rate_bp"`
	CeilingBP    int64  `json:"ceiling_bp"`
	ReceiverName string `json:"receiver_name"`
	ReceiverTail string `json:"receiver_tail"`
}

func (f FeeRule) Offer() *FeeOffer {
	if f.ID == "" || len(f.ReceiverAccount) < 6 {
		return nil
	}
	return &FeeOffer{f.ID, f.RateBP, f.CeilingBP, f.ReceiverName, f.ReceiverAccount[len(f.ReceiverAccount)-4:]}
}
