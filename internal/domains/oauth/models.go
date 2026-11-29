// Package oauth 把 Fosite 协议处理与持久化存储嵌入现有控制面，不新增身份进程。
package oauth

import (
	"net/url"
	"strconv"
	"time"

	"github.com/ory/fosite"
)

type clientRecord struct {
	ID           int64  `gorm:"column:id;primaryKey;autoIncrement"`
	ClientID     string `gorm:"column:client_id"`
	Name         string
	Source       string
	RedirectURIs []string `gorm:"serializer:json;type:jsonb"`
	Scopes       []string `gorm:"serializer:json;type:jsonb"`
	Resources    []string `gorm:"serializer:json;type:jsonb"`
	Active       bool
	CreatedAt    time.Time
}

func (clientRecord) TableName() string { return "oauth_clients" }
func (c clientRecord) fositeClient() fosite.Client {
	return &fosite.DefaultClient{ID: c.ClientID, RedirectURIs: c.RedirectURIs, Scopes: c.Scopes, Audience: c.Resources, Public: true, GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"}}
}

type consentRecord struct {
	ID         int64      `gorm:"column:id;primaryKey;autoIncrement"`
	Token      string     `gorm:"column:request_token"`
	Parameters url.Values `gorm:"serializer:json;type:jsonb"`
	UserID     *int64
	CSRFHash   string
	ExpiresAt  time.Time
	ConsumedAt *time.Time
	CreatedAt  time.Time
}

func (consentRecord) TableName() string { return "oauth_requests" }

type grantRecord struct {
	ID             int64 `gorm:"column:id;primaryKey;autoIncrement"`
	UserID         int64
	ClientID       int64
	Resource       string
	ApplicationIDs []int64  `gorm:"serializer:json;type:jsonb"`
	Scopes         []string `gorm:"serializer:json;type:jsonb"`
	AuthVersion    int64
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	CreatedAt      time.Time
}

func (grantRecord) TableName() string { return "oauth_grants" }

type protocolRecord struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Kind      string `gorm:"column:kind"`
	Signature string `gorm:"column:signature"`
	RequestID int64
	Payload   []byte `gorm:"type:jsonb"`
	Active    bool
	CreatedAt time.Time
}

func (protocolRecord) TableName() string { return "oauth_sessions" }

type assertionRecord struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	JTIHash   string `gorm:"column:jti_hash"`
	ExpiresAt time.Time
	CreatedAt time.Time `gorm:"column:created_at"`
}

func (assertionRecord) TableName() string { return "oauth_client_assertions" }

type oidcBindingRecord struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Issuer    string `gorm:"column:issuer"`
	Subject   string `gorm:"column:subject"`
	UserID    int64
	CreatedAt time.Time
}

func (oidcBindingRecord) TableName() string { return "oidc_identity_bindings" }

type oidcLoginRecord struct {
	ID                 int64 `gorm:"column:id;primaryKey;autoIncrement"`
	ProviderName       string
	StateHash          string
	BrowserBindingHash string
	NonceHash          string
	PKCEVerifier       string
	ExpiresAt          time.Time
	ConsumedAt         *time.Time
	CreatedAt          time.Time
}

func (oidcLoginRecord) TableName() string { return "oidc_login_requests" }

type session struct {
	fosite.DefaultSession
	GrantID           int64     `json:"grant_id"`
	Resource          string    `json:"resource"`
	AuthVersion       int64     `json:"auth_version"`
	ExpiresAtAbsolute time.Time `json:"expires_at_absolute"`
}

// parseResourceID 校验协议携带的是正整数 ID 的规范十进制形式。
func parseResourceID(value string) int64 {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != value {
		return 0
	}
	return id
}

func applicationIDStrings(ids []int64) []string {
	if ids == nil {
		return nil
	}
	result := make([]string, len(ids))
	for i, id := range ids {
		result[i] = strconv.FormatInt(id, 10)
	}
	return result
}

func (s *session) Clone() fosite.Session {
	copy := *s
	copy.ExpiresAt = make(map[fosite.TokenType]time.Time, len(s.ExpiresAt))
	for key, value := range s.ExpiresAt {
		copy.ExpiresAt[key] = value
	}
	return &copy
}

// 刷新期限固定在授权时，不因轮换向后无限滑动。
func (s *session) SetExpiresAt(kind fosite.TokenType, value time.Time) {
	if kind == fosite.RefreshToken && !s.ExpiresAtAbsolute.IsZero() && value.After(s.ExpiresAtAbsolute) {
		value = s.ExpiresAtAbsolute
	}
	s.DefaultSession.SetExpiresAt(kind, value)
}
