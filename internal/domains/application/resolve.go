package application

import (
	"context"
	"errors"
	"strconv"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store/model"
	"gorm.io/gorm"
)

// ExistsByID 按 ID 回答应用是否存在，实现 oauth.ApplicationLookup 消费方接口，
// 供装配层注入 OAuth 资源登记校验。只回答存在性，不做工作空间、状态与授权
// 判断；主键在库内是十进制文本，按字符串等值查询。
func (s *Service) ExistsByID(ctx context.Context, id int64) (bool, error) {
	var count int64
	if err := s.DB.WithContext(ctx).Model(&model.Application{}).Where("id = ?", strconv.FormatInt(id, 10)).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ResolveWorkspace 只解析当前身份有权读取的应用归属，供按应用固定的 MCP 入口使用。
func (s *Service) ResolveWorkspace(ctx context.Context, p authorization.Principal, applicationID string) (string, error) {
	var workspaceID string
	err := s.Access.Do(ctx, p, false, func(tx *gorm.DB, current authorization.Principal) error {
		var app model.Application
		if err := tx.Select("id", "workspace_id").First(&app, "id = ?", applicationID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return authorization.ErrNotFound
			}
			return err
		}
		if _, _, err := s.Access.Application(tx, current, app.WorkspaceID, applicationID, authorization.ApplicationRead); err != nil {
			return err
		}
		workspaceID = app.WorkspaceID
		return nil
	})
	return workspaceID, err
}
