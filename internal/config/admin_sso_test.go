package config

import (
	"strings"
	"testing"
)

func TestAdminSSOConfiguration(t *testing.T) {
	c := Config{Environment: "production", NotifyBaseURL: "https://pay.example.test", AdminToken: strings.Repeat("a", 40)}
	const id = "12345678-abcd-1234-abcd-0123456789ab"
	env := map[string]string{"ADMIN_SSO_SECRET": strings.Repeat("s", 40), "ADMIN_SSO_ISSUER": "https://portal.example.test"}
	get := func(k string) string { return env[k] }
	if got, err := c.adminSSO(get); err != nil || len(got.Grants) != 0 {
		t.Fatal("empty grants must deny everyone")
	}
	for _, grants := range []string{id + ":viewer," + id + ":finance", "*:super_admin", id + ":admin", "broken"} {
		env["ADMIN_SSO_GRANTS"] = grants
		if _, err := c.adminSSO(get); err == nil {
			t.Fatal("bad grant accepted")
		}
	}
	env["ADMIN_SSO_GRANTS"] = id + ":super_admin"
	if got, err := c.adminSSO(get); err != nil || got.Grants[id] != "super_admin" {
		t.Fatal("missing grant")
	}
	for _, issuer := range []string{"", "http://portal.example.test", "https://portal.example.test?test", "https://pay.example.test", "https://user@portal.example.test", "https://portal.example.test/path"} {
		env["ADMIN_SSO_ISSUER"] = issuer
		if _, err := c.adminSSO(get); err == nil {
			t.Error("invalid issuer accepted", issuer)
		}
	}
}
