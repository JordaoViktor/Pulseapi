package notifications

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

func EncryptConfig(key, plaintext []byte) (ciphertext, nonce []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, nil), nonce, nil
}

func DecryptConfig(key, ciphertext, nonce []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid nonce length")
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}

type SMTPConfig struct {
	To            []string `json:"to"`
	SubjectPrefix string   `json:"subject_prefix,omitempty"`
}

type WebhookConfig struct {
	WebhookURL string `json:"webhook_url"`
}

type ChannelConfig struct {
	To            []string `json:"to,omitempty"`
	SubjectPrefix string   `json:"subject_prefix,omitempty"`
	WebhookURL    string   `json:"webhook_url,omitempty"`
}

func Summarize(channelType string, cfg ChannelConfig) string {
	switch channelType {
	case "smtp":
		prefix := cfg.SubjectPrefix
		if prefix == "" {
			prefix = "PulseAPI"
		}
		return fmt.Sprintf("email to %d recipient(s), prefix %q", len(cfg.To), prefix)
	case "slack":
		return "Slack webhook " + maskedWebhook(cfg.WebhookURL)
	case "discord":
		return "Discord webhook " + maskedWebhook(cfg.WebhookURL)
	default:
		return "configured"
	}
}

func maskedWebhook(raw string) string {
	if len(raw) <= 12 {
		return "(redacted)"
	}
	return "…" + raw[len(raw)-6:]
}

var ErrPermanent = errors.New("permanent delivery error")

type DeliveryError struct {
	Permanent  bool
	RetryAfter int
	Err        error
}

func (e *DeliveryError) Error() string { return e.Err.Error() }
func (e *DeliveryError) Unwrap() error { return e.Err }
