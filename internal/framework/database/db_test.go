package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"gorm.io/gorm"
)

type user struct {
	ID    int64
	Email string
}

type dbTestSuite struct {
	suite.Suite
	logs *logtest.Recorder
	db   *gorm.DB
}

func TestDBTestSuite(t *testing.T) {
	suite.Run(t, new(dbTestSuite))
}

// SetupTest opens GORM on a pool where nothing listens, with slog's default
// logger recording, as cmd/main.go makes the app's logger the default one.
func (suite *dbTestSuite) SetupTest() {
	var log *slog.Logger
	log, suite.logs = logtest.New()
	previous := slog.Default()
	slog.SetDefault(log)
	suite.T().Cleanup(func() { slog.SetDefault(previous) })

	pool, err := sql.Open("pgx", "postgres://app:secret@127.0.0.1:1/app?connect_timeout=1")
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = pool.Close() })
	suite.db = NewGormDB(Postgres, pool)
}

// The error of a failed query goes to the caller, which answers it or logs
// it: GORM does not log it, with the values of the query.
func (suite *dbTestSuite) Test_GivenAFailedQuery_WhenRun_ThenGormLogsNothing() {
	var users []user

	err := suite.db.WithContext(context.Background()).Where("email = ?", "ana@example.com").Find(&users).Error

	suite.Require().Error(err)
	suite.Empty(suite.logs.Records())
}

func (suite *dbTestSuite) Test_GivenASlowQuery_WhenRun_ThenItIsLoggedWithoutItsValues() {
	suite.Require().NoError(suite.db.Callback().Query().Before("gorm:query").Register("test:slow", func(*gorm.DB) {
		time.Sleep(slowQueryThreshold + 50*time.Millisecond)
	}))
	var users []user

	err := suite.db.Session(&gorm.Session{DryRun: true}).Where("email = ?", "ana@example.com").Find(&users).Error

	suite.Require().NoError(err)
	record, ok := suite.logs.Find("slow query")
	suite.Require().True(ok)
	suite.Equal(slog.LevelWarn, record.Level)
	suite.Equal(`SELECT * FROM "users" WHERE email = $1`, record.Attrs["sql"])
	for key, value := range record.Attrs {
		suite.NotContains(fmt.Sprint(value), "ana@example.com", key)
	}
}
