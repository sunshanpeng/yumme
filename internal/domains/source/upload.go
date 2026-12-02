package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/audit"
	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/objectstore"
	"github.com/sunshanpeng/yumme/internal/infra/sourcearchive"
	"github.com/sunshanpeng/yumme/internal/lib/security"
)

// Upload 仅接受上传会话既定的一份完整内容。中断不会修改会话状态，可以整包重传。
// reader 必须遵守外层传输 deadline/关闭语义：此处仅在 Read 边界检查 context，
// 不通过无法取消的 goroutine 读取阻塞 reader。HTTP 层应设置绝对读截止时间。
//
// 收包、摘要校验与写入对象存储全部在数据库事务外：慢上传不占用连接池连接与会话行锁，
// 其他空间的查询与权限修改照常进行。短事务只在提交点锁定会话、复核权限、
// 有效期与状态后完成状态提交；复制到最终键已成功而提交失败（如中途撤权）时
// 对象按会话派生键留存，后续重试按摘要核实复用，绝不覆盖异物。
func (s *Service) Upload(ctx context.Context, principal authorization.Principal, workspaceID, applicationID, uploadID string, reader io.Reader) (result Upload, err error) {
	if reader == nil {
		return result, authorization.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, UploadLifetime)
	defer cancel()
	if err := s.authorize(ctx, principal, workspaceID, applicationID, authorization.SourceUpload); err != nil {
		return result, err
	}
	// 事务外预读会话事实；与提交之间的状态变化由短事务锁定后复核兜底。
	upload, err := s.loadUpload(s.db.WithContext(ctx), principal, workspaceID, applicationID, uploadID)
	if err != nil {
		return result, err
	}
	if upload.State != StatePending {
		return result, authorization.ErrConflict
	}
	if !upload.ExpiresAt.After(time.Now()) {
		return result, ErrExpired
	}
	id, err := security.NewID("part")
	if err != nil {
		return result, err
	}
	// 每个请求先写自己的临时对象，校验通过后才复制到会话的最终键。并发的两个请求
	// 因此互不覆盖：校验失败的请求只删自己的临时对象，不会破坏另一个请求已经提交的内容。
	temporary := partPrefix + id
	// 失败常由 ctx 取消或超时引起，清理必须使用独立的、带超时的 context。
	// 复制成功后临时对象已无用，删除为幂等空操作。
	defer func() {
		cleanup, release := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer release()
		_ = s.store.Delete(cleanup, temporary)
	}()
	digest := sha256.New()
	count, putErr := s.store.Put(ctx, temporary, io.TeeReader(io.LimitReader(readWithContext{ctx, reader}, upload.ExpectedSize+1), digest))
	if putErr != nil {
		if errors.Is(putErr, objectstore.ErrUnavailable) || errors.Is(putErr, objectstore.ErrInvalid) {
			return result, ErrUnavailable
		}
		return result, putErr
	}
	if count != upload.ExpectedSize || hex.EncodeToString(digest.Sum(nil)) != upload.ExpectedSHA256 {
		return result, ErrContent
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// 复制到会话的最终键放在数据库事务之前：服务端复制对大对象可能要几秒，
	// 不应占用连接池连接与会话行锁。提交失败（撤权、过期、并发提交）时对象按会话键留存，
	// 后续重试按摘要核实复用，绝不覆盖异物；并发的两个请求内容必然相同（都已通过摘要校验）。
	finalKey := objectKey(upload.StorageKey)
	if _, statErr := s.store.Stat(ctx, finalKey); statErr == nil {
		// 进程在上次复制后、事务提交前崩溃时只复用相同内容，不覆盖异物。
		if err := s.checkContent(ctx, upload.StorageKey, upload); err != nil {
			return result, err
		}
	} else if !errors.Is(statErr, objectstore.ErrNotFound) {
		return result, ErrUnavailable
	} else if err := s.store.Copy(ctx, temporary, finalKey); err != nil {
		return result, ErrUnavailable
	}
	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return result, tx.Error
	}
	defer tx.Rollback()
	upload, err = s.lockUpload(tx, principal, workspaceID, applicationID, uploadID)
	if err != nil {
		if errors.Is(err, authorization.ErrNotFound) {
			// 会话行已不存在：上传跨过了会话到期时间，清理恰好落在到期与复制完成之间。
			// 刚写出的最终对象不再有任何行引用，也不在 part 前缀的兜底回收范围内，只能在这里删除。
			// 过期但行还在（ErrExpired）与已被并发提交（ErrConflict）的对象另有归属，不删。
			cleanup, release := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer release()
			_ = s.store.Delete(cleanup, finalKey)
		}
		return result, err
	}
	if upload.State != StatePending {
		return result, authorization.ErrConflict
	}
	if !upload.ExpiresAt.After(time.Now()) {
		return result, ErrExpired
	}
	now := time.Now().UTC()
	if err := tx.Model(&upload).Updates(map[string]any{"state": StateUploaded, "uploaded_at": now}).Error; err != nil {
		return result, err
	}
	if err := audit.Record(tx, principal.UserID, "source.upload.receive", "source_upload", upload.ID, &workspaceID, &applicationID); err != nil {
		return result, err
	}
	if err := s.commitAuthorized(ctx, principal, workspaceID, applicationID, tx); err != nil {
		return result, err
	}
	return uploadDTO(upload), nil
}

func (s *Service) checkContent(ctx context.Context, key string, upload uploadRecord) error {
	file, _, err := s.openStored(ctx, key)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	count, err := io.Copy(digest, io.LimitReader(readWithContext{ctx, file}, upload.ExpectedSize+1))
	if err != nil {
		// 读的是存储里的对象流：连接重置、响应被截断都是存储故障，不带出底层网络错误文本。
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return ErrUnavailable
	}
	if count != upload.ExpectedSize || hex.EncodeToString(digest.Sum(nil)) != upload.ExpectedSHA256 {
		return ErrContent
	}
	return nil
}

// Complete 仅校验归档，不解包或执行源码。Inspect 在数据库事务外：
// 归档校验是本入口最重的一步，不应占用连接池连接与会话行锁。快照直接使用上传时
// 写入的对象键，对象存储没有改名，也就没有“改名成功而事务未提交”的中间态；
// 重试按同一个键重新校验即可恢复。
func (s *Service) Complete(ctx context.Context, principal authorization.Principal, workspaceID, applicationID, uploadID string) (result Snapshot, err error) {
	ctx, cancel := context.WithTimeout(ctx, UploadLifetime)
	defer cancel()
	if err := s.authorize(ctx, principal, workspaceID, applicationID, authorization.SourceUpload); err != nil {
		return result, err
	}
	upload, err := s.loadUpload(s.db.WithContext(ctx), principal, workspaceID, applicationID, uploadID)
	if err != nil {
		return result, err
	}
	// 幂等重放：快照行与文件不可变，入口授权已通过时可直接返回既有事实。
	if upload.State == StateComplete && upload.SnapshotID != nil {
		var snapshot snapshotRecord
		if err := s.db.WithContext(ctx).First(&snapshot, "id = ? AND workspace_id = ? AND application_id = ?", *upload.SnapshotID, workspaceID, applicationID).Error; err != nil {
			return result, err
		}
		return snapshotDTO(snapshot, time.Now()), nil
	}
	if !upload.ExpiresAt.After(time.Now()) {
		return result, ErrExpired
	}
	if upload.State != StateUploaded {
		return result, ErrNotReady
	}
	file, _, err := s.openStored(ctx, upload.StorageKey)
	if err != nil {
		return result, err
	}
	stream := &storageStream{reader: file}
	inspected, inspectErr := sourcearchive.Inspect(ctx, stream, sourcearchive.ArchiveOptions{Dockerfile: upload.Dockerfile, ExpectedSHA256: upload.ExpectedSHA256, Limits: s.limits})
	closeErr := file.Close()
	if inspectErr != nil {
		return result, stream.classify(inspectErr)
	}
	if closeErr != nil {
		return result, closeErr
	}
	if inspected.CompressedBytes != upload.ExpectedSize {
		return result, ErrContent
	}
	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return result, tx.Error
	}
	defer tx.Rollback()
	upload, err = s.lockUpload(tx, principal, workspaceID, applicationID, uploadID)
	if err != nil {
		return result, err
	}
	if upload.State == StateComplete && upload.SnapshotID != nil {
		// 并发 Complete 已提交：返回既有快照，绝不重复建行或再次改名。
		var snapshot snapshotRecord
		if err := tx.First(&snapshot, "id = ? AND workspace_id = ? AND application_id = ?", *upload.SnapshotID, workspaceID, applicationID).Error; err != nil {
			return result, err
		}
		if err := s.commitAuthorized(ctx, principal, workspaceID, applicationID, tx); err != nil {
			return result, err
		}
		return snapshotDTO(snapshot, time.Now()), nil
	}
	if !upload.ExpiresAt.After(time.Now()) {
		return result, ErrExpired
	}
	if upload.State != StateUploaded {
		return result, ErrNotReady
	}
	now := time.Now().UTC()
	snapshot := snapshotRecord{WorkspaceID: workspaceID, ApplicationID: applicationID, UploadID: upload.ID, CreatedBy: principal.UserID, State: StateReady, StorageKey: snapshotKey(upload), SHA256: inspected.SHA256, CompressedBytes: inspected.CompressedBytes, ExpandedBytes: inspected.ExpandedBytes, FileBytes: inspected.FileBytes, EntryCount: int64(len(inspected.Entries)), Dockerfile: inspected.Dockerfile, Entries: inspected.Entries, CreatedAt: now, ExpiresAt: now.Add(SnapshotRetention)}
	if err := tx.Create(&snapshot).Error; err != nil {
		return result, err
	}
	if err := tx.Model(&upload).Updates(map[string]any{"state": StateComplete, "snapshot_id": snapshot.ID, "completed_at": now}).Error; err != nil {
		return result, err
	}
	if err := audit.Record(tx, principal.UserID, "source.snapshot.complete", "source_snapshot", snapshot.ID, &workspaceID, &applicationID); err != nil {
		return result, err
	}
	if err := s.commitAuthorized(ctx, principal, workspaceID, applicationID, tx); err != nil {
		return result, err
	}
	return snapshotDTO(snapshot, now), nil
}

// storageStream 记录对象存储流的第一个非 EOF 读错误。归档校验把任何读错误都当成归档损坏
// （400，并带出底层错误文本）；而对象来自网络存储时，连接重置或响应被截断是存储故障，
// 用户重做归档没有用，客户端也应当把它当作可重试的不可用。
type storageStream struct {
	reader  io.Reader
	failure error
}

func (s *storageStream) Read(p []byte) (int, error) {
	n, err := s.reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && s.failure == nil {
		s.failure = err
	}
	return n, err
}

// classify 在底层流失败时把校验错误换成存储故障：调用方取消与超时原样透传，
// 其余统一为 ErrUnavailable，不带出存储地址等底层文本。没有读错误时校验错误原样返回。
func (s *storageStream) classify(inspectErr error) error {
	if s.failure == nil {
		return inspectErr
	}
	if errors.Is(s.failure, context.Canceled) || errors.Is(s.failure, context.DeadlineExceeded) {
		return s.failure
	}
	return ErrUnavailable
}

type readWithContext struct {
	ctx    context.Context
	reader io.Reader
}

func (r readWithContext) Read(bytes []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(bytes)
}
