package store

import (
	"fmt"
	"strconv"

	"gorm.io/gorm"
)

// ValidID 校验外部传入的数据库资源 ID 是否为正 BIGINT 的十进制表示。
func ValidID(value string) bool {
	if value == "" || value[0] < '1' || value[0] > '9' {
		return false
	}
	_, err := strconv.ParseInt(value, 10, 64)
	return err == nil
}

// NextID 用于写入前需要以主键派生持久字段的场景。table 必须由调用代码指定。
func NextID(tx *gorm.DB, table string) (string, error) {
	// 【数据库专有】从 PostgreSQL identity 序列取值。MySQL 切换时，先插入
	// 记录取得 AUTO_INCREMENT，再在同一事务中更新依赖该 ID 的字段。
	var value int64
	if err := tx.Raw("SELECT nextval(pg_get_serial_sequence(?, 'id'))", table).Row().Scan(&value); err != nil {
		return "", fmt.Errorf("分配 %s 主键: %w", table, err)
	}
	return strconv.FormatInt(value, 10), nil
}
