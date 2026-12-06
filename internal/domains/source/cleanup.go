// cleanup.go 实现过期上传会话与源码快照的系统级回收。
// 系统维护没有用户主体：不经过 authorization 授权，也不写 audit.Record
// （audit_events.actor_id 记录真实操作者），
// 结果经返回值交由调用方记录与监控。
package source

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/domains/build"
	"github.com/sunshanpeng/yumme/internal/infra/objectstore"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 终态构建列表照抄 internal/domains/build 的构建状态约束（编译期常量拼接，
// 与 build 包状态机同步演进）。仅当引用快照的构建全部处于终态时才允许回收
// 快照文件；在途构建经 source_build_grants 直接读取该文件，绝不删除。
const terminalBuildStatesSQL = "'" + build.Succeeded + "','" + build.Failed + "','" + build.Canceled + "','" + build.TimedOut + "','" + build.Lost + "'"

// cleanupTarget 是待回收条目的最小事实集。
type cleanupTarget struct {
	ID string
}

// Cleanup 回收过期数据，每类最多处理 limit 行（<=0 返回 ErrInvalid），now 由
// 调用方传入；removed 是本轮成功回收的条目数（快照置 EXPIRED 保留行也计为回收）。
//
// 决策表：
//   - 上传 PENDING/UPLOADED 且过期：删 storage_key 对象，再删行；
//   - 上传 COMPLETE：快照与上传共用同一个对象键，行自身无独立对象，
//     且与快照行互相引用（snapshot_id / upload_id），随快照成对回收；
//   - 快照 READY 且过期、无任何 builds 引用：删对象，同事务解除 COMPLETE 上传行的
//     引用（置 EXPIRED、清 snapshot_id/completed_at 以满足行 CHECK）、删快照行、
//     删上传行，成对彻底回收；
//   - 快照 READY 且过期、仅被终态构建引用：删对象，行置 state=EXPIRED 保留
//     供构建历史和已完成的上传会话引用；
//   - 快照 READY 且过期、被非终态构建引用：本轮完全跳过；
//   - 收包临时 part 对象寿命超限（进程崩溃遗留，正常路径由 defer 删除）：按修改
//     时间有界删除。
//
// 每条先删对象再改行：对象不存在视为已删，行删除失败时下一轮重试仍能先处理对象；
// 对象删除失败则不触碰行，保持整轮可重试。单条失败记录后继续（errors.Join 汇总），
// 不中断整轮。孤儿快照对象（无对应行）不在本轮扫描范围，留待运维工具处理。
func (s *Service) Cleanup(ctx context.Context, now time.Time, limit int) (removed int, err error) {
	if limit <= 0 {
		return 0, authorization.ErrInvalid
	}
	var failures []error
	// 先快照后上传：无引用快照会在同一轮连带回收其 COMPLETE 上传行，随后
	// 上传轮次只面对独立的 PENDING/UPLOADED 会话。
	targets, selectErr := s.selectExpiredSnapshots(ctx, now, limit)
	if selectErr != nil {
		failures = append(failures, fmt.Errorf("选取过期快照: %w", selectErr))
	} else {
		for _, target := range targets {
			if ctx.Err() != nil {
				failures = append(failures, ctx.Err())
				break
			}
			count, targetErr := s.cleanupSnapshot(ctx, target, now)
			removed += count
			if targetErr != nil {
				failures = append(failures, fmt.Errorf("回收快照 %s: %w", target.ID, targetErr))
			}
		}
	}
	targets, selectErr = s.selectExpiredUploads(ctx, now, limit)
	if selectErr != nil {
		failures = append(failures, fmt.Errorf("选取过期上传: %w", selectErr))
	} else {
		for _, target := range targets {
			if ctx.Err() != nil {
				failures = append(failures, ctx.Err())
				break
			}
			count, targetErr := s.cleanupUpload(ctx, target, now)
			removed += count
			if targetErr != nil {
				failures = append(failures, fmt.Errorf("回收上传 %s: %w", target.ID, targetErr))
			}
		}
	}
	// 收包临时对象的兜底回收：收包已移到数据库事务外，进程崩溃遗留的半包
	// 不再有任何行可循，只能按文件名模式与寿命清理。
	count, sweepErr := s.sweepOrphanParts(ctx, now, limit)
	removed += count
	if sweepErr != nil {
		failures = append(failures, fmt.Errorf("回收遗留收包文件: %w", sweepErr))
	}
	return removed, errors.Join(failures...)
}

// selectExpiredSnapshots 选取可处理的过期 READY 快照；非终态构建引用的条目在
// 选取阶段即排除，不占用 limit 配额。
func (s *Service) selectExpiredSnapshots(ctx context.Context, now time.Time, limit int) ([]cleanupTarget, error) {
	var targets []cleanupTarget
	err := s.db.WithContext(ctx).Table("source_snapshots").
		Select("id").
		Where("state = ? AND expires_at <= ?", StateReady, now).
		Where("NOT EXISTS (SELECT 1 FROM builds b WHERE b.workspace_id = source_snapshots.workspace_id AND b.application_id = source_snapshots.application_id AND b.source_snapshot_id = source_snapshots.id AND b.state NOT IN (" + terminalBuildStatesSQL + "))").
		Order("expires_at, id").
		Limit(limit).
		Scan(&targets).Error
	return targets, err
}

// selectExpiredUploads 选取独立的过期上传会话；COMPLETE 行随快照回收，不在此列。
func (s *Service) selectExpiredUploads(ctx context.Context, now time.Time, limit int) ([]cleanupTarget, error) {
	var targets []cleanupTarget
	err := s.db.WithContext(ctx).Table("source_uploads").
		Select("id").
		Where("state IN (?, ?) AND expires_at <= ?", StatePending, StateUploaded, now).
		Order("expires_at, id").
		Limit(limit).
		Scan(&targets).Error
	return targets, err
}

// removeStored 删除对象，使“对象已删”先于行变更；对象不存在视为已删除（Delete 幂等）。
// 存储键必须通过模式校验，删除一律限定在 objectPrefix 之下，并受限于事务短超时。
func (s *Service) removeStored(ctx context.Context, key string) error {
	if !storageKeyPattern.MatchString(key) {
		return ErrUnavailable
	}
	if s.txStoreTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.txStoreTimeout)
		defer cancel()
	}
	return s.store.Delete(ctx, objectKey(key))
}

// cleanupSnapshot 处理单个过期快照。事务内持行锁重读并复核引用事实，防止
// 选取与执行之间引用关系变化；单条失败由调用方记录后继续。
func (s *Service) cleanupSnapshot(ctx context.Context, target cleanupTarget, now time.Time) (int, error) {
	processed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var snapshot snapshotRecord
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&snapshot, "id = ?", target.ID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil // 并发清理已回收
		}
		if err != nil {
			return err
		}
		if snapshot.State != StateReady || snapshot.ExpiresAt.After(now) {
			return nil // 状态或有效期已变化，跳过本轮
		}
		var active, referenced int64
		reference := "workspace_id = ? AND application_id = ? AND source_snapshot_id = ?"
		referenceArgs := []any{snapshot.WorkspaceID, snapshot.ApplicationID, snapshot.ID}
		if err := tx.Table("builds").Where(reference+" AND state NOT IN ("+terminalBuildStatesSQL+")", referenceArgs...).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return nil // 在途构建依赖快照文件，本轮完全跳过
		}
		if err := tx.Table("builds").Where(reference, referenceArgs...).Count(&referenced).Error; err != nil {
			return err
		}
		// 构建受理和下载授权均持有快照共享锁。在锁内检查引用后才能删除文件。
		if err := s.removeStored(ctx, snapshot.StorageKey); err != nil {
			return err
		}
		if referenced > 0 {
			// 仅终态构建引用：回收文件，保留可追溯的快照记录。
			result := tx.Exec("UPDATE source_snapshots SET state = ? WHERE id = ? AND state = ?", StateExpired, snapshot.ID, StateReady)
			if result.Error != nil {
				return result.Error
			}
			processed = result.RowsAffected > 0
			return nil
		}
		var parents []struct{ ID string }
		if err := tx.Raw("SELECT id FROM source_uploads WHERE workspace_id = ? AND application_id = ? AND snapshot_id = ?", referenceArgs...).Scan(&parents).Error; err != nil {
			return err
		}
		for _, parent := range parents {
			// 解除 COMPLETE 上传对快照的引用，再在同一事务中成对回收两行。
			if err := tx.Exec("UPDATE source_uploads SET state = ?, snapshot_id = NULL, completed_at = NULL WHERE id = ?", StateExpired, parent.ID).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec("DELETE FROM source_snapshots WHERE id = ?", snapshot.ID).Error; err != nil {
			return err
		}
		for _, parent := range parents {
			if err := tx.Exec("DELETE FROM source_uploads WHERE id = ? AND state = ? AND snapshot_id IS NULL", parent.ID, StateExpired).Error; err != nil {
				return err
			}
		}
		processed = true
		return nil
	})
	if err != nil {
		return 0, err
	}
	if processed {
		return 1, nil
	}
	return 0, nil
}

// cleanupUpload 与上传接收、完成共用会话行锁，在删除文件前复核状态与有效期。
func (s *Service) cleanupUpload(ctx context.Context, target cleanupTarget, now time.Time) (int, error) {
	removed := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var upload uploadRecord
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&upload, "id = ? AND state IN (?, ?) AND expires_at <= ?", target.ID, StatePending, StateUploaded, now).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.removeStored(ctx, upload.StorageKey); err != nil {
			return err
		}
		result := tx.Exec("DELETE FROM source_uploads WHERE id = ?", upload.ID)
		if result.Error != nil {
			return result.Error
		}
		removed = int(result.RowsAffected)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}

// partFilePattern 匹配收包临时对象名（security.NewID("part") 派生）。兜底回收只列出
// partPrefix 下的对象，最终对象在另一个前缀、名字也不匹配 upload_ 模式，
// 前缀与名字双重保证绝不误删已提交的内容。
var partFilePattern = regexp.MustCompile(`^part_[0-9a-f]{32}$`)

// orphanPartLifetime 是收包临时对象的兜底寿命：正常路径 part 对象由 defer
// 删除且收包自带 UploadLifetime 截止，超过寿命的 part 对象只可能是进程崩溃
// 遗留的半包，删除不影响任何活跃上传。
const orphanPartLifetime = time.Hour

// sweepOrphanParts 回收进程崩溃遗留的收包临时对象：只删修改时间早于
// orphanPartLifetime 的 part 对象，每轮最多 limit 个；失败记录后继续。
// 修改时间来自存储服务端的时钟，与控制面时钟可能有秒到分钟级偏差，而寿命阈值是
// 1 小时、正常收包截止是 UploadLifetime（10 分钟），安全边际足够。
func (s *Service) sweepOrphanParts(ctx context.Context, now time.Time, limit int) (int, error) {
	cutoff := now.Add(-orphanPartLifetime)
	removed := 0
	var failures []error
	stop := errors.New("达到本轮回收上限")
	err := s.store.List(ctx, partPrefix, func(info objectstore.Info) error {
		if removed >= limit {
			return stop
		}
		name := strings.TrimPrefix(info.Key, partPrefix)
		if !partFilePattern.MatchString(name) || info.LastModified.After(cutoff) {
			return nil
		}
		if err := s.store.Delete(ctx, info.Key); err != nil {
			failures = append(failures, fmt.Errorf("回收 %s: %w", name, err))
			return nil
		}
		removed++
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		failures = append(failures, err)
	}
	return removed, errors.Join(failures...)
}
