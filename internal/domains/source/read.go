package source

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Service) GetSnapshot(ctx context.Context, principal authorization.Principal, workspaceID, applicationID, snapshotID string) (result Snapshot, err error) {
	err = s.access.Do(ctx, principal, false, func(tx *gorm.DB, current authorization.Principal) error {
		if _, _, err := s.access.Application(tx, current, workspaceID, applicationID, authorization.SourceRead); err != nil {
			return err
		}
		if !store.ValidID(snapshotID) {
			return authorization.ErrNotFound
		}
		var snapshot snapshotRecord
		if err := tx.First(&snapshot, "id = ? AND workspace_id = ? AND application_id = ?", snapshotID, workspaceID, applicationID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return authorization.ErrNotFound
			}
			return err
		}
		result = snapshotDTO(snapshot, time.Now())
		return nil
	})
	return result, err
}

// OpenSnapshot 返回的读取句柄由调用者关闭；授权在打开时复核，传输层仍负责截止时间。
// 过期元数据可查询，过期原始内容不可读取。物理回收由系统级 Cleanup 执行：确认无
// 在途构建引用后才删除文件；保留文件不代表延长源快照的可用有效期。
func (s *Service) OpenSnapshot(ctx context.Context, principal authorization.Principal, workspaceID, applicationID, snapshotID string) (reader io.ReadCloser, result Snapshot, err error) {
	err = s.access.Do(ctx, principal, false, func(tx *gorm.DB, current authorization.Principal) error {
		if _, _, err := s.access.Application(tx, current, workspaceID, applicationID, authorization.SourceRead); err != nil {
			return err
		}
		if !store.ValidID(snapshotID) {
			return authorization.ErrNotFound
		}
		var snapshot snapshotRecord
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&snapshot, "id = ? AND workspace_id = ? AND application_id = ?", snapshotID, workspaceID, applicationID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return authorization.ErrNotFound
			}
			return err
		}
		if snapshot.State != StateReady {
			return ErrNotReady
		}
		if !snapshot.ExpiresAt.After(time.Now()) {
			return ErrExpired
		}
		file, size, err := s.openStored(ctx, snapshot.StorageKey)
		if err != nil {
			return err
		}
		if size != snapshot.CompressedBytes {
			file.Close()
			return ErrUnavailable
		}
		reader, result = file, snapshotDTO(snapshot, time.Now())
		return nil
	})
	if err != nil && reader != nil {
		reader.Close()
		reader = nil
	}
	return reader, result, err
}

// openStored 打开已存储的归档并返回其长度。键必须通过存储键模式校验；对象缺失或
// 存储不可用都对外表现为 ErrUnavailable（“请重新上传”），不暴露存储的内部错误。
// 调用方负责关闭，并应核对长度与数据库记录一致。
func (s *Service) openStored(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if !storageKeyPattern.MatchString(key) {
		return nil, 0, ErrUnavailable
	}
	reader, size, err := s.store.Open(ctx, objectKey(key))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, err
		}
		return nil, 0, ErrUnavailable
	}
	return reader, size, nil
}
