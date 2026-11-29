package store

import (
	"errors"
	"testing"
)

func TestParseIDPageRequiresNumericCursor(t *testing.T) {
	const scope = "resources"
	const id = "9223372036854775807"
	if _, got, err := ParseIDPage(20, NextCursor(scope, id), scope); err != nil || got != id {
		t.Fatalf("有效 BIGINT 游标读取失败: %q, %v", got, err)
	}
	for _, invalid := range []string{"app_old", "0", "9223372036854775808"} {
		if _, _, err := ParseIDPage(20, NextCursor(scope, invalid), scope); !errors.Is(err, ErrInvalidPage) {
			t.Errorf("非法资源游标 %q 应在 SQL 查询前拒绝: %v", invalid, err)
		}
	}
}
