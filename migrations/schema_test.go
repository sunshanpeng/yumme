package migrations_test

import (
	"testing"

	"github.com/sunshanpeng/yumme/internal/infra/testkit"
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
