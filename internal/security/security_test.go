package security

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestVaultBindsCiphertextToApplication(t *testing.T) {
	v, err := NewVault(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s, err := v.Seal("secret", "app_a")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := v.Open(s, "app_a"); err != nil || p != "secret" {
		t.Fatal(p, err)
	}
	if _, err = v.Open(s, "app_b"); err == nil {
		t.Fatal("ciphertext transplanted across apps")
	}
}

func TestWebhookSignatureAndFreshness(t *testing.T) {
	now := time.Unix(1700000000, 0)
	body := []byte(`{"id":"evt_a"}`)
	ts := "1700000000"
	sig := SignWebhook("s", "evt_a", ts, body)
	if err := VerifyWebhook("s", "evt_a", ts, sig, body, now); err != nil {
		t.Fatal(err)
	}
	if VerifyWebhook("s", "evt_a", ts, sig, []byte(`{}`), now) == nil {
		t.Fatal("tampering accepted")
	}
	if VerifyWebhook("s", "evt_a", ts, sig, body, now.Add(6*time.Minute)) == nil {
		t.Fatal("expired notification accepted")
	}
}

func TestWebhookDestinations(t *testing.T) {
	for _, raw := range []string{"http://example.com", "https://127.0.0.1/x", "https://169.254.169.254/x", "https://100.100.100.200/x", "https://user:pass@example.com"} {
		if ValidateWebhookURL(raw, false) == nil {
			t.Fatalf("unsafe URL %s", raw)
		}
	}
	if err := ValidateWebhookURL("http://127.0.0.1:8090/hook", true); err != nil {
		t.Fatal(err)
	}
}
