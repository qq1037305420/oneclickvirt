package dbcompat

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ShareLockedAggregate prepares a filtered row query for a subsequent aggregate.
// PostgreSQL disallows FOR SHARE on an aggregate result, so lock its source rows
// in a subquery on the same connection/transaction. Keep MySQL/MariaDB's existing
// locking query unchanged. Pass the row columns referenced by the outer query.
func ShareLockedAggregate(rows *gorm.DB, columns ...string) *gorm.DB {
	lock := clause.Locking{Strength: "SHARE"}
	locked := rows.Session(&gorm.Session{}).Clauses(lock)
	if rows.Dialector.Name() != "postgres" {
		return locked
	}
	return rows.Session(&gorm.Session{NewDB: true}).
		Table("(?) AS locked_rows", locked.Select(columns))
}
