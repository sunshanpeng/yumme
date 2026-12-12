package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/sunshanpeng/yumme/internal/infra/testkit"
	"github.com/sunshanpeng/yumme/migrations"
)

func TestSchemaUsesBigintIdentityAndNoForeignKeys(t *testing.T) {
	db := testkit.OpenDatabase(t)
	var invalid []string
	if err := db.Raw(`
		SELECT t.table_name
		FROM information_schema.tables t
		WHERE t.table_schema = current_schema() AND t.table_type = 'BASE TABLE'
		AND NOT EXISTS (
			SELECT 1 FROM information_schema.columns c
			JOIN information_schema.key_column_usage k
			  ON k.table_schema = c.table_schema AND k.table_name = c.table_name AND k.column_name = c.column_name
			JOIN information_schema.table_constraints tc
			  ON tc.constraint_schema = k.constraint_schema AND tc.constraint_name = k.constraint_name
			  AND tc.table_name = k.table_name AND tc.constraint_type = 'PRIMARY KEY'
			WHERE c.table_schema = t.table_schema AND c.table_name = t.table_name
			AND c.column_name = 'id' AND c.data_type = 'bigint' AND c.is_identity = 'YES'
			AND NOT EXISTS (
				SELECT 1 FROM information_schema.key_column_usage sibling
				WHERE sibling.constraint_schema = k.constraint_schema AND sibling.constraint_name = k.constraint_name
				AND sibling.table_name = k.table_name AND sibling.column_name <> k.column_name
			)
		) ORDER BY t.table_name`).Scan(&invalid).Error; err != nil {
		t.Fatal(err)
	}
	if len(invalid) > 0 {
		t.Errorf("缺少自增 BIGINT 单列主键的表：%v", invalid)
	}

	var foreignKeys int
	if err := db.Raw(`SELECT count(*) FROM information_schema.table_constraints
		WHERE table_schema = current_schema() AND constraint_type = 'FOREIGN KEY'`).Scan(&foreignKeys).Error; err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 0 {
		t.Errorf("数据库外键数 = %d，期望为 0", foreignKeys)
	}

	var ids []int64
	if err := db.Raw(`INSERT INTO workers (version) VALUES ('one'), ('two') RETURNING id`).Scan(&ids).Error; err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] < 1 || ids[1] <= ids[0] {
		t.Errorf("数据库分配的 ID = %v，期望两个递增的正整数", ids)
	}
}

func TestBaselineMigrationVersionIsOne(t *testing.T) {
	db := testkit.OpenDatabase(t)
	var maxVersion int64
	if err := db.Raw(`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&maxVersion).Error; err != nil {
		t.Fatal(err)
	}
	if maxVersion != 1 {
		t.Errorf("goose_db_version 最大已应用版本 = %d，期望空库基线从 01_init.sql（v0.1.0，版本号 1）开始", maxVersion)
	}
}

func TestIsolatedSchemasMigrateConcurrently(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("未设置 TEST_DATABASE_URL")
	}
	baseCfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	admin := sql.OpenDB(stdlib.GetConnector(*baseCfg))
	admin.SetMaxOpenConns(2)
	defer func() { _ = admin.Close() }()

	const workers = 6
	schemas := make([]string, workers)
	base := time.Now().UnixNano()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := range workers {
		schema := fmt.Sprintf("yumme_goose_conc_%d_%d", base, i)
		schemas[i] = schema
		id := pgx.Identifier{schema}.Sanitize()
		if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cleanCancel()
			_, _ = admin.ExecContext(cleanCtx, "DROP SCHEMA IF EXISTS "+id+" CASCADE")
		})
	}

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for _, schema := range schemas {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg := baseCfg.Copy()
			cfg.RuntimeParams["search_path"] = schema
			db := sql.OpenDB(stdlib.GetConnector(*cfg))
			db.SetMaxOpenConns(2)
			defer func() { _ = db.Close() }()
			errs <- migrations.ApplySQL(ctx, db)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发隔离 schema 迁移失败: %v", err)
		}
	}
}
