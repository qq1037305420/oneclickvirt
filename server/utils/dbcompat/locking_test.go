package dbcompat

import (
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type lockProbe struct {
	ID  uint
	CPU int
}

func TestShareLockedAggregateSQL(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dialect   gorm.Dialector
		fragments []string
	}{
		{
			name:    "PostgreSQL locks rows inside subquery",
			dialect: postgres.Open("host=127.0.0.1 dbname=test user=test sslmode=disable"),
			fragments: []string{
				`SELECT SUM(cpu) AS total FROM (SELECT "cpu" FROM "lock_probes"`,
				`WHERE id > 7 FOR SHARE) AS locked_rows`,
			},
		},
		{
			name: "MySQL keeps the existing locking clause",
			dialect: mysql.New(mysql.Config{
				DSN: "test@tcp(127.0.0.1:3306)/test", SkipInitializeWithVersion: true,
			}),
			fragments: []string{"SELECT SUM(cpu) AS total FROM `lock_probes` WHERE id > 7 FOR SHARE"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(tc.dialect, &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
				var result struct{ Total int }
				rows := tx.Model(&lockProbe{}).Where("id > ?", 7)
				return ShareLockedAggregate(rows, "cpu").Select("SUM(cpu) AS total").Find(&result)
			})
			for _, fragment := range tc.fragments {
				if !strings.Contains(sql, fragment) {
					t.Fatalf("SQL %q does not contain %q", sql, fragment)
				}
			}
			if got := strings.Count(sql, "FOR SHARE"); got != 1 {
				t.Fatalf("expected exactly one row lock, got %d in %q", got, sql)
			}
		})
	}
}
