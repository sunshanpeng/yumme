package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed *.sql
var migrationFiles embed.FS

// ApplySQL 是项目唯一的数据库迁移入口，禁止与 AutoMigrate 混用。
func ApplySQL(ctx context.Context, db *sql.DB) error {
	// Goose 默认每五秒重试；多个控制面或隔离 schema 同时启动时会积累不必要的等待。
	// 保持相同锁 ID 和五分钟上限，只缩短重试间隔，不削弱跨进程互斥。
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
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
