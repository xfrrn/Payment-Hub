package wechat_partner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/wechatpay-apiv3/wechatpay-go/services/fileuploader"
	"github.com/wechatpay-apiv3/wechatpay-go/utils"
	"payment-hub/internal/provider"
)

const applymentPath = "/v3/applyment4sub/applyment/"

var _ provider.Onboarding = (*Wechat)(nil)

func (w *Wechat) UploadDocument(ctx context.Context, b []byte, mime string) (string, error) {
	name := "document.jpg"
	if mime == "image/png" {
		name = "document.png"
	}
	uploader := fileuploader.ImageUploader{Client: w.client}
	out, res, err := uploader.Upload(ctx, bytes.NewReader(b), name, mime)
	if res != nil && res.Response != nil {
		defer res.Response.Body.Close()
	}
	if err != nil || out == nil || out.MediaId == nil || *out.MediaId == "" {
		return "", errors.New("微信支付图片上传失败")
	}
	return *out.MediaId, nil
}

func (w *Wechat) applicationBody(code string, a provider.Application) (map[string]any, error) {
	// Encrypt only the fields designated by WeChat. The license fields are ordinary strings.
	var encryptionErr error
	seal := func(v string) string {
		if encryptionErr != nil {
			return ""
		}
		var ciphertext string
		ciphertext, encryptionErr = utils.EncryptOAEPWithPublicKey(v, w.publicKey)
		return ciphertext
	}
	typ := "SUBJECT_TYPE_ENTERPRISE"
	if a.SubjectType == "individual_business" {
		typ = "SUBJECT_TYPE_INDIVIDUAL"
	}
	card := map[string]string{
		"id_card_copy": a.IDFront, "id_card_national": a.IDBack, "id_card_name": seal(a.Representative),
		"id_card_number": seal(a.IDNumber), "card_period_begin": a.Begin, "card_period_end": a.End,
	}
	if a.Address != "" {
		card["id_card_address"] = seal(a.Address)
	}
	subject := map[string]any{
		"subject_type":          typ,
		"business_license_info": map[string]string{"license_copy": a.License, "license_number": a.CreditCode, "merchant_name": a.LegalName, "legal_person": a.Representative},
		"identity_info":         map[string]any{"id_doc_type": "IDENTIFICATION_TYPE_IDCARD", "id_card_info": card},
	}
	if len(a.Beneficiaries) > 0 {
		owners := make([]map[string]string, 0, len(a.Beneficiaries))
		for _, p := range a.Beneficiaries {
			owners = append(owners, map[string]string{
				"ubo_id_doc_type": "IDENTIFICATION_TYPE_IDCARD", "ubo_id_doc_copy": p.Front, "ubo_id_doc_copy_back": p.Back,
				"ubo_id_doc_name": seal(p.Name), "ubo_id_doc_number": seal(p.IDNumber), "ubo_id_doc_address": seal(p.Address),
				"ubo_period_begin": p.Begin, "ubo_period_end": p.End,
			})
		}
		subject["ubo_info_list"] = owners
	}
	bankType, accountName := "BANK_ACCOUNT_TYPE_CORPORATE", a.LegalName
	if a.Personal {
		bankType, accountName = "BANK_ACCOUNT_TYPE_PERSONAL", a.Representative
	}
	bank := map[string]string{"bank_account_type": bankType, "account_bank": a.Bank, "account_name": seal(accountName), "account_number": seal(a.AccountNumber)}
	if a.Branch != "" {
		bank["bank_name"] = a.Branch
	}
	settlement := map[string]any{"settlement_id": a.SettlementID, "qualification_type": a.Industry}
	if len(a.Qualifications) > 0 {
		settlement["qualifications"] = a.Qualifications
	}
	mini := map[string]any{"mini_program_sub_appid": a.AppID}
	if len(a.Screenshots) > 0 {
		mini["mini_program_pics"] = a.Screenshots
	}
	body := map[string]any{
		"business_code":   code,
		"contact_info":    map[string]string{"contact_type": "LEGAL", "contact_name": seal(a.Representative), "mobile_phone": seal(a.Mobile), "contact_email": seal(a.Email)},
		"subject_info":    subject,
		"business_info":   map[string]any{"merchant_shortname": a.ShortName, "service_phone": a.ServicePhone, "sales_info": map[string]any{"sales_scenes_type": []string{"SALES_SCENES_MINI_PROGRAM"}, "mini_program_info": mini}},
		"settlement_info": settlement, "bank_account_info": bank,
	}
	if encryptionErr != nil {
		return nil, provider.ErrInvalidApplication
	}
	return body, nil
}

func (w *Wechat) Apply(ctx context.Context, code string, a provider.Application) (int64, error) {
	body, err := w.applicationBody(code, a)
	if err != nil {
		return 0, err
	}
	raw, err := w.call(ctx, http.MethodPost, applymentPath, nil, body, true)
	if err != nil {
		return 0, err
	}
	var result struct {
		ID int64 `json:"applyment_id"`
	}
	if json.Unmarshal(raw, &result) != nil || result.ID <= 0 {
		return 0, errors.New("微信进件申请单号无效")
	}
	return result.ID, nil
}

func (w *Wechat) ApplicationStatus(ctx context.Context, code string) (provider.ApplicationStatus, error) {
	var out provider.ApplicationStatus
	raw, err := w.call(ctx, http.MethodGet, applymentPath+"business_code/"+url.PathEscape(code), nil, nil, false)
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &out) != nil || out.Code != code || out.ID <= 0 {
		return provider.ApplicationStatus{}, errors.New("微信进件查询结果不匹配")
	}
	return out, nil
}
