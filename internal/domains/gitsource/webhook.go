package gitsource

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"gorm.io/gorm"
)

// pushPayload models the shared subset of GitHub/Gitea/Forgejo/Gitee/GitLab
// push webhook bodies used for branch/commit extraction.
type pushPayload struct {
	Ref         string `json:"ref"`
	After       string `json:"after"`
	CheckoutSHA string `json:"checkout_sha"`
	Deleted     bool   `json:"deleted"`
}

const (
	hubSignatureHeader    = "X-Hub-Signature-256"
	yummeSignatureHeader  = "X-Yumme-Signature-256"
	gitlabTokenHeader     = "X-Gitlab-Token"
	signatureSchemePrefix = "sha256="
	// maxSignatureHeaderBytes bounds header parsing; valid values are
	// "sha256=" + 64 hex characters.
	maxSignatureHeaderBytes = 128
)

// VerifyAndParseWebhook authenticates an incoming push webhook and converts it
// into a build trigger event. The webhook token selects the application; the
// signature must match the stored webhook secret:
//
//   - GitHub/Gitea/Forgejo: X-Hub-Signature-256: sha256=<hex HMAC-SHA256>
//   - Gitee/generic: X-Yumme-Signature-256: sha256=<hex HMAC-SHA256>
//   - GitLab: X-Gitlab-Token: <shared secret> (constant-time comparison)
//
// Unknown tokens, disabled webhooks, missing or invalid signatures yield
// ErrWebhookUnauthorized. Authentic pushes that must not build (branch
// mismatch, branch deletion, zero SHA) return Ignored=true with a Reason.
func (s *Service) VerifyAndParseWebhook(webhookToken string, headers http.Header, body []byte) (WebhookEvent, error) {
	if webhookToken == "" {
		return WebhookEvent{}, ErrWebhookUnauthorized
	}
	var value record
	// The task contract passes no context here; webhook handling is a bounded
	// single-row lookup, so the background context is intentional.
	err := s.db.WithContext(context.Background()).Where("webhook_token = ?", webhookToken).Take(&value).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return WebhookEvent{}, ErrWebhookUnauthorized
	}
	if err != nil {
		return WebhookEvent{}, err
	}
	if !value.WebhookEnabled {
		return WebhookEvent{}, ErrWebhookUnauthorized
	}
	secret, err := s.decryptWebhookSecret(value)
	if err != nil {
		return WebhookEvent{}, err
	}
	if !verifySignature(secret, headers, body) {
		return WebhookEvent{}, ErrWebhookUnauthorized
	}
	var payload pushPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return WebhookEvent{}, invalid("webhook payload 不是合法 JSON")
	}
	ignored := func(reason string) (WebhookEvent, error) {
		return WebhookEvent{Ignored: true, Reason: reason}, nil
	}
	branch, ok := strings.CutPrefix(payload.Ref, "refs/heads/")
	if !ok {
		return ignored("not a branch push")
	}
	if branch != value.Branch {
		return ignored("branch " + branch + " does not match configured branch " + value.Branch)
	}
	if payload.Deleted {
		return ignored("branch deleted")
	}
	commit := payload.After
	if commit == "" {
		commit = payload.CheckoutSHA
	}
	if commit == "" || zeroRE.MatchString(commit) {
		return ignored("zero commit SHA")
	}
	if !commitRE.MatchString(commit) {
		return ignored("invalid commit SHA")
	}
	return WebhookEvent{
		WorkspaceID:   value.WorkspaceID,
		ApplicationID: value.ApplicationID,
		RepoURL:       value.RepoURL,
		Branch:        branch,
		CommitSHA:     commit,
		AutoDeploy:    value.AutoDeploy,
		DeliveryID:    deliveryID(headers),
		TriggerUserID: triggerUserID(value),
	}, nil
}

// verifySignature checks the push signature in constant time against secret.
func verifySignature(secret string, headers http.Header, body []byte) bool {
	if header := headers.Get(hubSignatureHeader); header != "" {
		return verifyHMACSignature(secret, body, header)
	}
	if header := headers.Get(yummeSignatureHeader); header != "" {
		return verifyHMACSignature(secret, body, header)
	}
	if header := headers.Get(gitlabTokenHeader); header != "" {
		// Constant-time string equality; only length leaks.
		return hmac.Equal([]byte(header), []byte(secret))
	}
	return false
}

// verifyHMACSignature validates a "sha256=<hex>" HMAC-SHA256 header value.
func verifyHMACSignature(secret string, body []byte, header string) bool {
	if len(header) > maxSignatureHeaderBytes {
		return false
	}
	encoded, ok := strings.CutPrefix(header, signatureSchemePrefix)
	if !ok {
		return false
	}
	given, err := hex.DecodeString(encoded)
	if err != nil || len(given) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), given)
}

// deliveryID extracts the provider delivery identifier when present.
func deliveryID(headers http.Header) string {
	for _, name := range []string{"X-GitHub-Delivery", "X-Gitea-Delivery", "X-Gitee-Delivery", "X-Gitlab-Event-UUID"} {
		if value := strings.TrimSpace(headers.Get(name)); value != "" {
			return value
		}
	}
	return ""
}
