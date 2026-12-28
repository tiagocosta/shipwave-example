// Package engine builds the app: it opens the connections set in .env and
// wires the repositories, use cases, handlers and servers.
package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/framework/commands"
	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave-example/internal/framework/crypto"
	gormdb "github.com/tiagocosta/shipwave-example/internal/framework/database"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/interceptors"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/servers"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/usersv1"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/handlers"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/middlewares"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/routes"
	"github.com/tiagocosta/shipwave-example/internal/framework/mail"
	"github.com/tiagocosta/shipwave-example/internal/framework/messaging"
	"github.com/tiagocosta/shipwave-example/internal/framework/messaging/consumers"
	gormrepo "github.com/tiagocosta/shipwave-example/internal/framework/repository/gorm"
	"github.com/tiagocosta/shipwave-example/internal/framework/server"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/cache"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/grpcauth"
	"github.com/tiagocosta/shipwave/pkg/grpcx"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/mailer"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
	"google.golang.org/grpc"
)

type AuthUsecases struct {
	LoginUsecase               *usecase.LoginUsecase
	LogoutUsecase              *usecase.LogoutUsecase
	RefreshTokenUsecase        *usecase.RefreshTokenUsecase
	ValidateAccessTokenUsecase *usecase.ValidateAccessTokenUsecase
	ResetPasswordUsecase       *usecase.ResetPasswordUsecase
	ForgotPasswordUsecase      *usecase.ForgotPasswordUsecase
}

type UserUsecases struct {
	ChangePasswordUsecase       *usecase.ChangePasswordUsecase
	ActivateUserUsecase         *usecase.ActivateUserUsecase
	ResendActivationUserUsecase *usecase.ResendActivationUserUsecase
	CreateUserUsecase           *usecase.CreateUserUsecase
	// GetUserByEmail, GetUserByID and ListUser read any user and check no
	// permission: no route exposes them. The admin routes use the
	// AdminUsecases, which let only the admins in.
	GetUserByEmailUsecase *usecase.GetUserByEmailUsecase
	GetUserByIDUsecase    *usecase.GetUserByIDUsecase
	ListUserUsecase       *usecase.ListUserUsecase
	UpdateUserUsecase     *usecase.UpdateUserUsecase
	DeleteAccountUsecase  *usecase.DeleteAccountUsecase
	// SendWelcomeEmail is run by its consumer (registerConsumers).
	SendWelcomeEmailUsecase *usecase.SendWelcomeEmailUsecase
}

// AdminUsecases manage any user; each one refuses whoever is not an admin
// (domain.RequireAdmin).
type AdminUsecases struct {
	AdminListUsersUsecase   *usecase.AdminListUsersUsecase
	AdminGetUserUsecase     *usecase.AdminGetUserUsecase
	AdminSetRolesUsecase    *usecase.AdminSetRolesUsecase
	AdminBlockUserUsecase   *usecase.AdminBlockUserUsecase
	AdminUnblockUserUsecase *usecase.AdminUnblockUserUsecase
	AdminDeleteUserUsecase  *usecase.AdminDeleteUserUsecase
	AdminListActionsUsecase *usecase.AdminListActionsUsecase
}

type SessionUsecases struct {
	ListSessionUsecase         *usecase.ListSessionsUsecase
	RevokeSessionByIDUsecase   *usecase.RevokeSessionByIDUsecase
	RevokeOtherSessionsUsecase *usecase.RevokeOtherSessionsUsecase
}

type Crypto struct {
	PasswordHasher domain.PasswordHasher
	TokenGenerator domain.TokenGenerator
}

type GormRepositories struct {
	// Transactor runs use cases atomically over the GORM repositories.
	Transactor    domain.Transactor
	GormUserRepo  domain.UserRepository
	GormTokenRepo domain.TokenRepository
	// GormAdminActionRepo stores the audit trail of the admins.
	GormAdminActionRepo domain.AdminActionRepository
}

type SqlRepositories struct {
}

type TokenServices struct {
	TokenManager domain.TokenManager
	TokenCleanup *auth.TokenCleanupWorker
}

// Clients are the clients of the gRPC services the app calls, created by
// initGrpcClients. Add a field for each one, with the type protoc generated
// for it:
//
//	Billing billingpb.BillingServiceClient
type Clients struct {
}

type App struct {
	Config *config.Config
	// Logger is the app's logger, at LOG_LEVEL and in LOG_FORMAT, on the
	// standard output: cmd/main.go makes it slog's default, which the use
	// cases log with (slog.InfoContext...).
	Logger *slog.Logger

	// DB is the database connection pool; nil when DATABASE_TYPE is empty.
	DB *database.Database
	// Redis is the Redis client, shared by the Cache and the RateLimiter; nil
	// when none of them is on.
	Redis *redis.Client
	// Cache is the Redis cache; nil when CACHE is empty.
	Cache *cache.RedisCache
	// RateLimiter counts the requests the rate limit middleware limits; nil
	// when RATE_LIMIT_ENABLED=false.
	RateLimiter ratelimit.Limiter
	// Mailer sends emails through SMTP; nil when SMTP_HOST is empty.
	Mailer *mailer.SMTPMailer
	// Broker is the RabbitMQ connection, which reconnects on its own; nil
	// when RABBITMQ_URL is empty.
	Broker *amqpx.Conn
	// Events publishes the domain events: give it to the use cases. Inside
	// a use case's transaction, an event is stored in the outbox with the
	// use case's writes, and the Relay publishes it.
	Events domain.EventPublisher
	// Relay publishes the events of the outbox to the Broker; nil when the
	// Broker is nil, so the events wait in the outbox.
	Relay *messaging.Relay
	// Consumers runs the handlers of the app's queues (registerConsumers);
	// nil when the Broker is nil.
	Consumers *messaging.Consumers

	// HTTP is the HTTP server, serving the routes.
	HTTP *server.HTTP
	// GRPC is the gRPC server; nil when GRPC_SERVER_PORT is empty.
	GRPC *server.GRPC
	// Clients are the clients of the gRPC services the app calls
	// (GRPC_CLIENT_SERVICES).
	Clients Clients
	// grpcConns are the connections of the Clients, closed by Close.
	grpcConns []*grpc.ClientConn

	Handlers    *routes.Handlers
	Middlewares *routes.Middlewares

	GormRepositories
	SqlRepositories
	Crypto
	TokenServices
	// emails sends the activation and password reset emails.
	emails domain.Mailer
	// emailQueue sends them in the background; nil in debug mode.
	emailQueue *mail.AsyncMailer
	AuthUsecases
	UserUsecases
	AdminUsecases
	SessionUsecases
}

// NewApp reads the configuration from the .env file in the working directory,
// when there is one, and from the environment, and builds the app of that
// version of the build with it (see New).
func NewApp(version string) (*App, error) {
	cfg, err := config.Load(".env")
	if err != nil {
		return nil, err
	}
	cfg.Version = version
	return New(cfg)
}

// ErrCommandsNeedADatabase: the commands of the app run on its database.
var ErrCommandsNeedADatabase = errors.New("the commands need a database: set DATABASE_TYPE in .env")

// NewCommands builds the commands of the app, which cmd/main.go runs when it
// is given arguments, on the database of cfg alone: no server, cache, rate
// limit or broker. closeDB closes the database: call it when done.
func NewCommands(cfg *config.Config) (cmds *commands.Commands, closeDB func(), err error) {
	if cfg.Database.Type == "" {
		return nil, nil, ErrCommandsNeedADatabase
	}
	db, err := database.OpenDB(cfg.Database.Settings, cfg.Database.QueryType)
	if err != nil {
		return nil, nil, err
	}
	app := &App{
		Config: cfg,
		DB:     db,
		// the output of a command is its own: only the errors are logged
		Logger: logx.New(os.Stderr, slog.LevelError, cfg.Log.Format),
	}
	return app.commands(), app.Close, nil
}

// commands builds the commands on the repositories of the database.
func (app *App) commands() *commands.Commands {
	app.initGormRepos()
	return commands.New(
		usecase.NewGrantRoleUsecase(app.GormUserRepo),
		usecase.NewRevokeRoleUsecase(app.GormUserRepo),
		usecase.NewGetUserByEmailUsecase(app.GormUserRepo),
	)
}

// New builds the app: it opens the connections cfg sets, wires the app and
// creates its servers, ready to Serve. On an error it closes what it opened.
func New(cfg *config.Config) (*App, error) {
	app := &App{
		Config: cfg,
		Logger: logx.New(os.Stdout, cfg.Log.Level, cfg.Log.Format),
	}
	app.Logger.Info("starting", slog.String("version", cfg.Version))
	if err := app.build(); err != nil {
		app.Close()
		return nil, err
	}
	return app, nil
}

func (app *App) build() error {
	if err := app.openConnections(); err != nil {
		return err
	}
	return app.wire()
}

// wire builds the app on its open connections: the repositories, the use
// cases, the handlers and the servers.
func (app *App) wire() error {
	app.initGormRepos()
	app.initSqlRepos()
	if err := app.initMessaging(); err != nil {
		return err
	}
	app.initServices()
	if app.Consumers != nil {
		app.registerConsumers()
	}

	if err := app.initGrpcServer(); err != nil {
		return err
	}

	httpServer, err := server.NewHTTP(app.Config.HTTP, app.Config.DebugMode,
		routes.NewRouter(app.Handlers, app.Middlewares), app.Logger)
	if err != nil {
		return err
	}
	app.HTTP = httpServer
	return nil
}

// openConnections connects to the database, the cache, the mail server and
// the gRPC services set in .env.
func (app *App) openConnections() error {
	cfg := app.Config

	if cfg.Database.Type != "" {
		app.Logger.Info("connecting to the database", slog.String("type", cfg.Database.Type))
		db, err := database.OpenDB(cfg.Database.Settings, cfg.Database.QueryType)
		if err != nil {
			return err
		}
		app.DB = db
	}

	if cfg.RabbitMQ.URL != "" {
		app.Logger.Info("connecting to rabbitmq")
		broker, err := amqpx.Dial(cfg.RabbitMQ.URL,
			amqpx.WithName(cfg.AppName),
			amqpx.WithLog(app.Logger),
			// declared again on each reconnection
			amqpx.WithSetup(messaging.Topology(cfg.RabbitMQ.QueueType)))
		if err != nil {
			return err
		}
		app.Broker = broker
	}

	if cfg.Cache.Type == config.CacheRedis || cfg.RateLimit.Enabled {
		// it connects on the first command: Redis down does not stop the app
		app.Redis = redis.NewClient(redisOptions(cfg.Redis))
	}

	if cfg.Cache.Type == config.CacheRedis {
		app.Logger.Info("initializing the redis cache")
		app.Cache = cache.NewRedisCache(app.Redis, cfg.Redis.Prefix,
			cache.WithDefaultLoaderTimeout(cfg.Cache.LoaderTimeout))
	}

	if cfg.RateLimit.Enabled {
		app.Logger.Info("initializing the rate limiter")
		app.RateLimiter = app.rateLimitBreaker(ratelimit.NewRedis(app.Redis, cfg.Redis.Prefix))
	} else if !cfg.DebugMode {
		app.Logger.Warn(rateLimitOffWarning)
	}

	if cfg.Smtp.Host != "" {
		app.Logger.Info("initializing the mailer")
		// no username sends without authenticating, as to a relay
		app.Mailer = mailer.NewSMTPMailer(cfg.Smtp.Username, cfg.Smtp.Password, cfg.Smtp.Host,
			cfg.Smtp.FromName, cfg.Smtp.FromEmail, cfg.Smtp.Port, mailer.WithTimeout(cfg.Smtp.Timeout))
	}

	return app.initGrpcClients()
}

// initMessaging wires the outbox: the use cases publish through app.Events,
// and the Relay publishes what they published to the Broker. With the
// Broker, it also creates the Consumers, which keep in the inbox the messages
// they processed.
func (app *App) initMessaging() error {
	if app.DB == nil {
		return errors.New("the messaging needs the database, where the outbox is: set DATABASE_TYPE")
	}
	db := gormdb.NewGormDB(app.DB.DBType, app.DB.Pool)
	outbox := gormrepo.NewOutboxRepository(db, messaging.Encode)
	app.Events = outbox

	if app.Broker != nil {
		cfg := app.Config.RabbitMQ
		app.Relay = messaging.NewRelay(gormrepo.NewTransactor(db), outbox, app.Broker, messaging.RelaySettings{
			Exchange:  messaging.EventsExchange,
			Interval:  cfg.RelayInterval,
			BatchSize: cfg.RelayBatchSize,
			Retention: cfg.OutboxRetention,
		}, app.Logger)
		app.Consumers = messaging.NewConsumers(app.Broker, gormrepo.NewTransactor(db), gormrepo.NewInboxRepository(db), messaging.ConsumerSettings{
			Prefetch:  cfg.ConsumerPrefetch,
			Timeout:   cfg.ConsumerTimeout,
			Retention: cfg.InboxRetention,
		}, app.Logger)
	}
	return nil
}

// registerConsumers makes a handler the consumer of each of the app's
// queues, as registerGrpcServices does with the gRPC services. Declare the
// queue in messaging/topology.go (queues), so it exists with its retry and
// dead letter queues, and give the handler the use case it calls:
//
//	app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail(app.SendWelcomeEmailUsecase))
//
// Each handler runs once per message: the inbox ignores the redeliveries.
func (app *App) registerConsumers() {
	app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail(app.SendWelcomeEmailUsecase))
}

// rateLimitOffWarning is logged at startup when the rate limit is off, out of
// debug mode.
const rateLimitOffWarning = "rate limiting is off (RATE_LIMIT_ENABLED=false): nothing limits the attempts at a password, an e-mail or a token on the public routes"

func redisOptions(cfg config.Redis) *redis.Options {
	options := &redis.Options{
		Addr:            cfg.Host,
		Username:        cfg.Username,
		Password:        cfg.Password,
		DialTimeout:     cfg.DialTimeout,
		ReadTimeout:     cfg.ReadTimeout,
		WriteTimeout:    cfg.WriteTimeout,
		PoolTimeout:     cfg.PoolTimeout,
		PoolSize:        cfg.PoolSize,
		MinIdleConns:    cfg.MinIdleConns,
		MaxIdleConns:    cfg.MaxIdleConns,
		ConnMaxIdleTime: cfg.ConnMaxIdleTime,
		ConnMaxLifetime: cfg.ConnMaxLifetime,
		MaxRetries:      cfg.MaxRetries,
		MinRetryBackoff: cfg.MinRetryBackoff,
		MaxRetryBackoff: cfg.MaxRetryBackoff,
	}
	if cfg.TLS {
		options.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return options
}

// initServices wires what runs on the connections: the use cases, the
// middlewares and the handlers.
func (app *App) initServices() {
	app.initCryptos()
	app.initMailer()
	app.initCleanupWorker()
	app.initTokenManager()
	app.initUsecases()
	app.initMiddlewares()
	app.initHandlers()
}

func (app *App) initCryptos() {
	// cost 12: ~0.2s of CPU a hash, as many at once as PASSWORD_HASH_CONCURRENCY
	app.PasswordHasher = crypto.NewBcryptHasher(12, app.Config.PasswordHash.Concurrency, app.Config.PasswordHash.Wait)
	app.TokenGenerator = crypto.NewOpaqueTokenGenerator(32)
}

// emailWorkers is how many emails are sent at once: each waits on the mail
// server, up to SMTP_TIMEOUT.
const emailWorkers = 4

// initMailer prints the emails to the log in debug mode, and sends them
// through SMTP otherwise, in the background: the requests do not wait on the
// mail server (see mail.AsyncMailer).
func (app *App) initMailer() {
	if app.Config.DebugMode {
		app.emails = mail.NewConsoleMailer(app.Logger, app.Config.Smtp.FrontendURL)
		return
	}
	smtp := mail.NewSMTPMailer(app.Mailer, app.Config.Smtp.FrontendURL,
		app.Config.Token.ActivationTTL, app.Config.Token.ForgotPasswordTTL)
	app.emailQueue = mail.NewAsyncMailer(smtp, emailWorkers, app.Config.Smtp.QueueSize, app.Logger)
	app.emails = app.emailQueue
}

// closeEmails sends the emails still in the queue, until ctx ends, with the
// servers stopped: no request queues more.
func (app *App) closeEmails(ctx context.Context) {
	if app.emailQueue == nil {
		return
	}
	if err := app.emailQueue.Close(ctx); err != nil {
		app.Logger.Error("sending the queued emails failed: those still queued are lost", slog.Any("error", err))
	} else {
		app.Logger.Info("emails sent cleanly")
	}
	app.emailQueue = nil
}

func (app *App) initGormRepos() {
	db := gormdb.NewGormDB(app.DB.DBType, app.DB.Pool)
	app.Transactor = gormrepo.NewTransactor(db)
	app.GormUserRepo = gormrepo.NewUserRepository(db)
	app.GormTokenRepo = gormrepo.NewTokenRepository(db)
	app.GormAdminActionRepo = gormrepo.NewAdminActionRepository(db)
}

func (app *App) initSqlRepos() {
	// sqlDB := app.DB.Pool
}

func (app *App) initCleanupWorker() {
	app.TokenCleanup = auth.NewTokenCleanupWorker(
		app.GormTokenRepo,
		app.Config.Token.CleanupInterval,
		app.Config.Token.CleanupRetention,
		app.Config.Token.CleanupTimeout,
		app.Config.Token.CleanupBatchSize,
		app.Logger,
	)
}

func (app *App) initTokenManager() {
	app.TokenManager = auth.NewOpaqueTokenManager(
		app.Transactor,
		app.GormTokenRepo,
		app.TokenGenerator,
		app.Config.Token.RefreshTTL,
		app.Config.Token.AccessTTL,
	)
}

func (app *App) initUsecases() {
	token := app.Config.Token
	limits := app.Config.RateLimit
	loginAttempts := auth.NewAttemptLimiter(app.RateLimiter, "login", limits.LoginPerAccount, app.Logger)
	emailAttempts := auth.NewAttemptLimiter(app.RateLimiter, "emails", limits.EmailsPerAddress, app.Logger)
	events := app.events()

	app.LoginUsecase = usecase.NewLoginUsecase(app.GormUserRepo, app.PasswordHasher, app.TokenManager, loginAttempts)
	app.LogoutUsecase = usecase.NewLogoutUsecase(app.TokenManager)
	app.RefreshTokenUsecase = usecase.NewRefreshTokenUsecase(app.GormUserRepo, app.TokenManager)
	app.ValidateAccessTokenUsecase = usecase.NewValidateAccessTokenUsecase(app.GormUserRepo, app.TokenManager)
	app.ResetPasswordUsecase = usecase.NewResetPasswordUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.PasswordHasher, app.TokenGenerator)
	app.ForgotPasswordUsecase = usecase.NewForgotPasswordUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.TokenGenerator, token.ForgotPasswordTTL, app.emails, emailAttempts)

	app.ChangePasswordUsecase = usecase.NewChangePasswordUsecase(app.Transactor, app.GormUserRepo, app.PasswordHasher, app.TokenManager)
	app.ActivateUserUsecase = usecase.NewActivateUserUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.TokenGenerator, app.Events)
	app.SendWelcomeEmailUsecase = usecase.NewSendWelcomeEmailUsecase(app.GormUserRepo, app.emails)
	app.ResendActivationUserUsecase = usecase.NewResendActivationUserUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.TokenGenerator, token.ActivationTTL, app.emails, emailAttempts)
	app.CreateUserUsecase = usecase.NewCreateUserUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.PasswordHasher, app.TokenGenerator, token.ActivationTTL, app.emails)
	app.GetUserByEmailUsecase = usecase.NewGetUserByEmailUsecase(app.GormUserRepo)
	app.GetUserByIDUsecase = usecase.NewGetUserByIDUsecase(app.GormUserRepo)
	app.ListUserUsecase = usecase.NewListUserUsecase(app.GormUserRepo)
	app.UpdateUserUsecase = usecase.NewUpdateUserUsecase(app.GormUserRepo)
	app.DeleteAccountUsecase = usecase.NewDeleteAccountUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.PasswordHasher, events)

	app.AdminListUsersUsecase = usecase.NewAdminListUsersUsecase(app.GormUserRepo)
	app.AdminGetUserUsecase = usecase.NewAdminGetUserUsecase(app.GormUserRepo)
	app.AdminSetRolesUsecase = usecase.NewAdminSetRolesUsecase(app.Transactor, app.GormUserRepo, app.GormAdminActionRepo, events)
	app.AdminBlockUserUsecase = usecase.NewAdminBlockUserUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.GormAdminActionRepo, events)
	app.AdminUnblockUserUsecase = usecase.NewAdminUnblockUserUsecase(app.Transactor, app.GormUserRepo, app.GormAdminActionRepo, events)
	app.AdminDeleteUserUsecase = usecase.NewAdminDeleteUserUsecase(app.Transactor, app.GormUserRepo, app.GormTokenRepo, app.GormAdminActionRepo, events)
	app.AdminListActionsUsecase = usecase.NewAdminListActionsUsecase(app.GormAdminActionRepo)

	app.ListSessionUsecase = usecase.NewListSessionsUsecase(app.TokenManager)
	app.RevokeSessionByIDUsecase = usecase.NewRevokeSessionByIDUsecase(app.TokenManager)
	app.RevokeOtherSessionsUsecase = usecase.NewRevokeOtherSessionsUsecase(app.TokenManager)
}

// events returns the publisher of the events of the use cases: the outbox
// (app.Events), which the Relay publishes to the broker.
func (app *App) events() domain.EventPublisher {
	return app.Events
}

// healthChecks are the services the readiness (/readyz) reports. Only the
// database is required: without it the app cannot serve, and the load
// balancer sends the requests to other instances. The cache and the rate
// limit fail open, and the events wait in the outbox while RabbitMQ is
// down: the app is still ready, degraded.
func (app *App) healthChecks() []handlers.Check {
	return []handlers.Check{
		{Name: "database", Service: pinger(app.DB), Required: true},
		{Name: "cache", Service: pinger(app.Cache)},
		{Name: "rate_limit", Service: app.RateLimiter},
		{Name: "messaging", Service: pinger(app.Broker)},
	}
}

// pinger returns service as a handlers.Pinger, nil when it is nil: a nil
// pointer in an interface would not be nil, and would be pinged.
func pinger[T any, P interface {
	*T
	handlers.Pinger
}](service P) handlers.Pinger {
	if service == nil {
		return nil
	}
	return service
}

func (app *App) initMiddlewares() {
	app.Middlewares = &routes.Middlewares{}
	app.Middlewares.AuthMiddleware = middlewares.NewAuthMiddleware(app.ValidateAccessTokenUsecase)
	app.Middlewares.RateLimitMiddleware = middlewares.NewRateLimitMiddleware(app.RateLimiter, "auth",
		app.Config.RateLimit.AuthPerIP, app.Logger)
}

// rateLimitBreaker stops asking Redis, for a while, after it failed in a row
// (RATE_LIMIT_BREAKER_*): the requests go on without the limit at once,
// instead of each one waiting for the dial and its retries. It logs when the
// circuit opens and closes; the limiters do not log each request meanwhile.
func (app *App) rateLimitBreaker(limiter ratelimit.Limiter) *ratelimit.Breaker {
	cfg := app.Config.RateLimit
	return ratelimit.NewBreaker(limiter, cfg.BreakerFailures, cfg.BreakerCooldown,
		ratelimit.OnStateChange(func(open bool) {
			if open {
				app.Logger.Warn("rate limiter circuit opened: Redis failed, the requests go on without the limit",
					slog.Duration("retry_in", cfg.BreakerCooldown))
				return
			}
			app.Logger.Info("rate limiter circuit closed: Redis is back")
		}))
}

func (app *App) initHandlers() {
	app.Handlers = &routes.Handlers{}
	app.Handlers.Health = handlers.NewHealthHandler(app.healthChecks()...)

	// the browser sends the refresh token cookie only to the auth routes
	refreshCookie := app.Config.RefreshCookie
	refreshCookie.Path = routes.AuthBasePath
	app.Handlers.Auth = handlers.NewAuthHandler(handlers.AuthUsecases{
		Login:          app.LoginUsecase,
		Refresh:        app.RefreshTokenUsecase,
		Logout:         app.LogoutUsecase,
		ForgotPassword: app.ForgotPasswordUsecase,
		ResetPassword:  app.ResetPasswordUsecase,
	}, refreshCookie)
	app.Handlers.Registration = handlers.NewRegistrationHandler(handlers.RegistrationUsecases{
		SignUp:           app.CreateUserUsecase,
		Activate:         app.ActivateUserUsecase,
		ResendActivation: app.ResendActivationUserUsecase,
	})
	app.Handlers.Account = handlers.NewAccountHandler(handlers.AccountUsecases{
		Update:         app.UpdateUserUsecase,
		ChangePassword: app.ChangePasswordUsecase,
		Delete:         app.DeleteAccountUsecase,
	}, refreshCookie)
	app.Handlers.Sessions = handlers.NewSessionsHandler(handlers.SessionsUsecases{
		List:         app.ListSessionUsecase,
		Revoke:       app.RevokeSessionByIDUsecase,
		RevokeOthers: app.RevokeOtherSessionsUsecase,
	})
	app.Handlers.AdminUsers = handlers.NewAdminUsersHandler(handlers.AdminUsersUsecases{
		List:     app.AdminListUsersUsecase,
		Get:      app.AdminGetUserUsecase,
		SetRoles: app.AdminSetRolesUsecase,
		Block:    app.AdminBlockUserUsecase,
		Unblock:  app.AdminUnblockUserUsecase,
		Delete:   app.AdminDeleteUserUsecase,
	})
	app.Handlers.AdminActions = handlers.NewAdminActionsHandler(app.AdminListActionsUsecase)
}

// initGrpcServer creates the gRPC server when GRPC_SERVER_PORT is set, which
// authenticates the calls with the access tokens, as the HTTP auth middleware
// does, and registers the app's services on it.
func (app *App) initGrpcServer() error {
	if !app.Config.GRPC.Enabled() {
		return nil
	}
	authenticator := interceptors.NewAuthenticator(app.ValidateAccessTokenUsecase)
	grpcServer, err := server.NewGRPC(app.Config.GRPC, authenticator.Authenticate, app.Logger)
	if err != nil {
		return err
	}
	app.GRPC = grpcServer
	app.registerGrpcServices()
	return nil
}

// registerGrpcServices registers the app's gRPC services, each with its auth
// rule: Required (every method requires an access token) or Public, and
// either with Except for the methods that follow the opposite rule. Serve
// refuses to start with a service that has no rule. Register each service
// with the function protoc generated for it:
//
//	pb.RegisterUserServiceServer(app.GRPC.Server, handler)
//	app.GRPC.Auth.Service(pb.UserService_ServiceDesc.ServiceName, grpcauth.Required.Except("GetPublicProfile"))
//
// The services read the authenticated user as the handlers do, with
// auth.GetAuthenticatedUser.
func (app *App) registerGrpcServices() {
	// called by the other services, which mutual TLS authenticates
	// (GRPC_SERVER_TLS_CA_FILE): no access token
	usersv1.RegisterUserDirectoryServer(app.GRPC.Server,
		servers.NewUserDirectoryServer(app.GetUserByIDUsecase))
	app.GRPC.Auth.Service(usersv1.UserDirectory_ServiceDesc.ServiceName, grpcauth.Public)

	// called by the signed-in user, with its access token
	usersv1.RegisterAccountServer(app.GRPC.Server, servers.NewAccountServer())
	app.GRPC.Auth.Service(usersv1.Account_ServiceDesc.ServiceName, grpcauth.Required)
}

// initGrpcClients creates the Clients of the gRPC services the app calls.
// Create each one on the connection dialGrpc opens to the service, with the
// function protoc generated for it:
//
//	conn, err := app.dialGrpc("billing")
//	if err != nil {
//		return err
//	}
//	app.Clients.Billing = billingpb.NewBillingServiceClient(conn)
func (app *App) initGrpcClients() error {
	return nil
}

// dialGrpc creates the connection to the gRPC service called name in
// GRPC_CLIENT_SERVICES, with its GRPC_CLIENT_<NAME>_* settings; Close closes
// it. It does not connect yet: the connection is opened on the first call,
// and reopened when it drops. The calls send the request id of their ctx
// (grpcx.SendRequestIDUnary). The options add to the settings, such as
// interceptors sending a token in the metadata, which run after the default
// timeout is set:
//
//	conn, err := app.dialGrpc("billing", grpc.WithChainUnaryInterceptor(withToken))
func (app *App) dialGrpc(name string, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	client, ok := app.Config.GRPCClient(name)
	if !ok {
		return nil, fmt.Errorf("grpc client %q is not configured: add it to %s, with its %sTARGET",
			name, config.GRPCClientServicesVar, config.GRPCClientEnvPrefix(name))
	}
	conn, err := grpcx.NewClient(client.Settings, opts...)
	if err != nil {
		return nil, fmt.Errorf("grpc client %q: %w", name, err)
	}
	app.grpcConns = append(app.grpcConns, conn)
	return conn, nil
}

// Drain takes the app out of the load balancer before it stops, on the
// shutdown signal: the readiness (/readyz) answers 503 and the gRPC health
// service NOT_SERVING, while the requests are still served for
// APP_SHUTDOWN_DELAY, the time the load balancer takes to see it. Shutdown
// stops the servers after it: without the delay, the requests the load
// balancer still sends would find no server.
func (app *App) Drain() {
	app.Handlers.Health.Drain()
	if app.GRPC != nil {
		app.GRPC.Drain()
	}
	if delay := app.Config.ShutdownDelay; delay > 0 {
		app.Logger.Info("draining", slog.Duration("delay", delay))
		time.Sleep(delay)
	}
}

// Shutdown stops the servers and then closes the connections they use.
// The HTTP and gRPC servers and the consumers stop at the same time, each
// waiting for its running requests or messages up to APP_SHUTDOWN_TIMEOUT, or
// until ctx ends if sooner; those still running then are closed.
// The emails still queued are sent then, in the time left (see closeEmails).
func (app *App) Shutdown(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, app.Config.ShutdownTimeout)
	defer cancel()

	var wg sync.WaitGroup
	if app.HTTP != nil {
		wg.Go(func() { app.HTTP.Shutdown(ctx) })
	}
	if app.GRPC != nil {
		wg.Go(func() { app.GRPC.Shutdown(ctx) })
	}
	if app.Consumers != nil {
		wg.Go(func() { app.Consumers.Shutdown(ctx) })
	}
	wg.Wait()
	app.closeEmails(ctx)

	app.Close()
}

// Close closes the connections: the gRPC clients, Redis, then the
// database.
func (app *App) Close() {
	if len(app.grpcConns) > 0 {
		failed := false
		for _, conn := range app.grpcConns {
			if err := conn.Close(); err != nil {
				app.Logger.Error("closing a grpc client failed", slog.String("target", conn.Target()), slog.Any("error", err))
				failed = true
			}
		}
		if !failed {
			app.Logger.Info("grpc clients closed cleanly")
		}
		app.grpcConns = nil
	}

	if app.Broker != nil {
		if err := app.Broker.Close(); err != nil {
			app.Logger.Error("closing rabbitmq failed", slog.Any("error", err))
		} else {
			app.Logger.Info("rabbitmq closed cleanly")
		}
		app.Broker = nil
	}
	if app.Redis != nil {
		if err := app.Redis.Close(); err != nil {
			app.Logger.Error("closing redis failed", slog.Any("error", err))
		} else {
			app.Logger.Info("redis closed cleanly")
		}
		app.Redis, app.Cache = nil, nil
		app.RateLimiter = nil
	}

	if app.DB != nil {
		if err := app.DB.Pool.Close(); err != nil {
			app.Logger.Error("closing the database failed", slog.Any("error", err))
		} else {
			app.Logger.Info("database closed cleanly")
		}
		app.DB = nil
	}
}
