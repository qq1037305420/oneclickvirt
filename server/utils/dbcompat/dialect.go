// Package dbcompat selects SQL using the dialect of the connection executing it,
// including transactions. Initialization and reconnects may have different engines
// open concurrently; a process-global engine flag would race and cross those pools.
package dbcompat

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

var (
	insertTargetPattern = regexp.MustCompile("(?is)INSERT\\s+INTO\\s+[\x60\\\"]?([a-zA-Z0-9_.]+)[\x60\\\"]?\\s*\\(([^)]*)\\)")
	duplicateUpdatePattern = regexp.MustCompile("(?is)\\s+ON\\s+DUPLICATE\\s+KEY\\s+UPDATE\\s+(.+?)\\s*;?\\s*$")
	insertValuesPattern = regexp.MustCompile("(?is)VALUES\\s*\\(\\s*[\x60\\\"]?([a-zA-Z0-9_]+)[\x60\\\"]?\\s*\\)")
	sourceAliasPattern = regexp.MustCompile("(?i)\\b_(?:src|new_row|new)\\.([a-zA-Z_][a-zA-Z0-9_]*)")
)

// Init is retained for startup callers. GORM already detects ServerVersion when
// opening the pool; there is no mutable global dialect state to initialize.
func Init(db *gorm.DB) {}

// UseRowAlias avoids legacy VALUES() syntax on newer MySQL. MariaDB does not
// support MySQL's row-alias syntax. Reading immutable metadata adds no SQL.
func UseRowAlias(db *gorm.DB) bool {
	if db == nil {
		return false
	}
	dialect, ok := db.Dialector.(*mysql.Dialector)
	if !ok || strings.Contains(strings.ToLower(dialect.ServerVersion), "mariadb") {
		return false
	}
	var major int
	fmt.Sscanf(dialect.ServerVersion, "%d.", &major)
	return major >= 9
}

// Exec runs the MySQL/MariaDB SQL variant for those engines, and translates the
// shared upsert form to PostgreSQL ON CONFLICT for PostgreSQL connections.
func Exec(db *gorm.DB, valuesSQL, rowAliasSQL string, args ...interface{}) *gorm.DB {
	if db != nil && db.Dialector != nil && db.Dialector.Name() == "postgres" {
		return execPostgresUpsert(db, valuesSQL, args...)
	}
	if UseRowAlias(db) {
		return db.Exec(rowAliasSQL, args...)
	}
	return db.Exec(valuesSQL, args...)
}

func execPostgresUpsert(db *gorm.DB, query string, args ...interface{}) *gorm.DB {
	match := insertTargetPattern.FindStringSubmatch(query)
	update := duplicateUpdatePattern.FindStringSubmatch(query)
	if len(match) != 3 || len(update) != 2 {
		result := db.Session(&gorm.Session{})
		result.AddError(fmt.Errorf("PostgreSQL compatibility: unsupported MySQL upsert statement"))
		return result
	}

	table := strings.Trim(match[1], "`\"")
	columns := make(map[string]bool)
	for _, column := range strings.Split(match[2], ",") {
		column = strings.TrimSpace(strings.Trim(column, "`\""))
		if column != "" {
			columns[strings.ToLower(column)] = true
		}
	}
	conflictColumns, err := postgresConflictColumns(db, table, columns)
	if err != nil {
		result := db.Session(&gorm.Session{})
		result.AddError(err)
		return result
	}

	updateSQL := insertValuesPattern.ReplaceAllStringFunc(update[1], func(value string) string {
		parts := insertValuesPattern.FindStringSubmatch(value)
		if len(parts) != 2 {
			return value
		}
		return "EXCLUDED." + quoteIdentifier(parts[1])
	})
	updateSQL = sourceAliasPattern.ReplaceAllString(updateSQL, "EXCLUDED.$1")
	updateSQL = strings.TrimSpace(strings.TrimSuffix(updateSQL, ";"))

	statement := strings.TrimSpace(query[:duplicateUpdatePattern.FindStringIndex(query)[0]]) +
		" ON CONFLICT (" + quoteIdentifiers(conflictColumns) + ") DO UPDATE SET " + updateSQL
	return db.Exec(statement, args...)
}

// postgresConflictColumns discovers the concrete unique key from PostgreSQL's
// catalog. It deliberately ignores partial indexes because a generic ON CONFLICT
// target cannot safely infer their predicates.
func postgresConflictColumns(db *gorm.DB, table string, insertColumns map[string]bool) ([]string, error) {
	rows, err := db.Raw(`
		SELECT i.indexrelid::text, a.attname
		FROM pg_index i
		JOIN pg_class t ON t.oid = i.indrelid
		JOIN pg_namespace ns ON ns.oid = t.relnamespace
		JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ordinality)
			ON k.ordinality <= i.indnkeyatts
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
		WHERE i.indisunique
		  AND i.indpred IS NULL
		  AND ns.nspname = current_schema()
		  AND t.relname = ?
		ORDER BY i.indisprimary DESC, i.indnkeyatts DESC, i.indexrelid, k.ordinality
	`, table).Rows()
	if err != nil {
		return nil, fmt.Errorf("PostgreSQL compatibility: failed to inspect unique indexes for %s: %w", table, err)
	}
	defer rows.Close()

	indexes := make(map[string][]string)
	for rows.Next() {
		var indexID, column string
		if err := rows.Scan(&indexID, &column); err != nil {
			return nil, fmt.Errorf("PostgreSQL compatibility: failed to read unique index for %s: %w", table, err)
		}
		indexes[indexID] = append(indexes[indexID], column)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("PostgreSQL compatibility: failed to read unique indexes for %s: %w", table, err)
	}

	type candidate struct {
		columns []string
	}
	var candidates []candidate
	for _, indexColumns := range indexes {
		if len(indexColumns) == 0 {
			continue
		}
		usable := true
		for _, column := range indexColumns {
			if !insertColumns[strings.ToLower(column)] {
				usable = false
				break
			}
		}
		if usable {
			candidates = append(candidates, candidate{columns: indexColumns})
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("PostgreSQL compatibility: no usable unique key found for %s", table)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return len(candidates[i].columns) > len(candidates[j].columns)
	})
	return candidates[0].columns, nil
}

func quoteIdentifier(identifier string) string {
	return "\"" + strings.ReplaceAll(identifier, "\"", "\"\"") + "\""
}

func quoteIdentifiers(columns []string) string {
	quoted := make([]string, len(columns))
	for i, column := range columns {
		quoted[i] = quoteIdentifier(column)
	}
	return strings.Join(quoted, ", ")
}
