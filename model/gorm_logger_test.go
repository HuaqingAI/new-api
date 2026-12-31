package model

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/proto"
	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 保护契约:数据库驱动错误消息可能内联数据值,非 DEBUG 下日志只保留错误码。
func TestSanitizeDBErrorStripsDriverMessage(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		want   string
		leaked string
	}{
		{
			name:   "mysql duplicate entry",
			err:    &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'secret-value' for key 'users.idx'"},
			want:   "mysql error 1062",
			leaked: "secret-value",
		},
		{
			name:   "postgres unique violation",
			err:    &pgconn.PgError{Code: "23505", Message: "duplicate key value", Detail: "Key (k)=(secret-value) already exists."},
			want:   "postgres error SQLSTATE 23505",
			leaked: "secret-value",
		},
		{
			name:   "postgres pooler prepared statement conflict gets remediation hint",
			err:    &pgconn.PgError{Severity: "FATAL", Code: "08P01", Message: "prepared statement name is already in use: stmt_secret-value"},
			want:   "postgres error SQLSTATE 08P01: prepared statement conflict with a transaction-pooling proxy (PgBouncer/Neon/Supabase); other clients sharing this database must disable prepared statements, or upgrade PgBouncer to >=1.21 with max_prepared_statements enabled",
			leaked: "secret-value",
		},
		{
			name:   "clickhouse exception",
			err:    &proto.Exception{Code: 241, Message: "Memory limit exceeded while processing 'secret-value'"},
			want:   "clickhouse error 241",
			leaked: "secret-value",
		},
		{
			name:   "wrapped driver error",
			err:    fmt.Errorf("exec failed: %w", &mysql.MySQLError{Number: 1064, Message: "syntax error near 'secret-value'"}),
			want:   "mysql error 1064",
			leaked: "secret-value",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeDBError(tc.err)
			require.Error(t, got)
			assert.Equal(t, tc.want, got.Error())
			assert.NotContains(t, got.Error(), tc.leaked)
		})
	}
}

func TestSanitizeDBErrorSQLiteDriver(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	execErr := db.Exec("INSERT INTO missing_table (k) VALUES (?)", "secret-value").Error
	require.Error(t, execErr)

	got := sanitizeDBError(execErr)
	assert.Regexp(t, `^sqlite error \d+$`, got.Error())
	assert.NotContains(t, got.Error(), "secret-value")
}

func TestSanitizeDBErrorKeepsNonDriverErrors(t *testing.T) {
	err := fmt.Errorf("dial tcp 127.0.0.1:3306: connect: connection refused")
	assert.Equal(t, err, sanitizeDBError(err))
}

// 保护契约:经 gorm 真实链路,错误日志同时满足 SQL 参数化、驱动错误脱敏、
// 调用点归因到业务代码;DEBUG=true 恢复参数值与错误原文。
func TestGormLoggerEndToEndSanitizedOutput(t *testing.T) {
	previousDebug := common.DebugEnabled
	t.Cleanup(func() { common.DebugEnabled = previousDebug })

	execQuery := func() string {
		var buf bytes.Buffer
		db, err := openDatabase(sqliteDialector{sqlite.Dialector{DSN: ":memory:"}}, true)
		require.NoError(t, err)
		pool, err := db.DB()
		require.NoError(t, err)
		defer pool.Close()
		db = db.Session(&gorm.Session{Logger: newGormLogger(&buf)})
		err = db.Exec("SELECT * FROM missing_table WHERE k = ?", "secret-value").Error
		require.EqualError(t, err, "Database error, please contact the administrator")
		return buf.String()
	}

	common.DebugEnabled = false
	out := execQuery()
	assert.Contains(t, out, "k = ?")
	assert.NotContains(t, out, "secret-value")
	assert.Contains(t, out, "sqlite error")
	assert.Contains(t, out, "gorm_logger_test.go")

	common.DebugEnabled = true
	debugOut := execQuery()
	assert.Contains(t, debugOut, "secret-value")
	assert.Contains(t, debugOut, "no such table")
}

func TestDatabaseErrorProtectionDatabaseMatrix(t *testing.T) {
	assert.Nil(t, DatabaseErrorCause(nil))
	assert.Equal(t, gorm.ErrRecordNotFound, DatabaseErrorCause(gorm.ErrRecordNotFound))
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := os.Getenv("TEST_MYSQL_DSN")
			if dialect == "postgres" {
				dsn = os.Getenv("TEST_POSTGRES_DSN")
			}
			if dialect == "sqlite" {
				dsn = "local"
				previousPath := common.SQLitePath
				common.SQLitePath = filepath.Join(t.TempDir(), "errors.db")
				t.Cleanup(func() { common.SQLitePath = previousPath })
			}
			if dsn == "" {
				t.Skip("test database DSN is not configured")
			}
			t.Setenv("DATABASE_ERROR_TEST_DSN", dsn)
			for _, isLog := range []bool{false, true} {
				t.Run(fmt.Sprintf("log_database_%t", isLog), func(t *testing.T) {
					db, _, err := chooseDB("DATABASE_ERROR_TEST_DSN", isLog)
					require.NoError(t, err)
					pool, err := db.DB()
					require.NoError(t, err)
					t.Cleanup(func() { assert.NoError(t, pool.Close()) })
					const table = "database_error_protection_test"
					row := struct {
						ID    int
						Value string `gorm:"size:64;unique"`
					}{ID: 1, Value: "sensitive-query-value"}
					require.NoError(t, db.Table(table).AutoMigrate(&row))
					t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
					require.NoError(t, db.Table(table).Create(&row).Error)
					row.ID = 2
					err = db.Table(table).Create(&row).Error
					require.EqualError(t, err, "Database error, please contact the administrator")
					assert.NotContains(t, err.Error(), row.Value)
					assert.NotContains(t, sanitizeDBError(err).Error(), row.Value)
					assert.Regexp(t, `(?i)duplicate|unique`, DatabaseErrorCause(err).Error())
					wrapped := fmt.Errorf("create failed: %w", err)
					assert.Regexp(t, `(?i)duplicate|unique`, DatabaseErrorCause(wrapped).Error())
					assert.EqualError(t, common.PublicError(err), "Database error, please contact the administrator")
					assert.EqualError(t, common.PublicError(wrapped), "create failed: Database error, please contact the administrator")
					var missing struct{ ID int }
					assert.ErrorIs(t, db.Table(table).First(&missing, 99).Error, gorm.ErrRecordNotFound)
					var values []string
					err = db.Table("missing_sensitive_table").Select("value").Scan(&values).Error
					require.EqualError(t, err, "Database error, please contact the administrator")
					assert.Contains(t, DatabaseErrorCause(err).Error(), "missing_sensitive_table")
					wrapped = fmt.Errorf("query failed: %w", err)
					assert.Contains(t, DatabaseErrorCause(wrapped).Error(), "missing_sensitive_table")
					assert.EqualError(t, common.PublicError(wrapped), "query failed: Database error, please contact the administrator")
					_, err = db.Table("missing_sensitive_table").Select("value").Rows()
					require.EqualError(t, err, "Database error, please contact the administrator")
					rollback := errors.New("business rollback")
					assert.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error { return rollback }), rollback)
				})
			}
		})
	}
}
