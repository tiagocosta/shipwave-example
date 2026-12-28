package gormrepo

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/tiagocosta/shipwave-example/internal/framework/database"
	shipwavedb "github.com/tiagocosta/shipwave/pkg/database"
	"gorm.io/gorm"
)

// The repository tests that need a database run on a real one, in a container
// (testcontainers), with the migrations of migrations/ applied: they check
// what the SQL does, not only how it reads. Without Docker they are skipped.
//
// One container serves the package: the first suite that needs it starts it
// and TestMain stops it. Each test starts from empty tables (see
// databaseSuite), so the tests do not depend on each other.

const (
	testDatabaseImage    = "postgres:16-alpine"
	testDatabasePort     = "5432/tcp"
	testDatabaseName     = "test"
	testDatabaseUser     = "test"
	testDatabasePassword = "test"
)

// migrationsDir is the migrations folder of the project, from this package.
var migrationsDir = filepath.Join("..", "..", "..", "..", "migrations")

var testDatabase struct {
	once      sync.Once
	container testcontainers.Container
	db        *gorm.DB
	err       error
}

func TestMain(m *testing.M) {
	m.Run()
	if testDatabase.container != nil {
		_ = testcontainers.TerminateContainer(testDatabase.container)
	}
}

// openTestDatabase starts the container, on the first call, and gives GORM on
// it, opened as the app opens it.
func openTestDatabase() (*gorm.DB, error) {
	testDatabase.once.Do(func() {
		testDatabase.db, testDatabase.err = startTestDatabase(context.Background())
	})
	return testDatabase.db, testDatabase.err
}

func startTestDatabase(ctx context.Context) (*gorm.DB, error) {
	container, err := runTestContainer(ctx)
	testDatabase.container = container
	if err != nil {
		return nil, fmt.Errorf("start the database: %w", err)
	}

	host, err := container.Host(ctx)
	if err != nil {
		return nil, err
	}
	port, err := container.MappedPort(ctx, testDatabasePort)
	if err != nil {
		return nil, err
	}

	settings := shipwavedb.Settings{
		Type:     shipwavedb.Postgres,
		Host:     host,
		Port:     port.Port(),
		User:     testDatabaseUser,
		Password: testDatabasePassword,
		Name:     testDatabaseName,
		SSLMode:  "disable",
	}

	if err := migrate(settings); err != nil {
		return nil, err
	}

	db, err := shipwavedb.OpenDB(settings, database.GormSql)
	if err != nil {
		return nil, err
	}

	return database.NewGormDB(settings.Type, db.Pool), nil
}

func runTestContainer(ctx context.Context) (testcontainers.Container, error) {
	return postgres.Run(ctx, testDatabaseImage,
		postgres.WithDatabase(testDatabaseName),
		postgres.WithUsername(testDatabaseUser),
		postgres.WithPassword(testDatabasePassword),
		postgres.BasicWaitStrategies(),
	)
}

// migrate runs the up migrations of migrations/, in the order of their
// versions, as "shipwave migrate up" does.
func migrate(settings shipwavedb.Settings) error {
	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.up.sql"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	// with no arguments, a statement goes by the simple protocol, which takes
	// a file of many statements
	dsn := settings.DSN()
	driver := "pgx"

	db, err := sql.Open(driver, dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	for _, file := range files {
		statements, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if _, err := db.Exec(string(statements)); err != nil {
			return fmt.Errorf("migrate %s: %w", filepath.Base(file), err)
		}
	}

	return nil
}

// databaseSuite gives a suite the test database. Embed it in the suite of a
// repository and name, in tables, the tables its tests write to: each test
// starts with them empty.
type databaseSuite struct {
	suite.Suite
	ctx context.Context
	db  *gorm.DB
	// tables are emptied in order: the tables that reference others first.
	tables []string
}

func (suite *databaseSuite) SetupSuite() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())

	db, err := openTestDatabase()
	suite.Require().NoError(err)
	suite.db = db
	suite.ctx = context.Background()
}

func (suite *databaseSuite) SetupTest() {
	for _, table := range suite.tables {
		suite.Require().NoError(suite.db.Exec("DELETE FROM " + table).Error)
	}
}
