package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/audit"
	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store"
	"gorm.io/gorm"
)

// cimdClientRetention 是从未建立授权的 CIMD 未验证发布者客户端保留期：同意流程
// 分钟级完成，超期仍无授权记录的行视为匿名授权尝试残留，由清理循环收敛。
const cimdClientRetention = 24 * time.Hour

type Connection struct {
	ID             string    `json:"id"`
	ClientID       string    `json:"clientId"`
	Resource       string    `json:"resource"`
	ApplicationIDs []string  `json:"applicationIds"`
	Scopes         []string  `json:"scopes"`
	CreatedAt      time.Time `json:"createdAt"`
	ExpiresAt      time.Time `json:"expiresAt"`
	Revoked        bool      `json:"revoked"`
}

type connectionRecord struct {
	Grant          grantRecord `gorm:"embedded"`
	ClientProtocol string      `gorm:"column:client_protocol_id"`
}

func (s *Service) ListConnections(ctx context.Context, p authorization.Principal) ([]Connection, error) {
	result := []Connection{}
	if p.IsBearer() {
		return nil, authorization.ErrDenied
	}
	err := s.access.Do(ctx, p, false, func(tx *gorm.DB, current authorization.Principal) error {
		var grants []connectionRecord
		if err := tx.Table("oauth_grants AS g").Select("g.*, c.client_id AS client_protocol_id").Joins("JOIN oauth_clients c ON c.id = g.client_id").Where("g.user_id = ?", current.UserID).Order("g.created_at DESC, g.id").Limit(100).Find(&grants).Error; err != nil {
			return err
		}
		for _, row := range grants {
			value := row.Grant
			result = append(result, Connection{ID: strconv.FormatInt(value.ID, 10), ClientID: row.ClientProtocol, Resource: value.Resource, ApplicationIDs: applicationIDStrings(value.ApplicationIDs), Scopes: value.Scopes, CreatedAt: value.CreatedAt, ExpiresAt: value.ExpiresAt, Revoked: value.RevokedAt != nil})
		}
		return nil
	})
	return result, err
}
func (s *Service) RevokeConnection(ctx context.Context, p authorization.Principal, id string) error {
	if p.IsBearer() {
		return authorization.ErrDenied
	}
	return s.access.Do(ctx, p, true, func(tx *gorm.DB, current authorization.Principal) error {
		grantID := parseResourceID(id)
		if grantID == 0 {
			return authorization.ErrNotFound
		}
		var grant grantRecord
		if err := tx.First(&grant, "id = ? AND user_id = ?", grantID, current.UserID).Error; err != nil {
			return authorization.ErrNotFound
		}
		now := time.Now().UTC()
		if err := tx.Model(&grant).Update("revoked_at", now).Error; err != nil {
			return err
		}
		if err := tx.Model(&protocolRecord{}).Where("request_id = ?", grantID).Update("active", false).Error; err != nil {
			return err
		}
		return audit.Record(tx, current.UserID, "account.oauth.revoke", "oauth_grant", id, nil, nil)
	})
}
func (s *Service) SetClientActive(ctx context.Context, p authorization.Principal, id string, active bool) error {
	return s.access.Do(ctx, p, true, func(tx *gorm.DB, current authorization.Principal) error {
		if err := s.access.RequireInstance(current); err != nil {
			return err
		}
		var client clientRecord
		if err := tx.First(&client, "client_id = ?", id).Error; err != nil {
			return authorization.ErrNotFound
		}
		if err := tx.Model(&client).Update("active", active).Error; err != nil {
			return err
		}
		if !active {
			now := time.Now().UTC()
			if err := tx.Model(&grantRecord{}).Where("client_id = ? AND revoked_at IS NULL", client.ID).Update("revoked_at", now).Error; err != nil {
				return err
			}
			if err := tx.Model(&protocolRecord{}).Where("request_id IN (SELECT id FROM oauth_grants WHERE client_id = ?)", client.ID).Update("active", false).Error; err != nil {
				return err
			}
		}
		return audit.Record(tx, current.UserID, "instance.oauth.client.status", "oauth_client", id, nil, nil)
	})
}

func (s *Service) Metadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"issuer": s.base, "authorization_endpoint": s.base + "/oauth/authorize", "token_endpoint": s.base + "/oauth/token", "revocation_endpoint": s.base + "/oauth/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_methods_supported": []string{"none"}, "code_challenge_methods_supported": []string{"S256"}, "scopes_supported": append(append([]string{}, authorization.TokenScopes...), OfflineAccess), "authorization_response_iss_parameter_supported": true, "client_id_metadata_document_supported": true})
}
func (s *Service) ProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("applicationID")
	if id == "" {
		id = r.PathValue("applicationId")
	}
	resource := s.base + "/mcp/apps/" + id
	if _, err := s.resourceApplications(resource); err != nil {
		http.Error(w, "resource invalid", 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"resource": resource, "authorization_servers": []string{s.base}, "scopes_supported": []string{"build:read", "logs:read", "build:write", "deployment:read", "deployment:write", "runtime:read", "runtime:write", "config:read", "config:write"}, "bearer_methods_supported": []string{"header"}})
}
func (s *Service) WWWAuthenticate(applicationID string) string {
	return fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp/apps/%s"`, s.base, applicationID)
}

// CleanupExpiredRequests 批量删除已过期的授权请求记录。授权端点允许匿名发起
// （登录后回到同意流），记录若不清理会无界增长；授权消费按请求令牌加 FOR UPDATE
// +ConsumedAt 保护，删除过期行不影响任何在途流。同时收敛从未建立授权的 CIMD
// 未验证发布者客户端（见 cimdClientRetention）；有授权记录（含已撤销）的客户端
// 保留，连接列表与授权族审计不受影响。供控制面后台清理循环调用。
func (s *Service) CleanupExpiredRequests(ctx context.Context, limit int) (int64, error) {
	if limit < 1 || limit > 1000 {
		return 0, authorization.ErrInvalid
	}
	var removed int64
	for _, record := range []any{&consentRecord{}, &oidcLoginRecord{}} {
		db := s.db.WithContext(ctx)
		expired := db.Model(record).Select("id").Where("expires_at < NOW()").Order("expires_at, id").Limit(limit)
		result := db.Where("id IN (?)", expired).Delete(record)
		removed += result.RowsAffected
		if result.Error != nil {
			return removed, result.Error
		}
	}
	db := s.db.WithContext(ctx)
	// 到期比较按数据库时钟（store.NowPlusSeconds 双方言封装）；仅收敛仍处激活
	// 状态的行（停用是管理员意志，删除会被 CIMD 再登记复活），且无任何
	// oauth_grants 引用才删除，避免悬空授权。
	ungranted := db.Model(&clientRecord{}).Select("id").
		Where("source = ?", "cimd-unverified-publisher").
		Where("active = TRUE").
		Where("created_at < ?", store.NowPlusSeconds(db, -int(cimdClientRetention.Seconds()))).
		Where("id NOT IN (?)", db.Model(&grantRecord{}).Select("client_id")).
		Order("created_at, id").Limit(limit)
	result := db.Where("id IN (?)", ungranted).Delete(&clientRecord{})
	removed += result.RowsAffected
	if result.Error != nil {
		return removed, result.Error
	}
	return removed, nil
}
