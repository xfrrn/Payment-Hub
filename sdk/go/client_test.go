package paymenthub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientPreservesIdempotencyAndIntegerAmount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") != "business-order-123" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("missing authentication or idempotency")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"pi_a","amount":10000,"status":"QUEUED"}`))
	}))
	defer server.Close()
	client, err := New(server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	p, err := client.CreateIntent(context.Background(), "business-order-123", IntentInput{Amount: 10000})
	if err != nil || p.Amount != 10000 {
		t.Fatal(p, err)
	}
}
