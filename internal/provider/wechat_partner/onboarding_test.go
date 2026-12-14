package wechat_partner

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wechatpay-apiv3/wechatpay-go/utils"
	"payment-hub/internal/provider"
)

func TestPartnerApplicationEncryption(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	w := Wechat{publicKey: &key.PublicKey}
	a := provider.Application{AppID: "wx0000000000000001", SubjectType: "enterprise", LegalName: "测试有限公司", Representative: "法人代表", IDNumber: "110101199001010000", Address: "证件住址", Mobile: "13800138000", Email: "owner@example.com", AccountNumber: "13333222000", SettlementID: "123", Industry: "测试", Beneficiaries: []provider.Beneficiary{{Name: "受益人姓名", Address: "受益人住址", IDNumber: "110101198001010000"}}}
	for _, personal := range []bool{false, true} {
		if personal {
			a.Personal = true
			a.SubjectType = "individual_business"
			a.Beneficiaries = nil
			a.Address = ""
		}
		body, err := w.applicationBody("sp_123", a)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		for _, s := range []string{a.AccountNumber, a.IDNumber, a.Mobile, a.Email, "证件住址", "受益人姓名", "受益人住址", "110101198001010000"} {
			if strings.Contains(text, s) {
				t.Fatal("sensitive field was not encrypted")
			}
		}
		if !strings.Contains(text, `"mini_program_sub_appid":"`+a.AppID+`"`) || !strings.Contains(text, `"sales_scenes_type":["SALES_SCENES_MINI_PROGRAM"]`) {
			t.Fatal("missing mini program")
		}
		account := body["bank_account_info"].(map[string]string)
		expected := a.LegalName
		if personal {
			expected = a.Representative
		}
		name, err := utils.DecryptOAEP(account["account_name"], key)
		if err != nil || name != expected {
			t.Fatal("wrong account owner")
		}
		contact := body["contact_info"].(map[string]string)
		name, err = utils.DecryptOAEP(contact["contact_name"], key)
		if err != nil || name != a.Representative {
			t.Fatal("wrong administrator")
		}
	}
}
