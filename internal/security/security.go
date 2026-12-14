package security

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func Hash(s string) string   { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func Equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

type Vault struct{ aead cipher.AEAD }

func NewVault(key string) (*Vault, error) {
	b, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(b) != 32 {
		return nil, errors.New("HUB_MASTER_KEY 必须是 base64 编码的 32 字节密钥")
	}
	block, err := aes.NewCipher(b)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead}, nil
}

func (v *Vault) Seal(plaintext, context string) (string, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(v.aead.Seal(nonce, nonce, []byte(plaintext), []byte(context))), nil
}

func (v *Vault) Open(sealed, context string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(b) < v.aead.NonceSize() {
		return "", errors.New("密文无效")
	}
	n := v.aead.NonceSize()
	p, err := v.aead.Open(nil, b[:n], b[n:], []byte(context))
	return string(p), err
}

func SignWebhook(secret, eventID, timestamp string, body []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte("v1\n" + eventID + "\n" + timestamp + "\n"))
	h.Write(body)
	h.Write([]byte("\n"))
	return "v1=" + hex.EncodeToString(h.Sum(nil))
}

func VerifyWebhook(secret, eventID, timestamp, signature string, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || eventID == "" || now.Sub(time.Unix(ts, 0)) > 5*time.Minute || time.Unix(ts, 0).Sub(now) > 5*time.Minute {
		return errors.New("通知时间戳无效或已过期")
	}
	if !hmac.Equal([]byte(signature), []byte(SignWebhook(secret, eventID, timestamp, body))) {
		return errors.New("通知签名无效")
	}
	return nil
}

func ValidateWebhookURL(raw string, development bool) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(raw) > 2048 {
		return errors.New("Webhook 地址不合法")
	}
	if u.Scheme != "https" && !(development && u.Scheme == "http") {
		return errors.New("Webhook 必须使用 HTTPS")
	}
	if !development {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !public(ip) {
			return errors.New("Webhook 禁止使用非公网地址")
		}
	}
	return nil
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}

func WebhookClient(development bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 8 * time.Second, MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("Webhook DNS 无地址")
		}
		for _, ip := range ips {
			if !development && !public(ip) {
				return nil, errors.New("Webhook DNS 指向非公网地址")
			}
		}
		var last error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	return &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return errors.New("Webhook 不允许重定向") }}
}

func APIKey(appID string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return appID + "." + base64.RawURLEncoding.EncodeToString(b), nil
}
func ParseKey(key string) (string, error) {
	id, secret, ok := strings.Cut(key, ".")
	if !ok || !strings.HasPrefix(id, "app_") || len(secret) < 32 {
		return "", fmt.Errorf("应用凭证无效")
	}
	return id, nil
}
