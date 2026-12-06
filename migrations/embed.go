package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"hash/fnv"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed *.sql
var migrationFiles embed.FS

// migrationLockID 为非 public 隔离 schema 派生独立咨询锁键，避免并行测试互相等待同一把全局锁。
func migrationLockID(ctx context.Context, db *sql.DB) (int64, error) {
	var schema sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		return 0, fmt.Errorf("读取当前 schema: %w", err)
	}
	if !schema.Valid || schema.String == "" || schema.String == "public" {
		return lock.DefaultLockID, nil
	}
	sum := fnv.New64a()
	_, _ = sum.Write([]byte("yumme:goose:" + schema.String))
	lockID := int64(sum.Sum64())
	if lockID == lock.DefaultLockID {
		lockID ^= 1
	}
	return lockID, nil
}

// ApplySQL 是项目唯一的数据库迁移入口，禁止与 AutoMigrate 混用。
func ApplySQL(ctx context.Context, db *sql.DB) error {
	lockID, err := migrationLockID(ctx, db)
	if err != nil {
		return err
	}
	// Goose 默认每五秒重试；多个控制面同库同 schema 启动时只缩短重试间隔，不削弱跨进程互斥。
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(lockID), lock.WithLockTimeout(1, 300))
	if err != nil {
		return fmt.Errorf("配置迁移锁: %w", err)
	}
	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		db,
		migrationFiles,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return fmt.Errorf("准备数据库迁移: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("执行数据库迁移: %w", err)
	}
	return nil
}
