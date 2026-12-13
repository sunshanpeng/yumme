package inventory

import "gorm.io/gorm"

// lockSettings serializes first-time initialization of instance_settings
// rows: concurrent initializers share one transaction-level advisory lock,
// the first comer creates the row and late comers read it. The caller must
// hold an open transaction.
// 【数据库专有】pg_advisory_xact_lock is PostgreSQL-specific; on MySQL replace
// with SELECT ... FOR UPDATE on a single anchor row.
func lockSettings(tx *gorm.DB) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(0x79756d6d79696e76)).Error
}
