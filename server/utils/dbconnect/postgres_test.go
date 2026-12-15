package dbconnect

import (
	"net/url"
	"strings"
	"testing"

	"oneclickvirt/model/config"
)

func TestPostgresDSNUsesURLSafeCredentialsAndIPv6(t *testing.T) {
	params := url.Values{"sslmode": []string{"verify-full"}, "timezone": []string{"Asia/Shanghai"}}
	dsn := postgresDSN("2001:db8::1", "5432", "oneclickvirt", "user:name", " p@ss:/?#&%+\\\" ", params)
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	username := parsed.User.Username()
	password, hasPassword := parsed.User.Password()
	if parsed.Scheme != "postgres" || parsed.Hostname() != "2001:db8::1" ||
		parsed.Port() != "5432" || parsed.Path != "/oneclickvirt" ||
		username != "user:name" || !hasPassword || password != " p@ss:/?#&%+\\\" " {
		t.Fatalf("DSN changed a connection component: %#v", parsed)
	}
	if parsed.Query().Get("sslmode") != "verify-full" || parsed.Query().Get("timezone") != "Asia/Shanghai" {
		t.Fatal("DSN lost PostgreSQL connection options")
	}
	if !strings.Contains(dsn, "timezone=Asia/Shanghai") {
		t.Fatalf("DSN encoded the PostgreSQL timezone path: %s", dsn)
	}
}

func TestPostgresParamsFilterLegacyMySQLSettings(t *testing.T) {
	params, err := postgresParams(DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"charset", "parseTime", "loc", "time_zone"} {
		if _, exists := params[key]; exists {
			t.Fatalf("MySQL-only parameter %q leaked into PostgreSQL DSN", key)
		}
	}
	if params.Get("sslmode") != "prefer" || params.Get("timezone") != "Asia/Shanghai" {
		t.Fatalf("PostgreSQL defaults missing after filtering: %v", params)
	}
}

func TestOpenPostgresRejectsInvalidConfigurationBeforeNetwork(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.MysqlConfig
	}{
		{name: "missing username", cfg: config.MysqlConfig{Type: "postgres"}},
		{name: "invalid host", cfg: config.MysqlConfig{Type: "postgres", Username: "app", Path: "bad host"}},
		{name: "invalid port", cfg: config.MysqlConfig{Type: "postgres", Username: "app", Port: "5432:tcp"}},
		{name: "missing database", cfg: config.MysqlConfig{Type: "postgres", Username: "app", Dbname: "  "}},
		{name: "unsupported ssl mode", cfg: config.MysqlConfig{Type: "postgres", Username: "app", Dbname: "app", Config: "sslmode=skip-verify"}},
		{name: "duplicate ssl option", cfg: config.MysqlConfig{Type: "postgres", Username: "app", Dbname: "app", Config: "sslmode=prefer&sslmode=require"}},
		{name: "malformed options", cfg: config.MysqlConfig{Type: "postgres", Username: "app", Dbname: "app", Config: "sslmode=%Q"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := OpenPostgres(t.Context(), tc.cfg, nil)
			if err == nil {
				t.Fatal("invalid PostgreSQL configuration was accepted")
			}
			if strings.Contains(err.Error(), tc.cfg.Password) && tc.cfg.Password != "" {
				t.Fatal("error leaked the database password")
			}
		})
	}
}

func TestOpenDispatcherAcceptsPostgreSQLAliases(t *testing.T) {
	for _, dbType := range []string{"postgres", "postgresql"} {
		t.Run(dbType, func(t *testing.T) {
			_, _, err := Open(t.Context(), config.MysqlConfig{
				Type: dbType, Username: "app", Dbname: "app", Config: "sslmode=skip-verify",
			}, nil)
			if err == nil || !strings.Contains(err.Error(), "PostgreSQL SSL") {
				t.Fatalf("Open(%q) did not dispatch to the PostgreSQL driver: %v", dbType, err)
			}
		})
	}
}
