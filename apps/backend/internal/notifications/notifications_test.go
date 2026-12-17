package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEncryptDecryptConfig(t *testing.T) {
	key := bytes.Repeat([]byte("a"), 32)
	plain := []byte(`{"to":["ops@example.test"]}`)
	ct, nonce, err := EncryptConfig(key, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptConfig(key, ct, nonce)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("roundtrip failed: %v %s", err, got)
	}
	if bytes.Contains(ct, plain) {
		t.Fatal("ciphertext must not contain plaintext")
	}
	// Nonce must be random per encryption.
	_, nonce2, _ := EncryptConfig(key, plain)
	if bytes.Equal(nonce, nonce2) {
		t.Fatal("nonce reused")
	}
	if _, err := DecryptConfig(bytes.Repeat([]byte("b"), 32), ct, nonce); err == nil {
		t.Fatal("expected authentication failure with wrong key")
	}
}

func TestValidateChannel(t *testing.T) {
	valid := []struct {
		typ string
		cfg ChannelConfig
	}{
		{"smtp", ChannelConfig{To: []string{"ops@example.test"}}},
		{"slack", ChannelConfig{WebhookURL: "https://hooks.slack.com/services/T000/B000/XXXX"}},
		{"discord", ChannelConfig{WebhookURL: "https://discord.com/api/webhooks/123/abc"}},
	}
	for _, tc := range valid {
		if _, err := ValidateChannel(tc.typ, tc.cfg); err != nil {
			t.Errorf("expected valid %s: %v", tc.typ, err)
		}
	}
	invalid := []struct {
		typ string
		cfg ChannelConfig
	}{
		{"smtp", ChannelConfig{}},
		{"smtp", ChannelConfig{To: []string{"not-an-email"}}},
		{"slack", ChannelConfig{WebhookURL: "http://hooks.slack.com/services/T/B/C"}},
		{"slack", ChannelConfig{WebhookURL: "https://evil.example.com/services/T/B/C"}},
		{"slack", ChannelConfig{WebhookURL: "https://hooks.slack.com/other"}},
		{"slack", ChannelConfig{WebhookURL: "https://hooks.slack.com/services/T/B/C?x=1"}},
		{"discord", ChannelConfig{WebhookURL: "https://discord.com/api/webhooks/"}},
		{"discord", ChannelConfig{WebhookURL: "https://discordapp.net/api/webhooks/1/2"}},
		{"other", ChannelConfig{}},
	}
	for i, tc := range invalid {
		if _, err := ValidateChannel(tc.typ, tc.cfg); err == nil {
			t.Errorf("case %d: expected invalid %s %+v", i, tc.typ, tc.cfg)
		}
	}
}

func TestBuildMessage(t *testing.T) {
	at := "2026-01-01T00:00:00Z"
	raw := json.RawMessage(`{"incident_id":"i1","monitor_id":"m1","monitor_name":"Docs API","reason":"timeout","opened_at":"` + at + `"}`)
	msg, err := BuildMessage(EventIncidentOpened, raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.Subject, "Docs API") || !strings.Contains(msg.Body, "timeout") {
		t.Fatalf("unexpected message: %+v", msg)
	}
	if _, err := BuildMessage("unknown.event", raw); err == nil {
		t.Fatal("expected unknown event error")
	}
}

func TestWebhookSenderStatusHandling(t *testing.T) {
	cases := []struct {
		status     int
		retry      string
		permanent  bool
		retryAfter int
	}{
		{204, "", false, 0},
		{429, "7", false, 7},
		{500, "", false, 0},
		{400, "", true, 0},
		{404, "", true, 0},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.status == 204 {
				w.WriteHeader(204)
				return
			}
			if tc.retry != "" {
				w.Header().Set("Retry-After", tc.retry)
			}
			w.WriteHeader(tc.status)
		}))
		sender := &WebhookSender{Client: srv.Client()}
		err := sender.Send(context.Background(), "slack", ChannelConfig{WebhookURL: srv.URL}, Message{Body: "hi"})
		srv.Close()
		if tc.status == 204 {
			if err != nil {
				t.Fatalf("expected success, got %v", err)
			}
			continue
		}
		de, ok := err.(*DeliveryError)
		if !ok {
			t.Fatalf("status %d: expected DeliveryError, got %v", tc.status, err)
		}
		if de.Permanent != tc.permanent || de.RetryAfter != tc.retryAfter {
			t.Fatalf("status %d: got %+v want permanent=%v retry=%d", tc.status, de, tc.permanent, tc.retryAfter)
		}
	}
}

func TestSMTPMessageFormattingNoSecretLeak(t *testing.T) {
	// Verify header injection is sanitized.
	if got := sanitizeHeader("hello\r\nBcc: evil@example.test"); strings.Contains(got, "\n") || strings.Contains(got, "\r") {
		t.Fatalf("header not sanitized: %q", got)
	}
}
