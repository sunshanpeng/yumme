package security

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func newGrantClaims(expiresAt time.Time) BuildSourceGrantClaims {
	return BuildSourceGrantClaims{
		BuildID:    "bld_01HZX",
		AttemptID:  "att_01HZY",
		SnapshotID: "snap_01HZZ",
		NodeID:     "node-1",
		ExpiresAt:  expiresAt,
	}
}

func TestBuildSourceGrantRoundTrip(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	expires := time.Date(2030, 1, 2, 3, 4, 5, 123456789, time.UTC)
	token, err := box.SignBuildSourceGrant(newGrantClaims(expires))
	if err != nil {
		t.Fatal(err)
	}
	// Format: "ym_sbg_" + base64url payload + "." + 64-char hex MAC.
	if !strings.HasPrefix(token, "ym_sbg_") {
		t.Fatalf("token prefix missing: %q", token)
	}
	payloadPart, macHex, ok := strings.Cut(strings.TrimPrefix(token, "ym_sbg_"), ".")
	if !ok || payloadPart == "" || len(macHex) != 64 {
		t.Fatalf("token shape wrong: %q", token)
	}
	if _, err := hex.DecodeString(macHex); err != nil {
		t.Fatalf("MAC must be hex: %v", err)
	}
	if _, err := base64.RawURLEncoding.DecodeString(payloadPart); err != nil {
		t.Fatalf("payload must be raw-url base64: %v", err)
	}

	now := time.Date(2029, 12, 31, 0, 0, 0, 0, time.UTC)
	claims, err := box.VerifyBuildSourceGrant(token, now)
	if err != nil {
		t.Fatal(err)
	}
	if claims.BuildID != "bld_01HZX" || claims.AttemptID != "att_01HZY" ||
		claims.SnapshotID != "snap_01HZZ" || claims.NodeID != "node-1" {
		t.Fatalf("claims mismatch: %+v", claims)
	}
	if !claims.ExpiresAt.Equal(expires) {
		t.Fatalf("expiry mismatch: %v != %v", claims.ExpiresAt, expires)
	}

	// Zero now falls back to the current time; a future expiry must pass.
	if _, err := box.VerifyBuildSourceGrant(token, time.Time{}); err != nil {
		t.Fatalf("zero now must verify a not-yet-expired token: %v", err)
	}
}

// SignBuildSourceGrant must be deterministic so re-applying a Kubernetes temp
// Secret for a retried attempt produces the exact same token with no DB row.
// The same instant written in different time zones must normalize to one token.
func TestBuildSourceGrantIsDeterministicAcrossTimezones(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	utc := time.Date(2030, 1, 2, 3, 4, 5, 123456789, time.UTC)
	plus8 := utc.In(time.FixedZone("UTC+8", 8*3600))
	minus5 := utc.In(time.FixedZone("UTC-5", -5*3600))

	first, err := box.SignBuildSourceGrant(newGrantClaims(utc))
	if err != nil {
		t.Fatal(err)
	}
	for name, expiry := range map[string]time.Time{"plus8": plus8, "minus5": minus5, "repeat": utc} {
		other, err := box.SignBuildSourceGrant(newGrantClaims(expiry))
		if err != nil {
			t.Fatal(err)
		}
		if other != first {
			t.Fatalf("%s: identical claims must produce identical token", name)
		}
	}
	// A different claim (node changed) must produce a different token.
	changed := newGrantClaims(utc)
	changed.NodeID = "node-2"
	if other, err := box.SignBuildSourceGrant(changed); err != nil || other == first {
		t.Fatal("different claims must produce a different token")
	}
}

func TestBuildSourceGrantRejectsTamperedTokens(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	token, err := box.SignBuildSourceGrant(newGrantClaims(expires))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2029, 12, 31, 0, 0, 0, 0, time.UTC)
	if _, err := box.VerifyBuildSourceGrant(token, now); err != nil {
		t.Fatal(err)
	}

	body := strings.TrimPrefix(token, "ym_sbg_")
	payload, macHex, _ := strings.Cut(body, ".")
	// Tamper with the payload: swap one base64 character, keep the MAC.
	tamperedPayload := payload
	if tamperedPayload[0] == 'A' {
		tamperedPayload = "B" + tamperedPayload[1:]
	} else {
		tamperedPayload = "A" + tamperedPayload[1:]
	}
	// Tamper with the MAC: swap one hex character, keep the payload.
	tamperedMAC := macHex
	if tamperedMAC[0] == '0' {
		tamperedMAC = "1" + tamperedMAC[1:]
	} else {
		tamperedMAC = "0" + tamperedMAC[1:]
	}
	for name, candidate := range map[string]string{
		"tampered payload":   "ym_sbg_" + tamperedPayload + "." + macHex,
		"tampered signature": "ym_sbg_" + payload + "." + tamperedMAC,
		"truncated token":    token[:len(token)-2],
	} {
		if _, err := box.VerifyBuildSourceGrant(candidate, now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
			t.Fatalf("%s must fail with sentinel, got %v", name, err)
		}
	}
}

func TestBuildSourceGrantRejectsWrongMasterKey(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	token, err := box.SignBuildSourceGrant(newGrantClaims(expires))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2029, 12, 31, 0, 0, 0, 0, time.UTC)
	if _, err := newInstanceTestBox(t, 8).VerifyBuildSourceGrant(token, now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("wrong master key must fail with sentinel, got %v", err)
	}
	var nilBox *SecretBox
	if _, err := nilBox.VerifyBuildSourceGrant(token, now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("nil box must fail with sentinel, got %v", err)
	}
}

func TestBuildSourceGrantExpiry(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	valid, err := box.SignBuildSourceGrant(newGrantClaims(now.Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.VerifyBuildSourceGrant(valid, now); err != nil {
		t.Fatalf("unexpired token must verify: %v", err)
	}
	// Boundary: expiry equal to now is not strictly after now, so expired.
	if _, err := box.VerifyBuildSourceGrant(valid, now.Add(time.Minute)); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("token expiring exactly at now must be rejected, got %v", err)
	}

	// Zero now falls back to the real clock, so the expiry must predate it.
	expired, err := box.SignBuildSourceGrant(newGrantClaims(time.Now().UTC().Add(-time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.VerifyBuildSourceGrant(expired, time.Time{}); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("expired token must fail with sentinel, got %v", err)
	}
}

func TestBuildSourceGrantRejectsMalformedTokens(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []string{
		"",
		"ym_sbg_",
		"ym_sbg_AAAA",                         // missing signature part
		"ym_sbg_.AAAA",                        // missing payload
		"ym_sbg_AAAA.",                        // empty signature
		"ym_sbg_AAAA.AAAA.AAAA",               // extra separator
		"ym_pat_AAAA.AAAA",                    // wrong prefix
		"ym_sbg_" + strings.Repeat("A", 1024), // overlong token
		"ym_sbg_AAAA.AAA",                     // truncated odd-length hex MAC
		"ym_sbg_****.AAAA",                    // invalid base64 payload characters
	}
	for _, token := range cases {
		if _, err := box.VerifyBuildSourceGrant(token, now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
			t.Fatalf("malformed token %q must fail with sentinel, got %v", token, err)
		}
	}
}

// signRawGrant crafts a token from an arbitrary payload segment, bypassing the
// SignBuildSourceGrant claim checks, so VerifyBuildSourceGrant's own payload
// decoding and claim validation can be exercised with a valid MAC attached.
func signRawGrant(t *testing.T, box *SecretBox, encoded string) string {
	t.Helper()
	macKey, err := box.buildSourceGrantMACKey()
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, macKey)
	_, _ = mac.Write([]byte(encoded))
	return "ym_sbg_" + encoded + "." + hex.EncodeToString(mac.Sum(nil))
}

func TestBuildSourceGrantRejectsIncompleteClaims(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	// Every identifier is required, one at a time.
	base := newGrantClaims(now.Add(time.Minute))
	for name, mutated := range map[string]BuildSourceGrantClaims{
		"missing build id":    {AttemptID: base.AttemptID, SnapshotID: base.SnapshotID, NodeID: base.NodeID, ExpiresAt: base.ExpiresAt},
		"missing attempt id":  {BuildID: base.BuildID, SnapshotID: base.SnapshotID, NodeID: base.NodeID, ExpiresAt: base.ExpiresAt},
		"missing snapshot id": {BuildID: base.BuildID, AttemptID: base.AttemptID, NodeID: base.NodeID, ExpiresAt: base.ExpiresAt},
		"missing node id":     {BuildID: base.BuildID, AttemptID: base.AttemptID, SnapshotID: base.SnapshotID, ExpiresAt: base.ExpiresAt},
		"missing expiry":      {BuildID: base.BuildID, AttemptID: base.AttemptID, SnapshotID: base.SnapshotID, NodeID: base.NodeID},
	} {
		payload, err := json.Marshal(mutated)
		if err != nil {
			t.Fatal(err)
		}
		token := signRawGrant(t, box, base64.RawURLEncoding.EncodeToString(payload))
		if _, err := box.VerifyBuildSourceGrant(token, now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
			t.Fatalf("%s must fail with sentinel even under a valid MAC, got %v", name, err)
		}
	}

	// Payload that is not JSON at all.
	if _, err := box.VerifyBuildSourceGrant(signRawGrant(t, box, base64.RawURLEncoding.EncodeToString([]byte("not-json"))), now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("non-JSON payload must fail with sentinel, got %v", err)
	}
	// Empty JSON object: all claims missing.
	if _, err := box.VerifyBuildSourceGrant(signRawGrant(t, box, base64.RawURLEncoding.EncodeToString([]byte("{}"))), now); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("empty claims must fail with sentinel, got %v", err)
	}
}

func TestSignBuildSourceGrantRejectsInvalidClaims(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	expiry := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	full := newGrantClaims(expiry)
	cases := map[string]BuildSourceGrantClaims{
		"empty build id":    {AttemptID: full.AttemptID, SnapshotID: full.SnapshotID, NodeID: full.NodeID, ExpiresAt: expiry},
		"empty attempt id":  {BuildID: full.BuildID, SnapshotID: full.SnapshotID, NodeID: full.NodeID, ExpiresAt: expiry},
		"empty snapshot id": {BuildID: full.BuildID, AttemptID: full.AttemptID, NodeID: full.NodeID, ExpiresAt: expiry},
		"empty node id":     {BuildID: full.BuildID, AttemptID: full.AttemptID, SnapshotID: full.SnapshotID, ExpiresAt: expiry},
		"zero expiry":       {BuildID: full.BuildID, AttemptID: full.AttemptID, SnapshotID: full.SnapshotID, NodeID: full.NodeID},
	}
	for name, claims := range cases {
		if _, err := box.SignBuildSourceGrant(claims); !errors.Is(err, ErrInvalidBuildSourceGrant) {
			t.Fatalf("%s must be rejected with sentinel, got %v", name, err)
		}
	}
	var nilBox *SecretBox
	if _, err := nilBox.SignBuildSourceGrant(full); !errors.Is(err, ErrInvalidBuildSourceGrant) {
		t.Fatalf("nil box must be rejected with sentinel, got %v", err)
	}
}

// Tokens for two master keys with a shared claim prefix must not collide, and
// the MAC key derivation must be stable so the same box re-verifies its own
// tokens indefinitely (stateless, no stored grant rows).
func TestBuildSourceGrantMACKeyIsStableAndDomainSeparated(t *testing.T) {
	box := newInstanceTestBox(t, 7)
	key1, err := box.buildSourceGrantMACKey()
	if err != nil {
		t.Fatal(err)
	}
	key2, err := box.buildSourceGrantMACKey()
	if err != nil || !bytes.Equal(key1, key2) || len(key1) != 32 {
		t.Fatalf("MAC key derivation must be stable and 32 bytes: %v", err)
	}
	// Instance data key derivation uses a different HKDF label, so even the
	// same purpose string must not yield the grant MAC key.
	instanceKey, err := box.DeriveInstanceDataKey("whatever")
	if err != nil || bytes.Equal(key1, instanceKey) {
		t.Fatal("grant MAC key must be domain-separated from instance data keys")
	}
}
