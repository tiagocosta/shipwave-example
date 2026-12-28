package gormrepo

import (
	"github.com/stretchr/testify/suite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// dryRunSuite runs GORM in dry run mode: it builds each statement without
// sending it, so the tests check the SQL of a repository, for PostgreSQL and
// MySQL, with no database. Embed it in the suite of the repository.
type dryRunSuite struct {
	suite.Suite
	// statements are the SQL of the statements run, with their values
	statements []string
	// vars are the values of the last statement
	vars []any
}

func (suite *dryRunSuite) SetupTest() {
	suite.statements, suite.vars = nil, nil
}

func postgresDialector() gorm.Dialector {
	return postgres.Open("host=127.0.0.1 port=1 dbname=test")
}

func mysqlDialector() gorm.Dialector {
	return mysql.New(mysql.Config{DSN: "app@tcp(127.0.0.1:1)/test", SkipInitializeWithVersion: true})
}

// dryRun opens a GORM that records the statements it would run.
func (suite *dryRunSuite) dryRun(dialector gorm.Dialector) *gorm.DB {
	// without the transaction GORM opens around each write, which connects
	db, err := gorm.Open(dialector, &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	suite.Require().NoError(err)

	record := func(db *gorm.DB) {
		suite.statements = append(suite.statements, db.Dialector.Explain(db.Statement.SQL.String(), db.Statement.Vars...))
		suite.vars = db.Statement.Vars
	}
	suite.Require().NoError(db.Callback().Create().After("gorm:create").Register("test:record", record))
	suite.Require().NoError(db.Callback().Query().After("gorm:query").Register("test:record", record))
	suite.Require().NoError(db.Callback().Update().After("gorm:update").Register("test:record", record))
	suite.Require().NoError(db.Callback().Delete().After("gorm:delete").Register("test:record", record))
	return db
}
