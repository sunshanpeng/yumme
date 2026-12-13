package security

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// buildSourceGrantTokenPrefix marks stateless build source grant tokens and
	// is never part of the signed payload.
	buildSourceGrantTokenPrefix = "ym_sbg_"
	// buildSourceGrantHKDFLabel is the HKDF info label for deriving the grant
	// MAC key from the master key. It is domain-separated from the AEAD, SIV
	// and instance-data-key labels so no derived key can serve another role.
	buildSourceGrantHKDFLabel = "yumme/build-source-grant/hmac-sha256/v1"
	// buildSourceGrantMACKeySize is the HMAC-SHA256 key length in bytes.
	buildSourceGrantMACKeySize = 32
	// buildSourceGrantMaxTokenLen bounds parse work before any cryptography.
	buildSourceGrantMaxTokenLen = 1024
)

// ErrInvalidBuildSourceGrant is returned by VerifyBuildSourceGrant for every
// malformed, tampered, wrong-key or expired token, so callers can branch on it
// with errors.Is without distinguishing rejection reasons.
var ErrInvalidBuildSourceGrant = errors.New("invalid or expired build source grant")

// BuildSourceGrantClaims identifies one build attempt authorized to fetch a
// source snapshot on one node. Tokens carrying these claims are stateless:
// verification needs only the master key, with no grant table row.
type BuildSourceGrantClaims struct {
	BuildID    string    `json:"b"`
	AttemptID  string    `json:"a"`
	SnapshotID string    `json:"s"`
	NodeID     string    `json:"n"`
	ExpiresAt  time.Time `json:"e"`
}

// grantPayloadJSON serializes the claims with ExpiresAt normalized to UTC so
// the JSON bytes — and therefore the whole token — are fully deterministic:
// identical claims always sign to identical tokens, keeping re-applied
// Kubernetes temp Secrets idempotent across attempt retries.
func grantPayloadJSON(claims BuildSourceGrantClaims) ([]byte, error) {
	normalized := claims
	normalized.ExpiresAt = normalized.ExpiresAt.UTC()
	return json.Marshal(normalized)
}

// buildSourceGrantMACKey derives the HMAC-SHA256 signing key from the master
// key via HKDF with a dedicated domain-separation label.
func (b *SecretBox) buildSourceGrantMACKey() ([]byte, error) {
	if b == nil || len(b.masterKey) != secretKeySize {
		return nil, errors.New("secret box master key is invalid")
	}
	return hkdf.Key(sha256.New, b.masterKey, nil, buildSourceGrantHKDFLabel, buildSourceGrantMACKeySize)
}

// validateBuildSourceGrantClaims rejects claims that cannot form a meaningful
// grant: all four identifiers must be non-empty and expiry must be set.
func validateBuildSourceGrantClaims(claims BuildSourceGrantClaims) error {
	if claims.BuildID == "" || claims.AttemptID == "" || claims.SnapshotID == "" || claims.NodeID == "" {
		return errors.New("build source grant identifiers must be non-empty")
	}
	if claims.ExpiresAt.IsZero() {
		return errors.New("build source grant expiry must be set")
	}
	return nil
}

// SignBuildSourceGrant issues a deterministic stateless grant token bound to
// (build_id, attempt_id, snapshot_id, node_id, expires_at) via HMAC-SHA256
// under a master-key-derived MAC key. Token format:
//
//	"ym_sbg_" + base64.RawURLEncoding(payloadJSON) + "." + hex(mac)
//
// where payloadJSON serializes the claims with ExpiresAt normalized to UTC.
// Identical claims therefore always produce the exact same token string.
func (b *SecretBox) SignBuildSourceGrant(claims BuildSourceGrantClaims) (string, error) {
	if err := validateBuildSourceGrantClaims(claims); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBuildSourceGrant, err)
	}
	macKey, err := b.buildSourceGrantMACKey()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBuildSourceGrant, err)
	}
	payload, err := grantPayloadJSON(claims)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBuildSourceGrant, err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	// MAC over the exact payload segment carried by the token, so any payload
	// mutation invalidates the signature.
	mac := hmac.New(sha256.New, macKey)
	_, _ = mac.Write([]byte(encoded))
	return buildSourceGrantTokenPrefix + encoded + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

// VerifyBuildSourceGrant validates a stateless grant token and returns its
// claims. now == 0 means the current UTC time. The token must be within the
// length bound, well-formed, carry a valid HMAC under this box's master key,
// contain all four identifiers, and not be expired (ExpiresAt must be strictly
// after now). Any failure wraps ErrInvalidBuildSourceGrant.
func (b *SecretBox) VerifyBuildSourceGrant(token string, now time.Time) (BuildSourceGrantClaims, error) {
	var claims BuildSourceGrantClaims
	if now.IsZero() {
		now = time.Now().UTC()
	}
	invalid := func(reason string) (BuildSourceGrantClaims, error) {
		return claims, fmt.Errorf("%w: %s", ErrInvalidBuildSourceGrant, reason)
	}
	if len(token) > buildSourceGrantMaxTokenLen {
		return invalid("token too long")
	}
	rest, ok := strings.CutPrefix(token, buildSourceGrantTokenPrefix)
	if !ok {
		return invalid("token prefix mismatch")
	}
	encoded, macHex, ok := strings.Cut(rest, ".")
	// The raw-url payload segment cannot contain '.', so require exactly one.
	if !ok || macHex == "" || encoded == "" || strings.Contains(macHex, ".") {
		return invalid("token separator malformed")
	}
	macKey, err := b.buildSourceGrantMACKey()
	if err != nil {
		return invalid("master key unavailable")
	}
	mac := hmac.New(sha256.New, macKey)
	_, _ = mac.Write([]byte(encoded))
	given, err := hex.DecodeString(macHex)
	if err != nil {
		return invalid("signature encoding invalid")
	}
	if !hmac.Equal(mac.Sum(nil), given) {
		return invalid("signature mismatch")
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return invalid("payload encoding invalid")
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return invalid("payload JSON invalid")
	}
	if err := validateBuildSourceGrantClaims(claims); err != nil {
		return invalid(err.Error())
	}
	if !claims.ExpiresAt.After(now) {
		return invalid("grant expired")
	}
	return claims, nil
}
