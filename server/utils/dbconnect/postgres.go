// Package dbconnect provides the PostgreSQL connection path used by startup,
// recovery and the first-run initialization API.
package dbconnect

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"oneclickvirt/model/config"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

const DefaultPostgresParams = "sslmode=prefer&timezone=Asia%2FShanghai"

// postgresLongTextDialector maps GORM's MySQL-oriented longtext model tags to
// PostgreSQL TEXT while preserving LONGTEXT capacity on MySQL and MariaDB.
type postgresLongTextDialector struct {
	gorm.Dialector
}

var _ gorm.SavePointerDialectorInterface = postgresLongTextDialector{}

// Embedding gorm.Dialector only promotes methods on that interface, so the
// wrapped PostgreSQL driver's savepoint support has to be exposed explicitly.
func (d postgresLongTextDialector) SavePoint(tx *gorm.DB, name string) error {
	return tx.Exec("SAVEPOINT " + postgresSavepointIdentifier(name)).Error
}

func (d postgresLongTextDialector) RollbackTo(tx *gorm.DB, name string) error {
	return tx.Exec("ROLLBACK TO SAVEPOINT " + postgresSavepointIdentifier(name)).Error
}

func postgresSavepointIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func (d postgresLongTextDialector) DataTypeOf(field *schema.Field) string {
	if strings.EqualFold(string(field.DataType), "longtext") {
		return "text"
	}
	return d.Dialector.DataTypeOf(field)
}

type postgresLongTextMigrator struct {
	postgres.Migrator
}

func (m postgresLongTextMigrator) FullDataTypeOf(field *schema.Field) clause.Expr {
	if strings.EqualFold(string(field.DataType), "longtext") {
		fieldCopy := *field
		fieldCopy.DataType = schema.DataType("text")
		return m.Migrator.FullDataTypeOf(&fieldCopy)
	}
	return m.Migrator.FullDataTypeOf(field)
}

func (d postgresLongTextDialector) Migrator(db *gorm.DB) gorm.Migrator {
	base := postgres.Migrator{
		Migrator: migrator.Migrator{
			Config: migrator.Config{
				DB:                          db,
				Dialector:                   d.Dialector,
				CreateIndexAfterCreateTable: true,
			},
		},
	}
	return postgresLongTextMigrator{Migrator: base}
}

func openPostgresGORM(dsn string, cfg *gorm.Config) (*gorm.DB, error) {
	if cfg == nil {
		cfg = &gorm.Config{}
	}
	options := *cfg
	options.DisableAutomaticPing = true
	return gorm.Open(postgresLongTextDialector{Dialector: postgres.Open(dsn)}, &options)
}

func openPostgresPool(ctx context.Context, dsn string, cfg *gorm.Config) (*gorm.DB, error) {
	db, err := openPostgresGORM(dsn, cfg)
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	return db, nil
}

func isPostgresDatabaseMissing(err error) bool {
	var stateError interface{ SQLState() string }
	return errors.As(err, &stateError) && stateError.SQLState() == "3D000"
}

func postgresDSN(host, port, database, username, password string, params url.Values) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(username, password),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + database,
	}
	// pgx/stdlib forwards runtime parameters as startup options. Keep
	// timezone paths readable in the query value; PostgreSQL expects
	// "Asia/Shanghai", not the percent-encoded text "Asia%2FShanghai".
	u.RawQuery = strings.ReplaceAll(params.Encode(), "%2F", "/")
	return u.String()
}

// postgresParams converts the legacy mysql config section into PostgreSQL
// runtime parameters. MySQL driver-only options from older config.yaml files
// must not be forwarded to pgx as PostgreSQL startup parameters.
func postgresParams(raw string) (url.Values, error) {
	params, err := url.ParseQuery(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("PostgreSQL 高级连接参数格式错误")
	}
	for key, values := range params {
		if len(values) != 1 {
			return nil, fmt.Errorf("数据库连接参数 %q 重复", key)
		}
		switch strings.ToLower(key) {
		case "charset", "parsetime", "loc", "time_zone", "collation", "collation_connection",
			"tls", "timeout", "readtimeout", "writetimeout",
			"transaction_isolation", "tx_isolation", "transaction_read_only", "tx_read_only":
			delete(params, key)
		}
	}
	if params.Get("sslmode") == "" {
		params.Set("sslmode", "prefer")
	}
	if params.Get("timezone") == "" && params.Get("TimeZone") == "" {
		params.Set("timezone", "Asia/Shanghai")
	}
	return params, nil
}

// OpenPostgres connects with pgx through GORM's PostgreSQL dialector. When
// AutoCreate is enabled, a missing database is created through the maintenance
// database; no existing database or table is dropped or recreated.
func OpenPostgres(ctx context.Context, m config.MysqlConfig, gormConfig *gorm.Config) (*gorm.DB, Info, error) {
	info := Info{Type: "postgres", Params: m.Config}
	if strings.TrimSpace(m.Username) == "" {
		return nil, info, fmt.Errorf("数据库用户名不能为空")
	}
	host := strings.TrimSpace(m.Path)
	if host == "" {
		host = "127.0.0.1"
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if strings.ContainsAny(host, " \t\r\n/?#@()[]") || (strings.Contains(host, ":") && net.ParseIP(host) == nil) {
		return nil, info, fmt.Errorf("数据库地址必须是主机名或 IP，不包含协议和端口")
	}
	port := strings.TrimSpace(m.Port)
	if port == "" {
		port = "5432"
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return nil, info, fmt.Errorf("数据库端口必须在 1-65535 范围内")
	}
	database := strings.TrimSpace(m.Dbname)
	if database == "" {
		return nil, info, fmt.Errorf("数据库名称不能为空")
	}

	params, err := postgresParams(m.Config)
	if err != nil {
		return nil, info, err
	}
	sslMode := strings.ToLower(strings.TrimSpace(params.Get("sslmode")))
	switch sslMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return nil, info, fmt.Errorf("不支持的 PostgreSQL SSL 模式")
	}
	if params.Get("TimeZone") == "" && params.Get("timezone") == "" {
		params.Set("TimeZone", "Asia/Shanghai")
	}
	info.Params = params.Encode()

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	dsn := postgresDSN(host, port, database, m.Username, m.Password, params)
	var db *gorm.DB
	if m.AutoCreate && database != "postgres" {
		// First try the target database. Existing managed PostgreSQL instances
		// often restrict CONNECT on the maintenance database; they should not
		// need that privilege when the application database already exists.
		db, err = openPostgresPool(ctx, dsn, gormConfig)
		if err != nil && !isPostgresDatabaseMissing(err) {
			return nil, info, fmt.Errorf("连接 PostgreSQL 数据库失败: %w", err)
		}
		if err != nil {
			adminDSN := postgresDSN(host, port, "postgres", m.Username, m.Password, params)
			admin, adminErr := openPostgresGORM(adminDSN, gormConfig)
			if adminErr != nil {
				return nil, info, fmt.Errorf("连接 PostgreSQL 管理数据库失败，请确认用户可连接 postgres 数据库")
			}
			adminPool, adminErr := admin.DB()
			if adminErr != nil {
				return nil, info, fmt.Errorf("获取 PostgreSQL 管理连接失败: %w", adminErr)
			}
			adminPool.SetMaxOpenConns(1)
			defer adminPool.Close()
			if adminErr = adminPool.PingContext(ctx); adminErr != nil {
				return nil, info, fmt.Errorf("连接 PostgreSQL 管理数据库失败: %w", adminErr)
			}
			var exists bool
			if adminErr = admin.WithContext(ctx).
				Raw("SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = ?)", database).
				Scan(&exists).Error; adminErr != nil {
				return nil, info, fmt.Errorf("检查 PostgreSQL 数据库是否存在失败: %w", adminErr)
			}
			if !exists {
				quotedName := "\"" + strings.ReplaceAll(database, "\"", "\"\"") + "\""
				if adminErr = admin.WithContext(ctx).Exec("CREATE DATABASE " + quotedName).Error; adminErr != nil {
					// Another initializer may have created the database between the
					// existence check and CREATE DATABASE. Treat that race as success
					// only after checking the catalog again.
					var created bool
					checkErr := admin.WithContext(ctx).
						Raw("SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = ?)", database).
						Scan(&created).Error
					if checkErr != nil || !created {
						return nil, info, fmt.Errorf("自动创建 PostgreSQL 数据库失败；请预先创建数据库或授予 CREATEDB 权限: %w", adminErr)
					}
				}
			}
		}
	}
	if db == nil {
		db, err = openPostgresPool(ctx, dsn, gormConfig)
		if err != nil {
			return nil, info, fmt.Errorf("连接 PostgreSQL 数据库失败: %w", err)
		}
	}
	pool, err := db.DB()
	if err != nil {
		return nil, info, fmt.Errorf("获取 PostgreSQL 连接池失败: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = pool.Close()
		}
	}()
	if err := db.WithContext(ctx).Raw("SELECT version()").Scan(&info.Version).Error; err != nil {
		return nil, info, fmt.Errorf("检测 PostgreSQL 版本失败: %w", err)
	}

	maxIdle, maxOpen, lifetime := m.MaxIdleConns, m.MaxOpenConns, m.MaxLifetime
	if maxIdle <= 0 {
		maxIdle = 20
	}
	if maxOpen <= 0 {
		maxOpen = 200
	}
	if lifetime <= 0 {
		lifetime = 1800
	}
	pool.SetMaxOpenConns(maxOpen)
	pool.SetMaxIdleConns(maxIdle)
	pool.SetConnMaxLifetime(time.Duration(lifetime) * time.Second)
	pool.SetConnMaxIdleTime(10 * time.Minute)
	keep = true
	return db, info, nil
}
