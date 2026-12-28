package database

import (
	"database/sql"
	"time"

	"github.com/tiagocosta/shipwave/pkg/gormlog"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const (
	Postgres = "postgres"
	Mysql    = "mysql"
	MariaDB  = "mariadb"
	Redis    = "redis"
)

const (
	StandardSql = "standard"
	GormSql     = "gorm"
)

// slowQueryThreshold is the duration past which a query is logged, "slow
// query", at warn level.
const slowQueryThreshold = 200 * time.Millisecond

// NewGormDB opens GORM on dbPool. It does not ping the database: the pool
// is already connected (database.OpenDB pings it).
//
// GORM logs to slog's default logger (the app's, set by cmd/main.go) only
// the queries slower than slowQueryThreshold, with the ids of their context
// and their SQL, never its values (gormlog.New). A failed query is not
// logged: the error goes to the caller.
func NewGormDB(dbType string, dbPool *sql.DB) *gorm.DB {
	var gormDB *gorm.DB
	config := &gorm.Config{DisableAutomaticPing: true, Logger: gormlog.New(nil, slowQueryThreshold)}

	switch dbType {
	case Mysql, MariaDB:
		gormDB, _ = gorm.Open(mysql.New(mysql.Config{
			Conn: dbPool,
		}), config)
	default:
		gormDB, _ = gorm.Open(postgres.New(postgres.Config{
			Conn: dbPool,
		}), config)
	}

	return gormDB
}
