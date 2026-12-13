package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

func TestMigrationVersionIsThree(t *testing.T) {
	db := testkit.OpenDatabase(t)
	var maxVersion int64
	if err := db.Raw(`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&maxVersion).Error; err != nil {
		t.Fatal(err)
	}
	if maxVersion != 3 {
		t.Errorf("goose max applied version = %d, want 3: 01_init.sql (v0.1.0 baseline, version 1) plus 02_v0_2_0_core_features.sql (v0.2.0, version 2) plus 03_v0_2_0_unified_apps.sql (v0.2.0 unified apps, version 3)", maxVersion)
	}
}

// TestV020CoreFeaturesSchema verifies the schema delivered by
// 02_v0_2_0_core_features.sql: the application_git_sources table, the
// direct-image-deployment shape of application_releases, and the Git-source
// columns and constraints on builds.
func TestV020CoreFeaturesSchema(t *testing.T) {
	db := testkit.OpenDatabase(t)

	// Column presence and nullability after the migration.
	columns := []struct {
		table    string
		column   string
		nullable bool
	}{
		{"application_git_sources", "workspace_id", false},
		{"application_git_sources", "application_id", false},
		{"application_git_sources", "repo_url", false},
		{"application_git_sources", "branch", false},
		{"application_git_sources", "webhook_token", false},
		{"application_git_sources", "encrypted_webhook_secret", false},
		{"application_git_sources", "encrypted_token", true},
		{"application_git_sources", "last_triggered_at", true},
		{"application_git_sources", "created_by", true},
		{"application_releases", "artifact_id", true},
		{"application_releases", "registry_id", true},
		{"application_releases", "credential_version", true},
		{"application_releases", "image_ref", false},
		{"builds", "source_snapshot_id", true},
		{"builds", "source_type", false},
		{"builds", "git_repo_url", false},
		{"builds", "git_branch", false},
		{"builds", "git_commit_sha", false},
	}
	for _, c := range columns {
		var nullable string
		if err := db.Raw(`SELECT is_nullable FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			c.table, c.column).Scan(&nullable).Error; err != nil {
			t.Fatal(err)
		}
		if nullable == "" {
			t.Errorf("column %s.%s is missing after migration", c.table, c.column)
			continue
		}
		if (nullable == "YES") != c.nullable {
			t.Errorf("column %s.%s is_nullable = %s, want nullable = %v", c.table, c.column, nullable, c.nullable)
		}
	}

	// CHECK constraints swapped or added by the migration must reference the new columns.
	constraints := []struct {
		table    string
		name     string
		contains string
	}{
		{"application_releases", "application_releases_digest_check", "image_ref"},
		{"application_releases", "application_releases_repository_check", "image_ref"},
		{"application_releases", "application_releases_image_ref_check", "char_length(image_ref) <= 512"},
		{"builds", "builds_source_type_check", "'GIT'::text"},
		{"builds", "builds_source_origin_check", "'GIT'::text"},
	}
	for _, c := range constraints {
		var definition string
		if err := db.Raw(`SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conname = ? AND conrelid = to_regclass(?)`, c.name, c.table).Scan(&definition).Error; err != nil {
			t.Fatal(err)
		}
		if definition == "" {
			t.Errorf("constraint %s is missing on %s", c.name, c.table)
			continue
		}
		if !strings.Contains(definition, c.contains) {
			t.Errorf("constraint %s definition = %s, want it to reference %q", c.name, definition, c.contains)
		}
	}

	// The v0.1.0 snapshot-only digest check on builds must be replaced.
	var legacy int64
	if err := db.Raw(`SELECT count(*) FROM pg_constraint
		WHERE conname = 'builds_source_sha256_check' AND conrelid = to_regclass(?)`, "builds").Scan(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if legacy != 0 {
		t.Error("legacy constraint builds_source_sha256_check still exists, want it replaced by builds_source_origin_check")
	}

	// Business-key uniqueness on the new tables.
	uniqueDefs := map[string][]string{
		"application_git_sources": {"UNIQUE (application_id)", "UNIQUE (workspace_id, application_id)", "UNIQUE (webhook_token)"},
	}
	for table, wanted := range uniqueDefs {
		var defs []string
		if err := db.Raw(`SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE contype = 'u' AND conrelid = to_regclass(?)`, table).Scan(&defs).Error; err != nil {
			t.Fatal(err)
		}
		for _, want := range wanted {
			found := false
			for _, got := range defs {
				if strings.Contains(got, want) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("table %s is missing unique constraint %s; existing unique constraints: %v", table, want, defs)
			}
		}
	}

	// Image-only releases are accepted without a build artifact.
	if err := db.Exec(`INSERT INTO application_releases
		(workspace_id, application_id, runtime_config_revision, repository, digest, platform,
		 placement_snapshot, domains, source, actor_id, image_ref)
		VALUES (1, 1, 1, '', 'not-a-digest', 'linux/amd64', '{}', '[]', 'DEPLOY', 1, 'nginx:alpine')`).Error; err != nil {
		t.Errorf("image-only release must be accepted: %v", err)
	}
	// Snapshot releases keep working with an empty image_ref.
	if err := db.Exec(`INSERT INTO application_releases
		(workspace_id, application_id, artifact_id, registry_id, credential_version,
		 runtime_config_revision, repository, digest, platform, placement_snapshot, domains,
		 source, actor_id, image_ref)
		VALUES (1, 1, 11, 11, 1, 1, 'registry.example/app', ?, 'linux/amd64', '{}', '[]',
		 'DEPLOY', 1, '')`, "sha256:"+strings.Repeat("a", 64)).Error; err != nil {
		t.Errorf("snapshot release must stay accepted: %v", err)
	}
	// A release backed by a build artifact with an invalid digest stays rejected.
	err := db.Exec(`INSERT INTO application_releases
		(workspace_id, application_id, artifact_id, runtime_config_revision, repository, digest,
		 platform, placement_snapshot, domains, source, actor_id, image_ref)
		VALUES (1, 1, 12, 1, 'registry.example/app', 'not-a-digest', 'linux/amd64', '{}', '[]',
		 'DEPLOY', 1, '')`).Error
	requirePgCode(t, err, "23514", "artifact-backed release with invalid digest")
	// An image_ref longer than 512 characters is rejected.
	err = db.Exec(`INSERT INTO application_releases
		(workspace_id, application_id, runtime_config_revision, repository, digest, platform,
		 placement_snapshot, domains, source, actor_id, image_ref)
		VALUES (1, 1, 1, '', 'not-a-digest', 'linux/amd64', '{}', '[]', 'DEPLOY', 1, ?)`,
		strings.Repeat("i", 513)).Error
	requirePgCode(t, err, "23514", "overlong image_ref")

	// Git-sourced builds and snapshot builds coexist.
	if err := db.Exec(`INSERT INTO builds
		(id, workspace_id, application_id, actor_id, actor_auth_version, idempotency_key, fingerprint,
		 source_snapshot_id, source_sha256, config_revision, config_snapshot, instance_id, policy_revision,
		 node_id, registry_id, credential_version, repository, tag, platform, execution_snapshot, deadline_at,
		 source_type, git_repo_url, git_branch, git_commit_sha)
		VALUES (9001, 1, 1, 1, 1, 'git-build', ?, NULL, '', 0, '{}', 1, 1, 1, 1, 1, 'registry.example/app',
		 '9001', 'linux/amd64', '{}', now() + interval '1 hour', 'GIT', 'https://example.com/org/repo.git',
		 'main', 'abc1234')`, strings.Repeat("b", 64)).Error; err != nil {
		t.Errorf("Git-sourced build must be accepted: %v", err)
	}
	if err := db.Exec(`INSERT INTO builds
		(id, workspace_id, application_id, actor_id, actor_auth_version, idempotency_key, fingerprint,
		 source_snapshot_id, source_sha256, config_revision, config_snapshot, instance_id, policy_revision,
		 node_id, registry_id, credential_version, repository, tag, platform, execution_snapshot, deadline_at)
		VALUES (9002, 1, 1, 1, 1, 'snapshot-build', ?, 1, ?, 0, '{}', 1, 1, 1, 1, 1, 'registry.example/app',
		 '9002', 'linux/amd64', '{}', now() + interval '1 hour')`,
		strings.Repeat("b", 64), strings.Repeat("c", 64)).Error; err != nil {
		t.Errorf("snapshot build must stay accepted: %v", err)
	}
	// A Git build without a repo URL is rejected by builds_source_origin_check.
	err = db.Exec(`INSERT INTO builds
		(id, workspace_id, application_id, actor_id, actor_auth_version, idempotency_key, fingerprint,
		 source_snapshot_id, source_sha256, config_revision, config_snapshot, instance_id, policy_revision,
		 node_id, registry_id, credential_version, repository, tag, platform, execution_snapshot, deadline_at,
		 source_type)
		VALUES (9003, 1, 1, 1, 1, 'git-no-repo', ?, NULL, '', 0, '{}', 1, 1, 1, 1, 1, 'registry.example/app',
		 '9003', 'linux/amd64', '{}', now() + interval '1 hour', 'GIT')`,
		strings.Repeat("b", 64)).Error
	requirePgCode(t, err, "23514", "Git build without repo URL")

	// application_git_sources accepts a valid row and rejects a malformed webhook token.
	if err := db.Exec(`INSERT INTO application_git_sources
		(workspace_id, application_id, repo_url, webhook_token, encrypted_webhook_secret)
		VALUES (1, 1, 'https://example.com/org/repo.git', ?, ?)`,
		"webhook-token-0123456789abcd", encV1Fixture()).Error; err != nil {
		t.Errorf("application_git_sources row must be accepted: %v", err)
	}
	err = db.Exec(`INSERT INTO application_git_sources
		(workspace_id, application_id, repo_url, webhook_token, encrypted_webhook_secret)
		VALUES (1, 2, 'https://example.com/org/repo.git', 'too-short', ?)`, encV1Fixture()).Error
	requirePgCode(t, err, "23514", "webhook token below the minimum length")
}

// TestV020UnifiedAppsSchema verifies the schema delivered by
// 03_v0_2_0_unified_apps.sql: the standalone managed_databases table is gone,
// applications carries deploy_mode/template_id with the unified-model CHECKs,
// and application_placements accepts TCP runtime placements.
func TestV020UnifiedAppsSchema(t *testing.T) {
	db := testkit.OpenDatabase(t)

	// The standalone managed databases table is fully removed.
	var managedDBs bool
	if err := db.Raw(`SELECT to_regclass('managed_databases') IS NOT NULL`).Scan(&managedDBs).Error; err != nil {
		t.Fatal(err)
	}
	if managedDBs {
		t.Error("table managed_databases still exists, want it dropped by migration 3")
	}

	// deploy_mode and template_id are NOT NULL TEXT columns with unified-model defaults.
	columns := []struct {
		column      string
		nullable    bool
		wantDefault string
	}{
		{"deploy_mode", false, "'SOURCE'::text"},
		{"template_id", false, "''::text"},
	}
	for _, c := range columns {
		var nullable, columnDefault string
		if err := db.Raw(`SELECT is_nullable, COALESCE(column_default, '') FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'applications' AND column_name = ?`,
			c.column).Row().Scan(&nullable, &columnDefault); err != nil {
			t.Fatal(err)
		}
		if (nullable == "YES") != c.nullable {
			t.Errorf("column applications.%s is_nullable = %s, want nullable = %v", c.column, nullable, c.nullable)
		}
		if columnDefault != c.wantDefault {
			t.Errorf("column applications.%s default = %s, want %s", c.column, columnDefault, c.wantDefault)
		}
	}

	// Migration 3 CHECK constraints: deploy-mode allowlist, the template_id
	// pairing rule and the widened TCP runtime type.
	constraints := []struct {
		table    string
		name     string
		contains string
	}{
		{"applications", "applications_deploy_mode_check", "'TEMPLATE'::text"},
		{"applications", "applications_template_id_check", "template_id"},
		{"application_placements", "application_placements_runtime_type_check", "'TCP'::text"},
	}
	for _, c := range constraints {
		var definition string
		if err := db.Raw(`SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conname = ? AND conrelid = to_regclass(?)`, c.name, c.table).Scan(&definition).Error; err != nil {
			t.Fatal(err)
		}
		if definition == "" {
			t.Errorf("constraint %s is missing on %s", c.name, c.table)
			continue
		}
		if !strings.Contains(definition, c.contains) {
			t.Errorf("constraint %s definition = %s, want it to reference %q", c.name, definition, c.contains)
		}
	}

	// Rows without explicit values default to a SOURCE application with an empty template_id.
	var deployMode, templateID string
	if err := db.Raw(`INSERT INTO applications (workspace_id, name, address_suffix)
		VALUES (1, 'mode-default', 'abc123') RETURNING deploy_mode, template_id`).Row().Scan(&deployMode, &templateID); err != nil {
		t.Fatal(err)
	}
	if deployMode != "SOURCE" || templateID != "" {
		t.Errorf("default deploy_mode/template_id = %q/%q, want SOURCE/empty", deployMode, templateID)
	}

	// IMAGE keeps an empty template_id; TEMPLATE requires a catalog template id.
	if err := db.Exec(`INSERT INTO applications (workspace_id, name, address_suffix, deploy_mode, template_id)
		VALUES (1, 'mode-image', 'abc124', 'IMAGE', '')`).Error; err != nil {
		t.Errorf("IMAGE application with empty template_id must be accepted: %v", err)
	}
	if err := db.Exec(`INSERT INTO applications (workspace_id, name, address_suffix, deploy_mode, template_id)
		VALUES (1, 'mode-template', 'abc125', 'TEMPLATE', 'postgres')`).Error; err != nil {
		t.Errorf("TEMPLATE application with a template id must be accepted: %v", err)
	}
	err := db.Exec(`INSERT INTO applications (workspace_id, name, address_suffix, deploy_mode, template_id)
		VALUES (1, 'mode-template-empty', 'abc126', 'TEMPLATE', '')`).Error
	requirePgCode(t, err, "23514", "TEMPLATE application without a template id")
	err = db.Exec(`INSERT INTO applications (workspace_id, name, address_suffix, deploy_mode, template_id)
		VALUES (1, 'mode-source-template', 'abc127', 'SOURCE', 'postgres')`).Error
	requirePgCode(t, err, "23514", "SOURCE application with a template id")
	err = db.Exec(`INSERT INTO applications (workspace_id, name, address_suffix, deploy_mode, template_id)
		VALUES (1, 'mode-image-template', 'abc128', 'IMAGE', 'postgres')`).Error
	requirePgCode(t, err, "23514", "IMAGE application with a template id")

	// TCP placements are accepted with no public default domain and rejected with one
	// (application_placements_check forces default_domain = '' for non-HTTP types).
	if err := db.Exec(`INSERT INTO application_placements
		(application_id, workspace_id, instance_id, node_id, worker_id, cluster_node_uid, policy_revision, runtime_type, default_domain)
		VALUES (1, 1, 1, 1, 'worker-tcp', 'node-uid-tcp', 1, 'TCP', '')`).Error; err != nil {
		t.Errorf("TCP placement without a default domain must be accepted: %v", err)
	}
	err = db.Exec(`INSERT INTO application_placements
		(application_id, workspace_id, instance_id, node_id, worker_id, cluster_node_uid, policy_revision, runtime_type, default_domain)
		VALUES (2, 1, 1, 1, 'worker-tcp-domain', 'node-uid-tcp-domain', 1, 'TCP', 'tcp.example.com')`).Error
	requirePgCode(t, err, "23514", "TCP placement with a non-empty default domain")
}

// encV1Fixture returns a placeholder ciphertext that satisfies the ENC(v1.…)
// CHECK format shared by the v0.2.0 encrypted columns.
func encV1Fixture() string {
	return "ENC(v1." + strings.Repeat("A", 42) + ")"
}

// requirePgCode asserts that err is a PostgreSQL error with the given SQLSTATE.
func requirePgCode(t *testing.T, err error, code, scenario string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: expected PostgreSQL %s violation, got success", scenario, code)
		return
	}
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != code {
		t.Errorf("%s: error = %v, want PostgreSQL %s", scenario, err, code)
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
