package engine

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/commands"
	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave-example/internal/framework/crypto"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/usersv1"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/routes"
	"github.com/tiagocosta/shipwave-example/internal/framework/mail"
	"github.com/tiagocosta/shipwave-example/internal/framework/messaging"
	gormrepo "github.com/tiagocosta/shipwave-example/internal/framework/repository/gorm"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/grpcauth"
	"github.com/tiagocosta/shipwave/pkg/grpcx"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/mailer"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type engineTestSuite struct {
	suite.Suite
	log  *slog.Logger
	logs *logtest.Recorder
}

func TestEngineTestSuite(t *testing.T) {
	suite.Run(t, new(engineTestSuite))
}

func (suite *engineTestSuite) SetupTest() {
	suite.log, suite.logs = logtest.New()
}

// testConfig is a configuration that opens no connection.
func testConfig() *config.Config {
	return &config.Config{
		ShutdownTimeout: time.Second,
		HTTP:            config.HTTP{Port: "0"},
		GRPC: config.GRPC{
			MaxRecvMsgSizeMB: 4,
			MaxSendMsgSizeMB: 4,
		},
		Token: config.Token{
			AccessTTL:         time.Minute,
			RefreshTTL:        time.Hour,
			ActivationTTL:     time.Minute,
			ForgotPasswordTTL: time.Minute,
			CleanupInterval:   time.Hour,
			CleanupRetention:  time.Hour,
			CleanupTimeout:    time.Second,
			CleanupBatchSize:  1000,
		},
		PasswordHash: config.PasswordHash{Concurrency: 1, Wait: time.Second},
	}
}

// captureLogs sends the logs of app to the suite's recorder.
func (suite *engineTestSuite) captureLogs(app *App) {
	app.Logger = suite.log
}

// noErrors checks no record is at error level.
func (suite *engineTestSuite) noErrors() {
	for _, record := range suite.logs.Records() {
		suite.Less(record.Level, slog.LevelError, record.Message)
	}
}

func (suite *engineTestSuite) serve(app *App, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	app.HTTP.Server.Handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// probeApp is an app on a database that does not answer, built as New
// does.
func (suite *engineTestSuite) probeApp(cfg *config.Config) *App {
	return suite.wiredApp(cfg)
}

// The liveness checks nothing; the readiness pings the services of the app,
// and only the database is required.
func (suite *engineTestSuite) Test_GivenTheApp_WhenTheProbesAreCalled_ThenTheReadinessReportsItsServices() {
	app := suite.probeApp(testConfig())

	live := suite.serve(app, http.MethodGet, "/livez")
	ready := suite.serve(app, http.MethodGet, "/readyz")

	suite.Equal(http.StatusOK, live.Code)
	suite.JSONEq(`{"data":{"status":"alive"}}`, live.Body.String())
	suite.Equal(http.StatusServiceUnavailable, ready.Code, "the database does not answer")
	suite.JSONEq(`{"data":{"status":"not_ready","checks":{"database":"down","cache":"disabled","rate_limit":"disabled","messaging":"disabled"}}}`, ready.Body.String())
}

// After the shutdown signal, the app keeps serving for APP_SHUTDOWN_DELAY
// with the readiness answering 503, so the load balancer stops sending
// requests before the server stops.
func (suite *engineTestSuite) Test_GivenAShutdownDelay_WhenDrain_ThenTheReadinessIsDrainingWhileTheRoutesAreServed() {
	cfg := testConfig()
	cfg.ShutdownDelay = 300 * time.Millisecond
	app := suite.probeApp(cfg)
	start := time.Now()
	drained := make(chan struct{})

	go func() {
		app.Drain()
		close(drained)
	}()

	suite.Eventually(func() bool {
		return suite.serve(app, http.MethodGet, "/readyz").Code == http.StatusServiceUnavailable &&
			strings.Contains(suite.serve(app, http.MethodGet, "/readyz").Body.String(), `"draining"`)
	}, time.Second, 10*time.Millisecond)
	suite.Equal(http.StatusUnauthorized, suite.serve(app, http.MethodGet, "/api/v1/users/me").Code, "still served")
	suite.Equal(http.StatusOK, suite.serve(app, http.MethodGet, "/livez").Code, "a draining app is not restarted")
	select {
	case <-drained:
		suite.Fail("Drain returned before the delay")
	default:
	}
	<-drained
	suite.GreaterOrEqual(time.Since(start), cfg.ShutdownDelay)
	draining, ok := suite.logs.Find("draining")
	suite.Require().True(ok)
	suite.Equal(cfg.ShutdownDelay, draining.Attrs["delay"])
}

func (suite *engineTestSuite) Test_GivenNoShutdownDelay_WhenDrain_ThenItReturnsAtOnce() {
	app := suite.probeApp(testConfig())
	start := time.Now()

	app.Drain()

	suite.Less(time.Since(start), 100*time.Millisecond)
	suite.Equal(http.StatusServiceUnavailable, suite.serve(app, http.MethodGet, "/readyz").Code)
	suite.Zero(suite.logs.Count("draining"))
}

func (suite *engineTestSuite) Test_GivenAGrpcServer_WhenDrain_ThenItsHealthIsNotServing() {
	cfg := testConfig()
	cfg.GRPC.Port = "0"
	app := suite.probeApp(cfg)
	suite.Require().NotNil(app.GRPC)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	go func() { _ = app.GRPC.Server.Serve(lis) }()

	app.Drain()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	suite.Require().NoError(err)
	defer conn.Close()
	res, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
	suite.Require().NoError(err)
	suite.Equal(healthpb.HealthCheckResponse_NOT_SERVING, res.GetStatus())
}

func (suite *engineTestSuite) Test_GivenAGrpcPort_WhenNew_ThenCreatesTheGrpcServer() {
	cfg := testConfig()
	cfg.GRPC.Port = "0"
	app := suite.wiredApp(cfg)
	defer app.Shutdown(context.Background())

	suite.Require().NotNil(app.GRPC)
	suite.Contains(app.GRPC.Server.GetServiceInfo(), "grpc.health.v1.Health")
	suite.Contains(app.GRPC.Server.GetServiceInfo(), usersv1.UserDirectory_ServiceDesc.ServiceName)
	suite.Contains(app.GRPC.Server.GetServiceInfo(), usersv1.Account_ServiceDesc.ServiceName)
	suite.False(app.GRPC.Auth.Requires("/"+usersv1.UserDirectory_ServiceDesc.ServiceName+"/GetUser"), "mutual TLS authenticates the services")
	suite.True(app.GRPC.Auth.Requires("/"+usersv1.Account_ServiceDesc.ServiceName+"/GetMe"), "the account requires the access token")
	suite.NoError(app.GRPC.Auth.Verify(app.GRPC.Server),
		"every service registered in registerGrpcServices needs its auth rule")
}

func (suite *engineTestSuite) Test_GivenAMissingGrpcCertificate_WhenNew_ThenFails() {
	cfg := testConfig()
	cfg.GRPC.Port = "0"
	cfg.GRPC.TLSEnabled = true
	cfg.GRPC.TLSCertFile = suite.T().TempDir() + "/server.crt"
	cfg.GRPC.TLSKeyFile = suite.T().TempDir() + "/server.key"
	app := &App{Config: cfg, DB: suite.unreachableDB()}
	suite.captureLogs(app)
	defer app.Close()

	err := app.wire()

	suite.ErrorContains(err, "grpc server: load certificate")
}

func (suite *engineTestSuite) Test_GivenAServingGrpcServer_WhenShutdown_ThenItStops() {
	cfg := testConfig()
	cfg.GRPC.Port = "0"
	app := suite.wiredApp(cfg)
	served := make(chan error, 1)
	go func() { served <- app.GRPC.Serve() }()

	app.Shutdown(context.Background())

	select {
	case err := <-served:
		suite.NoError(err)
	case <-time.After(5 * time.Second):
		suite.Fail("the gRPC Serve did not return after Shutdown")
	}
}

func (suite *engineTestSuite) Test_GivenAnUnreachableDatabase_WhenNew_ThenFails() {
	cfg := testConfig()
	cfg.Database.Settings = database.Settings{
		Type: database.Postgres, Host: "127.0.0.1", Port: "1", User: "app", Name: "app",
	}

	app, err := New(cfg)

	suite.ErrorContains(err, "postgres")
	suite.Nil(app)
}

// serving is an app serving HTTP: served gets what Serve returns, and slow
// a value when a request to slowPath or briefPath starts. Those routes, added
// for the tests, run until their request is canceled (slowPath) or for
// briefDuration (briefPath).
type serving struct {
	app    *App
	addr   string
	served chan error
	slow   chan struct{}
}

const (
	slowPath      = "/test/slow"
	briefPath     = "/test/brief"
	briefDuration = 100 * time.Millisecond
)

// freeAddr returns a free address of 127.0.0.1, and its port.
func (suite *engineTestSuite) freeAddr() (addr, port string) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	addr = lis.Addr().String()
	_, port, err = net.SplitHostPort(addr)
	suite.Require().NoError(err)
	suite.Require().NoError(lis.Close())
	return addr, port
}

// servingApp builds the app with its HTTP server on a free port of 127.0.0.1
// and serves it.
func (suite *engineTestSuite) servingApp() serving {
	addr, port := suite.freeAddr()

	cfg := testConfig()
	cfg.HTTP.Port = port
	cfg.ShutdownTimeout = 300 * time.Millisecond
	app := suite.wiredApp(cfg)
	suite.captureLogs(app)

	s := serving{app: app, addr: addr, served: make(chan error, 1), slow: make(chan struct{}, 1)}
	routes := app.HTTP.Server.Handler
	app.HTTP.Server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case slowPath:
			s.slow <- struct{}{}
			<-r.Context().Done()
		case briefPath:
			s.slow <- struct{}{}
			time.Sleep(briefDuration)
			w.WriteHeader(http.StatusNoContent)
		default:
			routes.ServeHTTP(w, r)
		}
	})
	go func() { s.served <- app.HTTP.Serve() }()
	suite.Require().Eventually(func() bool {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			_ = conn.Close()
		}
		return err == nil
	}, 5*time.Second, 10*time.Millisecond, "the HTTP server must start")
	return s
}

// stopped waits for the Serve of servingApp to return.
func (suite *engineTestSuite) stopped(served chan error) {
	select {
	case err := <-served:
		suite.NoError(err)
	case <-time.After(5 * time.Second):
		suite.Fail("Serve did not return after Shutdown")
	}
}

func (suite *engineTestSuite) Test_GivenAServingApp_WhenShutdown_ThenTheHttpServerStops() {
	s := suite.servingApp()

	s.app.Shutdown(context.Background())

	suite.stopped(s.served)
}

// A request running at shutdown that ends before APP_SHUTDOWN_TIMEOUT gets
// its answer: Shutdown waits for it before closing the connections.
func (suite *engineTestSuite) Test_GivenABriefRequest_WhenShutdown_ThenItFinishes() {
	s := suite.servingApp()
	status := make(chan int, 1)
	go func() {
		res, err := http.Get("http://" + s.addr + briefPath)
		if err != nil {
			status <- 0
			return
		}
		_ = res.Body.Close()
		status <- res.StatusCode
	}()
	select {
	case <-s.slow:
	case <-time.After(5 * time.Second):
		suite.FailNow("the request did not start")
	}

	s.app.Shutdown(context.Background())

	suite.Equal(http.StatusNoContent, <-status)
	suite.stopped(s.served)
}

// A request still running at shutdown is closed at APP_SHUTDOWN_TIMEOUT:
// Shutdown does not wait for it.
func (suite *engineTestSuite) Test_GivenARunningRequest_WhenShutdown_ThenItReturnsAtTheTimeout() {
	s := suite.servingApp()
	go func() {
		res, err := http.Get("http://" + s.addr + slowPath)
		if err == nil {
			_ = res.Body.Close()
		}
	}()
	select {
	case <-s.slow:
	case <-time.After(5 * time.Second):
		suite.FailNow("the slow request did not start")
	}

	start := time.Now()
	done := make(chan struct{})
	go func() {
		s.app.Shutdown(context.Background())
		close(done)
	}()

	select {
	case <-done:
		suite.Less(time.Since(start), 2*time.Second, "APP_SHUTDOWN_TIMEOUT is 300ms")
	case <-time.After(3 * time.Second):
		suite.FailNow("Shutdown waited for the running request past APP_SHUTDOWN_TIMEOUT")
	}
	suite.stopped(s.served)
}

// The Redis cache connects on its first command: New does not need Redis
// running, and Shutdown closes the pool.
func (suite *engineTestSuite) Test_GivenARedisCache_WhenShutdown_ThenClosesIt() {
	cfg := testConfig()
	cfg.Cache = config.Cache{Type: config.CacheRedis}
	cfg.Redis = config.Redis{Host: "127.0.0.1:1", Prefix: "test"}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	suite.Require().NoError(app.openConnections())
	suite.Require().NotNil(app.Cache)
	suite.Require().NotNil(app.Redis)

	app.Shutdown(context.Background())

	suite.Nil(app.Cache)
	suite.Nil(app.Redis)
	suite.Equal(1, suite.logs.Count("redis closed cleanly"))
}

func (suite *engineTestSuite) Test_GivenAMailServer_WhenOpenConnections_ThenCreatesTheMailer() {
	cfg := testConfig()
	cfg.Smtp = config.Smtp{Host: "localhost", Port: 1025}
	app := &App{Config: cfg}
	suite.captureLogs(app)

	suite.Require().NoError(app.openConnections())

	suite.NotNil(app.Mailer)
}

// A mail server that accepts the connection and never answers holds an
// email up to SMTP_TIMEOUT, not longer.
func (suite *engineTestSuite) Test_GivenASilentMailServer_WhenSend_ThenItFailsAtTheTimeout() {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	defer lis.Close()
	cfg := testConfig()
	cfg.Smtp = config.Smtp{Host: "127.0.0.1", Port: lis.Addr().(*net.TCPAddr).Port, Timeout: 100 * time.Millisecond}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	suite.Require().NoError(app.openConnections())

	start := time.Now()
	err = app.Mailer.SendHTML(context.Background(), "john@example.com", "Hi", "<p>hi</p>")

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.Less(time.Since(start), time.Second)
}

// startHealthServer serves the standard gRPC health service on a free port of
// 127.0.0.1, until the test ends, and returns its address.
func (suite *engineTestSuite) startHealthServer() string {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	srv := grpc.NewServer()
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	suite.T().Cleanup(srv.Stop)
	return lis.Addr().String()
}

// grpcClientApp is an app that calls the gRPC service "health", served by a
// test server without TLS.
func (suite *engineTestSuite) grpcClientApp() *App {
	cfg := testConfig()
	cfg.GRPCClients = []config.GRPCClient{{
		Name:     "health",
		Prefix:   "GRPC_CLIENT_HEALTH_",
		Settings: grpcx.ClientSettings{Target: suite.startHealthServer(), Timeout: 5 * time.Second},
	}}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	return app
}

func checkHealth(conn grpc.ClientConnInterface) error {
	_, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
	return err
}

func (suite *engineTestSuite) Test_GivenAConfiguredService_WhenDialGrpc_ThenCallsItUntilClose() {
	app := suite.grpcClientApp()

	conn, err := app.dialGrpc("health")
	suite.Require().NoError(err)
	suite.Require().NoError(checkHealth(conn))

	app.Close()

	suite.Equal(codes.Canceled, status.Code(checkHealth(conn)), "the connection is closed")
	suite.Nil(app.grpcConns)
	suite.Equal(1, suite.logs.Count("grpc clients closed cleanly"))
	suite.noErrors()
}

func (suite *engineTestSuite) Test_GivenDialOptions_WhenDialGrpc_ThenTheInterceptorsRunAfterTheTimeout() {
	app := suite.grpcClientApp()
	var calls []string
	record := func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		_, hasDeadline := ctx.Deadline()
		calls = append(calls, method)
		suite.True(hasDeadline, "the default timeout is set first")
		return invoker(ctx, method, req, reply, cc, opts...)
	}

	conn, err := app.dialGrpc("health", grpc.WithChainUnaryInterceptor(record))
	suite.Require().NoError(err)
	defer app.Close()

	suite.Require().NoError(checkHealth(conn))
	suite.Equal([]string{"/grpc.health.v1.Health/Check"}, calls)
}

func (suite *engineTestSuite) Test_GivenAServiceNotConfigured_WhenDialGrpc_ThenFails() {
	app := suite.grpcClientApp()

	conn, err := app.dialGrpc("billing-api")

	suite.Nil(conn)
	suite.EqualError(err, `grpc client "billing-api" is not configured: add it to GRPC_CLIENT_SERVICES, with its GRPC_CLIENT_BILLING_API_TARGET`)
	suite.Empty(app.grpcConns)
}

func (suite *engineTestSuite) Test_GivenAMissingCertificate_WhenDialGrpc_ThenFailsWithTheServiceName() {
	app := suite.grpcClientApp()
	app.Config.GRPCClients[0].Settings.TLSEnabled = true
	app.Config.GRPCClients[0].Settings.TLSCAFile = suite.T().TempDir() + "/missing-ca.crt"

	conn, err := app.dialGrpc("health")

	suite.Nil(conn)
	suite.Require().Error(err)
	suite.Contains(err.Error(), `grpc client "health": read CA`)
	suite.Empty(app.grpcConns)
}

func (suite *engineTestSuite) Test_GivenNoGrpcClients_WhenClose_ThenLogsNothingAboutThem() {
	app := &App{Config: testConfig()}
	suite.captureLogs(app)

	app.Close()

	suite.Empty(suite.logs.Records())
}

func (suite *engineTestSuite) Test_GivenRedisSettings_WhenRedisOptions_ThenUsesThem() {
	options := redisOptions(config.Redis{
		Host:            "redis:6379",
		Username:        "user",
		Password:        "pass",
		TLS:             true,
		DialTimeout:     time.Second,
		ReadTimeout:     2 * time.Second,
		WriteTimeout:    3 * time.Second,
		PoolTimeout:     4 * time.Second,
		PoolSize:        5,
		MinIdleConns:    6,
		MaxIdleConns:    7,
		ConnMaxIdleTime: 8 * time.Second,
		ConnMaxLifetime: 9 * time.Second,
		MaxRetries:      10,
		MinRetryBackoff: time.Millisecond,
		MaxRetryBackoff: 2 * time.Millisecond,
	})

	suite.Equal("redis:6379", options.Addr)
	suite.Equal("user", options.Username)
	suite.Equal("pass", options.Password)
	suite.Require().NotNil(options.TLSConfig)
	suite.Equal(time.Second, options.DialTimeout)
	suite.Equal(2*time.Second, options.ReadTimeout)
	suite.Equal(3*time.Second, options.WriteTimeout)
	suite.Equal(4*time.Second, options.PoolTimeout)
	suite.Equal(5, options.PoolSize)
	suite.Equal(6, options.MinIdleConns)
	suite.Equal(7, options.MaxIdleConns)
	suite.Equal(8*time.Second, options.ConnMaxIdleTime)
	suite.Equal(9*time.Second, options.ConnMaxLifetime)
	suite.Equal(10, options.MaxRetries)
	suite.Equal(time.Millisecond, options.MinRetryBackoff)
	suite.Equal(2*time.Millisecond, options.MaxRetryBackoff)

	suite.Nil(redisOptions(config.Redis{}).TLSConfig, "REDIS_TLS=false")
}

// wiredApp wires the app as New does, on a database pool that never
// connects: nothing in the wiring may need the database.
func (suite *engineTestSuite) wiredApp(cfg *config.Config) *App {
	app := &App{Config: cfg, DB: suite.unreachableDB()}
	suite.captureLogs(app)
	suite.Require().NoError(app.wire())
	suite.T().Cleanup(app.Close)
	return app
}

// unreachableDB is a database pool that never connects: sql.Open only
// connects on the first query.
func (suite *engineTestSuite) unreachableDB() *database.Database {
	pool, err := sql.Open("pgx", "postgres://app@127.0.0.1:1/app?connect_timeout=1")
	suite.Require().NoError(err)
	return &database.Database{DBType: database.Postgres, Pool: pool}
}

func (suite *engineTestSuite) Test_GivenThePasswordHashSettings_WhenWire_ThenTheHasherUsesThem() {
	cfg := testConfig()
	cfg.PasswordHash = config.PasswordHash{Concurrency: 3, Wait: 250 * time.Millisecond}

	app := suite.wiredApp(cfg)

	hasher, ok := app.PasswordHasher.(*crypto.BcryptHasher)
	suite.Require().True(ok, "%T", app.PasswordHasher)
	suite.Equal(3, hasher.Concurrency())
	suite.Equal(250*time.Millisecond, hasher.Wait())
}

func (suite *engineTestSuite) Test_GivenTheEmailQueue_WhenShutdown_ThenItIsClosedBeforeTheConnections() {
	s := suite.servingApp()
	queue := s.app.emailQueue
	suite.Require().NotNil(queue)

	s.app.Shutdown(context.Background())

	suite.stopped(s.served)
	suite.Nil(s.app.emailQueue)
	messages := suite.logs.Messages()
	sent := slices.Index(messages, "emails sent cleanly")
	suite.GreaterOrEqual(sent, 0, "%v", messages)
	suite.Less(sent, slices.Index(messages, "database closed cleanly"), "%v", messages)

	suite.NoError(queue.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))
	suite.Equal(1, suite.logs.Count("email dropped: the mailer is closed"), "closed")
}

func (suite *engineTestSuite) Test_GivenAStuckEmail_WhenCloseEmails_ThenItLogsTheLoss() {
	app := suite.wiredApp(testConfig())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	release := make(chan struct{})
	defer close(release)
	app.emailQueue = mail.NewAsyncMailer(blockingMailer{release}, 1, 1, suite.log)
	suite.Require().NoError(app.emailQueue.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))

	app.closeEmails(ctx)

	record, ok := suite.logs.Find("sending the queued emails failed: those still queued are lost")
	suite.Require().True(ok)
	suite.Equal(slog.LevelError, record.Level)
	suite.Nil(app.emailQueue)
}

// blockingMailer sends nothing until release is closed.
type blockingMailer struct{ release chan struct{} }

func (b blockingMailer) SendActivationEmail(context.Context, string, string, string) error {
	<-b.release
	return nil
}

func (b blockingMailer) SendPasswordResetEmail(context.Context, string, string, string) error {
	<-b.release
	return nil
}

func (b blockingMailer) SendWelcomeEmail(context.Context, string, string) error {
	<-b.release
	return nil
}

func (suite *engineTestSuite) Test_GivenAnInvalidHttpSetting_WhenWire_ThenFails() {
	cfg := testConfig()
	cfg.HTTP.TrustedProxies = []string{"not-an-ip"}
	app := &App{Config: cfg, DB: suite.unreachableDB()}
	suite.captureLogs(app)
	defer app.Close()

	suite.Error(app.wire())
}

func (suite *engineTestSuite) Test_GivenTheDatabase_WhenWire_ThenTheEventsGoToTheOutbox() {
	app := suite.wiredApp(testConfig())

	suite.IsType(&gormrepo.OutboxRepository{}, app.Events)
	suite.Nil(app.Broker, "no RABBITMQ_URL")
	suite.Nil(app.Relay, "without a broker, the events wait in the outbox")
	suite.Nil(app.Consumers, "without a broker, no consumer runs")
}

// idleConsumer consumes until it is stopped, with no message.
type idleConsumer struct{}

func (idleConsumer) Consume(ctx context.Context, _ string, _ int, _ amqpx.Handle) error {
	<-ctx.Done()
	return nil
}

func (idleConsumer) Fail(context.Context, amqpx.Queue, amqp.Delivery, error) (amqpx.Outcome, error) {
	return 0, nil
}

// emptyInbox is an inbox with no record.
type emptyInbox struct{}

func (emptyInbox) MarkProcessed(context.Context, string, string) (bool, error) { return true, nil }

func (emptyInbox) DeleteProcessedBefore(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

func (suite *engineTestSuite) Test_GivenServingConsumers_WhenShutdown_ThenTheyStop() {
	app := suite.wiredApp(testConfig())
	app.Consumers = messaging.NewConsumers(idleConsumer{}, gormrepo.NewTransactor(nil), emptyInbox{},
		messaging.ConsumerSettings{Prefetch: 1, Timeout: time.Second, Retention: time.Hour}, app.Logger)
	app.Consumers.Handle(amqpx.Queue{Name: "shop.send-email"}, messaging.HandlerFunc(func(context.Context, amqp.Delivery) error { return nil }))
	served := make(chan error, 1)
	go func() { served <- app.Consumers.Serve() }()

	app.Shutdown(context.Background())

	select {
	case err := <-served:
		suite.NoError(err)
	case <-time.After(5 * time.Second):
		suite.Fail("the consumers did not stop on Shutdown")
	}
}

func (suite *engineTestSuite) Test_GivenTheConsumers_WhenRegisterConsumers_ThenEachQueueHasItsConsumer() {
	app := suite.wiredApp(testConfig())
	app.Consumers = messaging.NewConsumers(idleConsumer{}, gormrepo.NewTransactor(nil), emptyInbox{},
		messaging.ConsumerSettings{Prefetch: 1, Timeout: time.Second, Retention: time.Hour}, app.Logger)

	app.registerConsumers()

	suite.Equal([]string{messaging.SendWelcomeEmailQueue.Name}, app.Consumers.Queues())
}

func (suite *engineTestSuite) Test_GivenAnUnreachableBroker_WhenNew_ThenFails() {
	cfg := testConfig()
	cfg.RabbitMQ.URL = "amqp://guest:guest@127.0.0.1:1/"

	app, err := New(cfg)

	suite.ErrorContains(err, "amqpx: dial")
	suite.Nil(app)
}

// Every handler, middleware and use case gets its dependencies: a field left
// nil would only fail when its route is called.
func (suite *engineTestSuite) Test_GivenTheRepositories_WhenInitServices_ThenWiresEverything() {
	app := suite.wiredApp(testConfig())

	for name, group := range map[string]any{
		"Handlers":        app.Handlers,
		"Middlewares":     app.Middlewares,
		"AuthUsecases":    &app.AuthUsecases,
		"UserUsecases":    &app.UserUsecases,
		"AdminUsecases":   &app.AdminUsecases,
		"SessionUsecases": &app.SessionUsecases,
		"Crypto":          &app.Crypto,
		"TokenServices":   &app.TokenServices,
	} {
		suite.assertNoNilField(name, reflect.ValueOf(group).Elem())
	}
}

// The use cases publish their events to the outbox with messaging, and to
// domain.NoEvents without it.
func (suite *engineTestSuite) Test_GivenTheWiredApp_WhenEvents_ThenThePublisherOfTheUsecases() {
	app := suite.wiredApp(testConfig())

	suite.Require().NotNil(app.Events)
	suite.Equal(app.Events, app.events())
}

// assertNoNilField fails on a nil pointer or interface in the fields of v,
// and in the fields of the structs it points to, down to the app's own
// types.
func (suite *engineTestSuite) assertNoNilField(path string, v reflect.Value) {
	for i := range v.NumField() {
		field, name := v.Field(i), path+"."+v.Type().Field(i).Name
		switch field.Kind() {
		case reflect.Pointer, reflect.Interface:
			// the rate limit takes a nil limiter when RATE_LIMIT_ENABLED=false
			if field.IsNil() && name != "Middlewares.RateLimitMiddleware.limiter" {
				suite.Failf("not wired", "%s is nil", name)
				continue
			}
			if field.Kind() == reflect.Pointer && field.Elem().Kind() == reflect.Struct && suite.isAppType(field.Elem().Type()) {
				suite.assertNoNilField(name, field.Elem())
			}
		case reflect.Struct:
			if suite.isAppType(field.Type()) {
				suite.assertNoNilField(name, field)
			}
		}
	}
}

func (suite *engineTestSuite) isAppType(t reflect.Type) bool {
	return len(t.PkgPath()) >= len("github.com/tiagocosta/shipwave-example/") && t.PkgPath()[:len("github.com/tiagocosta/shipwave-example/")] == "github.com/tiagocosta/shipwave-example/"
}

func (suite *engineTestSuite) Test_GivenTheWiredApp_WhenARouteIsCalled_ThenTheMiddlewaresRun() {
	app := suite.wiredApp(testConfig())
	suite.Nil(app.GRPC, "no GRPC_SERVER_PORT")
	suite.Equal(http.StatusOK, suite.serve(app, http.MethodGet, "/livez").Code)
	suite.Equal(http.StatusUnauthorized, suite.serve(app, http.MethodGet, "/api/v1/users/me").Code,
		"the auth middleware refuses a request without token")
	suite.Equal(http.StatusUnauthorized, suite.serve(app, http.MethodGet, "/api/v1/admin/users").Code,
		"the admin routes are behind the auth middleware")
}

// refusingLimiter refuses every request, and records the keys and limits
// it was asked.
type refusingLimiter struct {
	mu     sync.Mutex
	keys   []string
	limits []ratelimit.Limit
}

func (l *refusingLimiter) Allow(_ context.Context, key string, limit ratelimit.Limit) (ratelimit.Result, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keys = append(l.keys, key)
	l.limits = append(l.limits, limit)
	return ratelimit.Result{RetryAfter: time.Minute}, nil
}

func (l *refusingLimiter) Reset(context.Context, string) error { return nil }

func (l *refusingLimiter) Ping(context.Context) error { return nil }

// failingLimiter fails each request with err, or allows it when err is nil.
type failingLimiter struct {
	err error
}

func (l *failingLimiter) Allow(context.Context, string, ratelimit.Limit) (ratelimit.Result, error) {
	return ratelimit.Result{Allowed: l.err == nil}, l.err
}

func (l *failingLimiter) Reset(context.Context, string) error { return l.err }

func (l *failingLimiter) Ping(context.Context) error { return l.err }

func (suite *engineTestSuite) Test_GivenTheRateLimitOn_WhenOpenConnections_ThenTheLimiterUsesRedis() {
	cfg := testConfig()
	cfg.Redis = config.Redis{Host: "127.0.0.1:1", Prefix: "test"}
	cfg.RateLimit = config.RateLimit{Enabled: true, AuthPerIP: config.DefaultRateLimitAuthPerIP}
	app := &App{Config: cfg}
	suite.captureLogs(app)

	suite.Require().NoError(app.openConnections(), "Redis down does not stop the app")

	suite.NotNil(app.Redis)
	suite.IsType(&ratelimit.Breaker{}, app.RateLimiter, "a breaker around Redis")
	suite.Nil(app.Cache, "no CACHE")
	suite.Equal(1, suite.logs.Count("initializing the rate limiter"))
	suite.Zero(suite.logs.Count(rateLimitOffWarning))

	app.Shutdown(context.Background())

	suite.Nil(app.Redis)
	suite.Nil(app.RateLimiter)
	suite.Equal(1, suite.logs.Count("redis closed cleanly"))
}

func (suite *engineTestSuite) Test_GivenTheCacheAndTheRateLimit_WhenOpenConnections_ThenTheyShareOneRedisClient() {
	cfg := testConfig()
	cfg.Cache = config.Cache{Type: config.CacheRedis}
	cfg.Redis = config.Redis{Host: "127.0.0.1:1"}
	cfg.RateLimit = config.RateLimit{Enabled: true, AuthPerIP: config.DefaultRateLimitAuthPerIP}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	suite.Require().NoError(app.openConnections())

	suite.Require().NoError(app.Redis.Close())

	suite.ErrorIs(app.Cache.Ping(context.Background()), redis.ErrClosed, "the cache is on app.Redis")
	_, err := app.RateLimiter.Allow(context.Background(), "auth:192.0.2.1", cfg.RateLimit.AuthPerIP)
	suite.ErrorIs(err, redis.ErrClosed, "the rate limiter is on app.Redis")
	app.Redis = nil
}

func (suite *engineTestSuite) Test_GivenTheRateLimitOff_WhenOpenConnections_ThenWarnsOutOfDebugMode() {
	for _, debug := range []bool{false, true} {
		suite.logs.Reset()
		cfg := testConfig()
		cfg.DebugMode = debug
		app := &App{Config: cfg}
		suite.captureLogs(app)

		suite.Require().NoError(app.openConnections())

		suite.Nil(app.RateLimiter)
		suite.Nil(app.Redis, "neither the cache nor the rate limit needs it")
		warning, warned := suite.logs.Find(rateLimitOffWarning)
		suite.Equal(!debug, warned, "debug mode: %v", debug)
		if warned {
			suite.Equal(slog.LevelWarn, warning.Level)
		}
	}
}

func (suite *engineTestSuite) Test_GivenTheWiredApp_WhenAClientIsPastItsLimit_ThenOnlyThePublicRoutesRefuseIt() {
	cfg := testConfig()
	cfg.RateLimit = config.RateLimit{Enabled: true, AuthPerIP: ratelimit.Limit{Requests: 3, Period: time.Hour}}
	limiter := &refusingLimiter{}
	app := &App{Config: cfg, DB: suite.unreachableDB(), RateLimiter: limiter}
	suite.captureLogs(app)
	suite.Require().NoError(app.wire())
	defer app.Close()

	rec := suite.serve(app, http.MethodPost, "/api/v1/auth/login")
	suite.Equal(http.StatusTooManyRequests, rec.Code)
	suite.Equal("60", rec.Header().Get("Retry-After"))
	suite.Equal([]ratelimit.Limit{cfg.RateLimit.AuthPerIP}, limiter.limits, "the limit of RATE_LIMIT_AUTH_PER_IP")
	suite.Equal([]string{"auth:192.0.2.1"}, limiter.keys, "counted by the client IP")
	suite.Equal(http.StatusOK, suite.serve(app, http.MethodGet, "/livez").Code, "the probes are not limited")
	suite.Equal(http.StatusServiceUnavailable, suite.serve(app, http.MethodGet, "/readyz").Code,
		"the probes are not limited: the readiness answers, for the database is unreachable")
	suite.Equal(http.StatusUnauthorized, suite.serve(app, http.MethodGet, "/api/v1/users/me").Code,
		"the protected routes are not limited by IP")
}

func (suite *engineTestSuite) Test_GivenRedisDown_WhenAPublicRouteIsCalled_ThenTheRequestGoesOn() {
	cfg := testConfig()
	cfg.Redis = config.Redis{Host: "127.0.0.1:1", MaxRetries: -1}
	cfg.RateLimit = config.RateLimit{Enabled: true, AuthPerIP: config.DefaultRateLimitAuthPerIP}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	suite.Require().NoError(app.openConnections())
	app.DB = suite.unreachableDB()
	suite.Require().NoError(app.wire())
	defer app.Close()

	rec := suite.serve(app, http.MethodPost, "/api/v1/auth/login")

	suite.Equal(http.StatusBadRequest, rec.Code, "the login handler answers the empty body")
	failed, ok := suite.logs.Find("rate limiter failed")
	suite.Require().True(ok)
	suite.Equal("auth", failed.Attrs["limit"])
	ready := suite.serve(app, http.MethodGet, "/readyz")
	suite.JSONEq(`{"data":{"status":"not_ready","checks":{"database":"down","cache":"disabled","rate_limit":"degraded","messaging":"disabled"}}}`, ready.Body.String(),
		"without the cache, Redis is still needed by the rate limit, and the readiness tells it is down")
}

// With Redis down, the circuit of the limiter opens after its failures: the
// next requests go on at once, without asking Redis or logging each one.
func (suite *engineTestSuite) Test_GivenRedisDown_WhenTheFailuresOpenTheCircuit_ThenTheRequestsGoOnWithoutWaiting() {
	cfg := testConfig()
	// a dial that waits for its timeout, as to a host that does not answer
	cfg.Redis = config.Redis{Host: "10.255.255.1:6379", MaxRetries: -1, DialTimeout: 200 * time.Millisecond}
	cfg.RateLimit = config.RateLimit{Enabled: true, AuthPerIP: config.DefaultRateLimitAuthPerIP,
		BreakerFailures: 2, BreakerCooldown: time.Minute}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	suite.Require().NoError(app.openConnections())
	app.DB = suite.unreachableDB()
	suite.Require().NoError(app.wire())
	defer app.Close()

	for range 2 {
		suite.serve(app, http.MethodPost, "/api/v1/auth/login")
	}
	start := time.Now()
	for range 5 {
		suite.Equal(http.StatusBadRequest, suite.serve(app, http.MethodPost, "/api/v1/auth/login").Code)
	}

	suite.Less(time.Since(start), 200*time.Millisecond, "five requests, none waiting for the dial")
	suite.Equal(2, suite.logs.Count("rate limiter failed"), "only the failures before the circuit opened")
	opened, ok := suite.logs.Find("rate limiter circuit opened: Redis failed, the requests go on without the limit")
	suite.Require().True(ok)
	suite.Equal(slog.LevelWarn, opened.Level)
	suite.Equal(time.Minute, opened.Attrs["retry_in"])
	ready := suite.serve(app, http.MethodGet, "/readyz")
	suite.Contains(ready.Body.String(), `"rate_limit":"degraded"`, "the readiness still asks Redis")
}

func (suite *engineTestSuite) Test_GivenRedisBack_WhenTheCircuitCloses_ThenItIsLogged() {
	app := &App{Config: testConfig()}
	suite.captureLogs(app)
	app.Config.RateLimit.BreakerFailures = 1
	app.Config.RateLimit.BreakerCooldown = time.Millisecond
	limiter := &failingLimiter{err: errors.New("redis: connection refused")}
	breaker := app.rateLimitBreaker(limiter)

	_, _ = breaker.Allow(context.Background(), "auth:192.0.2.1", config.DefaultRateLimitAuthPerIP)
	limiter.err = nil
	time.Sleep(2 * time.Millisecond)
	_, err := breaker.Allow(context.Background(), "auth:192.0.2.1", config.DefaultRateLimitAuthPerIP)

	suite.Require().NoError(err)
	suite.Equal(1, suite.logs.Count("rate limiter circuit closed: Redis is back"))
}

func (suite *engineTestSuite) Test_GivenTheRateLimitOff_WhenTheReadinessIsCalled_ThenItIsDisabled() {
	app := suite.wiredApp(testConfig())

	ready := suite.serve(app, http.MethodGet, "/readyz")

	suite.Contains(ready.Body.String(), `"rate_limit":"disabled"`)
}

// The limits by account fail open too, and log to the app's logger.
func (suite *engineTestSuite) Test_GivenRedisDown_WhenALoginAndAResetAreAsked_ThenTheAttemptLimitersLogTheFailure() {
	cfg := testConfig()
	cfg.Redis = config.Redis{Host: "127.0.0.1:1", MaxRetries: -1}
	cfg.RateLimit = config.RateLimit{Enabled: true, AuthPerIP: config.DefaultRateLimitAuthPerIP,
		LoginPerAccount: config.DefaultRateLimitLoginPerAccount, EmailsPerAddress: config.DefaultRateLimitEmailsPerAddress,
		// the circuit stays closed: each failure is logged
		BreakerFailures: 10, BreakerCooldown: time.Minute}
	app := &App{Config: cfg}
	suite.captureLogs(app)
	suite.Require().NoError(app.openConnections())
	app.DB = suite.unreachableDB()
	suite.Require().NoError(app.wire())
	defer app.Close()

	for _, path := range []string{"/api/v1/auth/login", "/api/v1/auth/forgot-password"} {
		req := httptest.NewRequest(http.MethodPost, path,
			strings.NewReader(`{"email":"john@example.com","password":"secret"}`))
		req.Header.Set("Content-Type", "application/json")
		app.HTTP.Server.Handler.ServeHTTP(httptest.NewRecorder(), req)
	}

	var limits []any
	for _, record := range suite.logs.Records() {
		if record.Message == "attempt limiter failed" {
			limits = append(limits, record.Attrs["limit"])
		}
	}
	suite.Equal([]any{"login", "emails"}, limits)
}

func (suite *engineTestSuite) Test_GivenNoDatabase_WhenNewCommands_ThenFails() {
	cfg := testConfig()
	cfg.Database.Type = ""

	cmds, closeDB, err := NewCommands(cfg)

	suite.ErrorIs(err, ErrCommandsNeedADatabase)
	suite.Nil(cmds)
	suite.Nil(closeDB)
}

func (suite *engineTestSuite) Test_GivenAnUnreachableDatabase_WhenNewCommands_ThenFails() {
	cfg := testConfig()
	cfg.Database = config.Database{Settings: database.Settings{Type: database.Postgres, Host: "127.0.0.1", Port: "1", User: "app", Name: "app"}}

	cmds, closeDB, err := NewCommands(cfg)

	suite.Error(err)
	suite.Nil(cmds)
	suite.Nil(closeDB)
}

// The commands run on the repositories of the database: on one that never
// connects, a command fails with the error of the database, not of usage.
func (suite *engineTestSuite) Test_GivenTheCommands_WhenRun_ThenTheyUseTheDatabase() {
	app := &App{Config: testConfig(), DB: suite.unreachableDB()}
	suite.captureLogs(app)
	defer app.Close()
	var out bytes.Buffer

	err := app.commands().Run(context.Background(), []string{"roles", "list", "john@example.com"}, &out)

	suite.Error(err)
	suite.NotErrorIs(err, commands.ErrUsage)
	suite.NotErrorIs(err, domain.ErrUserNotFound)
	suite.Empty(out.String())
}

// accountLimiter lets every client IP through and refuses every account and
// email address, recording the keys and limits it was asked.
type accountLimiter struct {
	refusingLimiter
}

func (l *accountLimiter) Allow(ctx context.Context, key string, limit ratelimit.Limit) (ratelimit.Result, error) {
	if strings.HasPrefix(key, "auth:") {
		return ratelimit.Result{Allowed: true}, nil
	}
	return l.refusingLimiter.Allow(ctx, key, limit)
}

func (suite *engineTestSuite) Test_GivenTheWiredApp_WhenAnAccountIsPastItsLimit_ThenTheLoginAndTheEmailsRefuseIt() {
	cfg := testConfig()
	cfg.RateLimit = config.RateLimit{
		Enabled:          true,
		AuthPerIP:        config.DefaultRateLimitAuthPerIP,
		LoginPerAccount:  ratelimit.Limit{Requests: 5, Period: 15 * time.Minute},
		EmailsPerAddress: ratelimit.Limit{Requests: 3, Period: time.Hour},
	}
	limiter := &accountLimiter{}
	app := &App{Config: cfg, DB: suite.unreachableDB(), RateLimiter: limiter}
	suite.captureLogs(app)
	suite.Require().NoError(app.wire())
	defer app.Close()

	cases := []struct {
		path   string
		body   string
		prefix string
		limit  ratelimit.Limit
	}{
		{"/api/v1/auth/login", `{"email":"test@test.com","password":"Pass123#"}`, "login:", cfg.RateLimit.LoginPerAccount},
		{"/api/v1/auth/forgot-password", `{"email":"test@test.com"}`, "emails:", cfg.RateLimit.EmailsPerAddress},
		{"/api/v1/users/resend-activation", `{"email":"test@test.com"}`, "emails:", cfg.RateLimit.EmailsPerAddress},
	}
	for i, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		app.HTTP.Server.Handler.ServeHTTP(rec, req)

		suite.Equal(http.StatusTooManyRequests, rec.Code, "%s: refused before the database: %s", tc.path, rec.Body.String())
		suite.Contains(rec.Body.String(), "TOO_MANY_ATTEMPTS", tc.path)
		suite.Equal("60", rec.Header().Get("Retry-After"), tc.path)
		suite.Require().Len(limiter.keys, i+1, tc.path)
		suite.True(strings.HasPrefix(limiter.keys[i], tc.prefix), "%s: counted under %s, got %s", tc.path, tc.prefix, limiter.keys[i])
		suite.NotContains(limiter.keys[i], "test@test.com", "%s: the email is hashed in the key", tc.path)
		suite.Equal(tc.limit, limiter.limits[i], tc.path)
	}
}

// guardedServiceDesc is a gRPC service written by hand, as protoc would
// generate it: Check answers an empty message.
var guardedServiceDesc = grpc.ServiceDesc{
	ServiceName: "test.Guarded",
	HandlerType: (*any)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Check",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(emptypb.Empty)
			if err := dec(in); err != nil {
				return nil, err
			}
			info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/test.Guarded/Check"}
			return interceptor(ctx, in, info, func(context.Context, any) (any, error) { return new(emptypb.Empty), nil })
		},
	}},
}

// The gRPC server authenticates the protected calls with the app's
// authenticator: here the token reaches the database, which never connects.
func (suite *engineTestSuite) Test_GivenAProtectedGrpcService_WhenCalled_ThenTheAppAuthenticates() {
	addr, port := suite.freeAddr()
	cfg := testConfig()
	cfg.GRPC.Port = port
	app := suite.wiredApp(cfg)
	app.GRPC.Server.RegisterService(&guardedServiceDesc, struct{}{})
	app.GRPC.Auth.Service(guardedServiceDesc.ServiceName, grpcauth.Required)
	served := make(chan error, 1)
	go func() { served <- app.GRPC.Serve() }()
	defer func() {
		app.GRPC.Shutdown(context.Background())
		suite.stopped(served)
	}()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	suite.Require().NoError(err)
	defer conn.Close()
	call := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return conn.Invoke(ctx, "/test.Guarded/Check", new(emptypb.Empty), new(emptypb.Empty), grpc.WaitForReady(true))
	}

	err = call(context.Background())
	suite.Equal(codes.Unauthenticated, status.Code(err), "no token")

	// the database of the test is down: the token cannot be checked, and the
	// client may retry
	err = call(metadata.AppendToOutgoingContext(context.Background(), grpcauth.MetadataKey, "Bearer access-token"))
	suite.Equal(codes.Unavailable, status.Code(err))
	suite.Equal("the service is temporarily unavailable, try again shortly", status.Convert(err).Message())
}

func (suite *engineTestSuite) Test_GivenTheRefreshCookie_WhenInitServices_ThenItGoesOnlyToTheAuthRoutes() {
	cfg := testConfig()
	cfg.RefreshCookie.Name = "refresh"

	app := suite.wiredApp(cfg)

	// the auth routes set and clear it, and DELETE /users/me clears it
	for name, handler := range map[string]any{"Auth": app.Handlers.Auth, "Account": app.Handlers.Account} {
		cookie := reflect.ValueOf(handler).Elem().FieldByName("refreshCookie")
		suite.Require().True(cookie.IsValid(), "%s keeps the cookie in refreshCookie", name)
		suite.Equal("refresh", cookie.FieldByName("Name").String(), name)
		suite.Equal(routes.AuthBasePath, cookie.FieldByName("Path").String(), name)
	}
	suite.Empty(cfg.RefreshCookie.Path, "the configuration is not changed")
}

func (suite *engineTestSuite) Test_GivenDebugMode_WhenInitMailer_ThenTheEmailsGoToTheLog() {
	cfg := testConfig()
	cfg.DebugMode = true

	app := suite.wiredApp(cfg)

	suite.IsType(&mail.ConsoleMailer{}, app.emails)
	suite.Nil(app.emailQueue, "nothing to close")
}

func (suite *engineTestSuite) Test_GivenNoDebugMode_WhenInitMailer_ThenTheEmailsGoThroughSmtpInTheBackground() {
	cfg := testConfig()
	cfg.DebugMode = false
	app := &App{Config: cfg, Logger: suite.log, Mailer: mailer.NewSMTPMailer("", "", "localhost", "Shop", "me@shop.com", 1025)}

	app.initMailer()
	defer app.closeEmails(context.Background())

	queue, ok := app.emails.(*mail.AsyncMailer)
	suite.Require().True(ok, "%T", app.emails)
	suite.Same(app.emailQueue, queue)
}

// cleanupRepo records the batches of the token cleanup.
type cleanupRepo struct {
	domain.TokenRepository
	limits chan int
}

func (r cleanupRepo) DeleteExpiredBefore(_ context.Context, _ time.Time, limit int) (int64, error) {
	r.limits <- limit
	return 0, nil
}

func (suite *engineTestSuite) Test_GivenTheTokenSettings_WhenInitCleanupWorker_ThenItDeletesBatchesOfTheirSize() {
	cfg := testConfig()
	cfg.Token.CleanupBatchSize = 7
	repo := cleanupRepo{limits: make(chan int, 1)}
	app := &App{Config: cfg, Logger: suite.log}
	app.GormTokenRepo = repo

	app.initCleanupWorker()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go app.TokenCleanup.Start(ctx)

	select {
	case limit := <-repo.limits:
		suite.Equal(7, limit)
	case <-time.After(time.Second):
		suite.FailNow("no cleanup at the start")
	}
}
