// Package paymenthub is the server-side client for Payment Hub. Never ship application credentials to a browser or mini program.
package paymenthub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"payment-hub/internal/domain"
	"payment-hub/internal/security"
)

type Payment = domain.Payment
type Operation = domain.Operation
type Readiness = domain.Readiness
type Commission = domain.Commission

type Client struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

func New(baseURL, apiKey string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid Payment Hub URL")
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), APIKey: apiKey, HTTPClient: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Payment Hub redirect rejected") }}}, nil
}

type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Payment Hub HTTP %d: %s", e.StatusCode, e.Message)
}

func (c *Client) do(ctx context.Context, method, path, key string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+c.APIKey)
	if input != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	response, err := c.HTTPClient.Do(r)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var problem struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&problem)
		return &APIError{response.StatusCode, problem.Error.Message}
	}
	if output == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		return err
	}
	return json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(output)
}

type IntentInput struct {
	MerchantID      string             `json:"merchant_id"`
	BusinessOrderNo string             `json:"business_order_no"`
	Amount          int64              `json:"amount"`
	Currency        string             `json:"currency"`
	Description     string             `json:"description"`
	Expected        *IntentExpectation `json:"expected,omitempty"`
}
type IntentExpectation struct {
	ConnectionID      string `json:"connection_id"`
	Provider          string `json:"provider"`
	SubMchID          string `json:"sub_mchid"`
	SubAppID          string `json:"sub_appid"`
	AgreementID       string `json:"agreement_id"`
	AgreementVersion  int64  `json:"agreement_version"`
	VerifiedLegalName string `json:"verified_legal_name,omitempty"`
	RefundStrategy    string `json:"refund_strategy"`
}
type AttemptInput struct {
	Scene  string `json:"scene"`
	OpenID string `json:"openid,omitempty"`
}
type RefundInput struct {
	PaymentID        string `json:"payment_intent_id"`
	BusinessRefundNo string `json:"business_refund_no"`
	Amount           int64  `json:"amount"`
	Reason           string `json:"reason"`
}
type RefundResult struct {
	Refund     Operation   `json:"refund"`
	Commission Commission  `json:"commission"`
	Operations []Operation `json:"operations"`
}

func (c *Client) CreateIntent(ctx context.Context, key string, in IntentInput) (Payment, error) {
	var out Payment
	err := c.do(ctx, "POST", "/v1/payment-intents", key, in, &out)
	return out, err
}
func (c *Client) CreateAttempt(ctx context.Context, id string, in AttemptInput) (Payment, error) {
	var out Payment
	err := c.do(ctx, "POST", "/v1/payment-intents/"+url.PathEscape(id)+"/attempts", "", in, &out)
	return out, err
}
func (c *Client) Payment(ctx context.Context, id string) (Payment, error) {
	var out Payment
	err := c.do(ctx, "GET", "/v1/payment-intents/"+url.PathEscape(id), "", nil, &out)
	return out, err
}
func (c *Client) CreateRefund(ctx context.Context, key string, in RefundInput) (Operation, error) {
	var out Operation
	err := c.do(ctx, "POST", "/v1/refunds", key, in, &out)
	return out, err
}
func (c *Client) Refund(ctx context.Context, id string) (RefundResult, error) {
	var out RefundResult
	err := c.do(ctx, "GET", "/v1/refunds/"+url.PathEscape(id), "", nil, &out)
	return out, err
}
func (c *Client) ConfirmFulfillment(ctx context.Context, id string) error {
	return c.do(ctx, "POST", "/v1/payment-intents/"+url.PathEscape(id)+"/fulfillment-confirmations", "", struct{}{}, nil)
}
func (c *Client) Cancel(ctx context.Context, id string) error {
	return c.do(ctx, "POST", "/v1/payment-intents/"+url.PathEscape(id)+"/cancel", "", struct{}{}, nil)
}
func (c *Client) MerchantReadiness(ctx context.Context, id string) (Readiness, error) {
	var out Readiness
	err := c.do(ctx, "GET", "/v1/merchants/"+url.PathEscape(id)+"/readiness", "", nil, &out)
	return out, err
}

type Event struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	Version    string          `json:"version"`
	OccurredAt time.Time       `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

func VerifyWebhook(secret string, headers http.Header, body []byte, now time.Time) (Event, error) {
	var event Event
	if headers.Get("Payment-Hub-Version") != "v1" {
		return event, errors.New("unsupported webhook version")
	}
	if err := security.VerifyWebhook(secret, headers.Get("Payment-Hub-Event-ID"), headers.Get("Payment-Hub-Timestamp"), headers.Get("Payment-Hub-Signature"), body, now); err != nil {
		return event, err
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return event, err
	}
	if event.ID != headers.Get("Payment-Hub-Event-ID") || event.Version != "2026-01" {
		return event, errors.New("webhook envelope mismatch")
	}
	return event, nil
}
