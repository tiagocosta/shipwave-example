// Package config reads the app's configuration from the environment, usually
// loaded from the .env file. It is the app's own code: add the settings of
// your features here, read with the env.Reader so a typo in .env stops the
// app at startup with the name of the variable.
package config

import (
	"errors"
	"fmt"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/env"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
	"io/fs"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Defaults of the settings left empty in .env.
const (
	// DefaultShutdownTimeout matches docker stop, which kills the process
	// 10 seconds after asking it to stop.
	DefaultShutdownTimeout = 10 * time.Second

	DefaultLogLevel  = slog.LevelInfo
	DefaultLogFormat = logx.Text
	// DefaultLogRequests logs every request: in production, at thousands of
	// requests a second, set LOG_REQUESTS=failed.
	DefaultLogRequests = logx.AllRequests
	// DefaultLogSlowRequests is the duration from which a request is slow,
	// logged with LOG_REQUESTS=failed.
	DefaultLogSlowRequests = time.Second

	DefaultHTTPPort         = "4000"
	DefaultHTTPIdleTimeout  = 30 * time.Second
	DefaultHTTPReadTimeout  = 30 * time.Second
	DefaultHTTPWriteTimeout = 10 * time.Minute
	// DefaultHTTPReadHeaderTimeout bounds the headers alone: a client sending
	// them slowly (slowloris) cannot hold a connection for the whole
	// ReadTimeout.
	DefaultHTTPReadHeaderTimeout = 5 * time.Second

	DefaultGRPCTLSEnabled            = true
	DefaultGRPCMaxRecvMsgSizeMB      = 4
	DefaultGRPCMaxSendMsgSizeMB      = 4
	DefaultGRPCMaxConcurrentStreams  = 250
	DefaultGRPCKeepaliveMaxConnAge   = 20 * time.Minute
	DefaultGRPCKeepaliveMaxConnGrace = 5 * time.Minute
	DefaultGRPCKeepaliveMaxConnIdle  = 15 * time.Minute
	DefaultGRPCKeepaliveTime         = 2 * time.Hour
	DefaultGRPCKeepaliveTimeout      = 20 * time.Second
	DefaultGRPCKeepaliveMinTime      = 10 * time.Second

	DefaultCacheLoaderTimeout = 30 * time.Second

	DefaultRedisDialTimeout     = 2 * time.Second        // max time to open the TCP/TLS connection
	DefaultRedisPoolTimeout     = 1 * time.Second        // max time waiting for a free connection in the pool
	DefaultRedisReadTimeout     = 500 * time.Millisecond // max time waiting for a read response
	DefaultRedisWriteTimeout    = 500 * time.Millisecond // max time to send the command
	DefaultRedisPoolSize        = 20                     // ~10 to 20 per vCPU (tune according to concurrency)
	DefaultRedisMinIdleConns    = 5                      // keeps warm connections to avoid handshake latency
	DefaultRedisMaxIdleConns    = 10                     // avoids wasting Redis memory during idle hours
	DefaultRedisConnMaxIdleTime = 5 * time.Minute        // closes idle connections before the firewall/LB drops them
	DefaultRedisConnMaxLifetime = 30 * time.Minute       // recycles connections periodically
	DefaultRedisMaxRetries      = 2
	DefaultRedisMinRetryBackoff = 8 * time.Millisecond
	DefaultRedisMaxRetryBackoff = 128 * time.Millisecond

	DefaultSmtpPort    = 1025
	DefaultSmtpTimeout = 10 * time.Second // from the connection to the answer to the message

	// DefaultSmtpQueueSize is how many emails wait to be sent; more are dropped.
	DefaultSmtpQueueSize = 100

	DefaultTokenTTL        = 15 * time.Minute
	DefaultRefreshTokenTTL = 7 * 24 * time.Hour

	// The cleanup deletes the expired and the revoked tokens every hour, in
	// batches of DefaultTokenCleanupBatchSize, each with its own timeout.
	DefaultTokenCleanupInterval  = time.Hour
	DefaultTokenCleanupRetention = 7 * 24 * time.Hour
	DefaultTokenCleanupTimeout   = 30 * time.Second
	DefaultTokenCleanupBatchSize = 1000

	// DefaultPasswordHashWait is how long a login or a sign-up waits for a
	// turn of the password hasher before 503 (PASSWORD_HASH_WAIT).
	DefaultPasswordHashWait = time.Second

	DefaultRelayInterval    = time.Second
	DefaultRelayBatchSize   = 100
	DefaultOutboxRetention  = 7 * 24 * time.Hour
	DefaultConsumerPrefetch = 10
	DefaultConsumerTimeout  = 30 * time.Second
	DefaultInboxRetention   = 7 * 24 * time.Hour
)

// CacheRedis is the only cache supported by CACHE.
const CacheRedis = "redis"

// DefaultRateLimitAuthPerIP is the limit of each client IP on the public
// routes: 20 requests a minute.
var DefaultRateLimitAuthPerIP = ratelimit.Limit{Requests: 20, Period: time.Minute}

// DefaultRateLimitLoginPerAccount is the limit of login attempts at each
// account, whatever IPs they come from: 5 every 15 minutes. A successful
// login clears the count.
var DefaultRateLimitLoginPerAccount = ratelimit.Limit{Requests: 5, Period: 15 * time.Minute}

// DefaultRateLimitEmailsPerAddress is the limit of activation and password
// reset emails asked for each address: 3 an hour.
var DefaultRateLimitEmailsPerAddress = ratelimit.Limit{Requests: 3, Period: time.Hour}

type Config struct {
	AppName string
	// Version is the version of the build, which main takes from -ldflags
	// (see the Dockerfile): it is not read from the environment. It is in the
	// first log of the app.
	Version   string
	DebugMode bool
	// ShutdownTimeout is the most the servers wait for the running requests
	// and calls on shutdown, before closing them.
	ShutdownTimeout time.Duration
	// ShutdownDelay is how long the app keeps serving after the shutdown
	// signal, with the readiness answering 503, before the servers stop: the
	// time the load balancer takes to stop sending requests. 0 stops at once.
	ShutdownDelay time.Duration
	Log           Log

	HTTP HTTP
	GRPC GRPC
	// GRPCClients are the gRPC services the app calls, in the order of
	// GRPC_CLIENT_SERVICES.
	GRPCClients []GRPCClient
	Database    Database
	Cache       Cache
	Redis       Redis
	Smtp        Smtp
	RabbitMQ    RabbitMQ
	Token       Token
	RateLimit   RateLimit
	// PasswordHash limits the password hashes at once (PASSWORD_HASH_*).
	PasswordHash PasswordHash
	// RefreshCookie is the refresh token cookie (REFRESH_TOKEN_TRANSPORT,
	// COOKIE_*, HTTP_SERVER_CORS_ORIGINS), without its Path: set it to the
	// routes the browser sends it to.
	RefreshCookie authcookie.RefreshToken
}

// Log is the app's logger: the records below Level are dropped, and Format is
// text (key=value, for people) or json (for a log collector). Requests says
// which requests the servers log: all of them, or only the failed and slow
// ones, or none (LOG_REQUESTS, LOG_SLOW_REQUESTS).
type Log struct {
	Level    slog.Level
	Format   logx.Format
	Requests logx.Requests
}

type HTTP struct {
	Port              string
	IdleTimeout       time.Duration
	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	// TrustedProxies are the IPs/CIDRs of the reverse proxies whose
	// X-Forwarded-For header gives the client IP.
	TrustedProxies []string
	// CorsOrigins are the browser origins allowed to call the API (CORS).
	CorsOrigins []string
	// LogRequests says which requests are logged: Log.Requests.
	LogRequests logx.Requests
	// TLSEnabled serves HTTPS, with TLSCertFile and TLSKeyFile. Off, the
	// server speaks plain HTTP: in production a reverse proxy in front of it
	// must terminate HTTPS, or the passwords and tokens travel unencrypted.
	TLSEnabled  bool
	TLSCertFile string
	TLSKeyFile  string
}

// Addr is the address to listen on: Port on every interface (needed in a
// container).
func (c HTTP) Addr() string {
	return ":" + c.Port
}

// validate reports the TLS settings the HTTP server cannot start with.
func (c HTTP) validate() error {
	switch {
	case c.TLSEnabled && (c.TLSCertFile == "" || c.TLSKeyFile == ""):
		return errors.New("HTTP_SERVER_TLS_ENABLED=true requires HTTP_SERVER_TLS_CERT_FILE and HTTP_SERVER_TLS_KEY_FILE")
	case !c.TLSEnabled && (c.TLSCertFile != "" || c.TLSKeyFile != ""):
		return errors.New("HTTP_SERVER_TLS_CERT_FILE and HTTP_SERVER_TLS_KEY_FILE require HTTP_SERVER_TLS_ENABLED=true")
	}
	return nil
}

type GRPC struct {
	// Port turns the gRPC server on; empty leaves it off.
	Port string
	// TLSEnabled turns TLS on; it requires TLSCertFile and TLSKeyFile.
	TLSEnabled  bool
	TLSCertFile string
	TLSKeyFile  string
	// TLSCAFile, when set, turns on mutual TLS: clients must present a
	// certificate signed by this CA.
	TLSCAFile             string
	MaxRecvMsgSizeMB      int
	MaxSendMsgSizeMB      int
	MaxConcurrentStreams  uint32
	KeepaliveMaxConnAge   time.Duration
	KeepaliveMaxConnGrace time.Duration
	KeepaliveMaxConnIdle  time.Duration
	KeepaliveTime         time.Duration
	KeepaliveTimeout      time.Duration
	// KeepaliveMinTime is the shortest ping interval accepted from clients;
	// pinging more often closes the connection (too_many_pings).
	KeepaliveMinTime    time.Duration
	PermitWithoutStream bool
	ReflectionEnabled   bool
	// LogRequests says which calls are logged: Log.Requests.
	LogRequests logx.Requests
}

// Enabled reports whether the gRPC server is on (GRPC_SERVER_PORT is set).
func (c GRPC) Enabled() bool {
	return c.Port != ""
}

// Addr is the address to listen on: Port on every interface, as the HTTP
// server does.
func (c GRPC) Addr() string {
	return ":" + c.Port
}

// MaxRecvMsgSize is MaxRecvMsgSizeMB in bytes.
func (c GRPC) MaxRecvMsgSize() int {
	return c.MaxRecvMsgSizeMB << 20
}

// MaxSendMsgSize is MaxSendMsgSizeMB in bytes.
func (c GRPC) MaxSendMsgSize() int {
	return c.MaxSendMsgSizeMB << 20
}

// validate reports the settings the gRPC server cannot start with. Load calls
// it only when the server is on.
func (c GRPC) validate() error {
	var errs []error

	if _, err := strconv.ParseUint(c.Port, 10, 16); err != nil {
		errs = append(errs, fmt.Errorf("GRPC_SERVER_PORT: invalid port %q", c.Port))
	}
	if c.TLSEnabled && (c.TLSCertFile == "" || c.TLSKeyFile == "") {
		errs = append(errs, errors.New("GRPC_SERVER_TLS_ENABLED=true requires GRPC_SERVER_TLS_CERT_FILE and GRPC_SERVER_TLS_KEY_FILE"))
	}
	if !c.TLSEnabled && c.TLSCAFile != "" {
		errs = append(errs, errors.New("GRPC_SERVER_TLS_CA_FILE (mutual TLS) requires GRPC_SERVER_TLS_ENABLED=true"))
	}
	if c.MaxRecvMsgSizeMB <= 0 {
		errs = append(errs, fmt.Errorf("GRPC_SERVER_MAX_RECV_MSG_SIZE_MB: must be positive, got %d", c.MaxRecvMsgSizeMB))
	}
	if c.MaxSendMsgSizeMB <= 0 {
		errs = append(errs, fmt.Errorf("GRPC_SERVER_MAX_SEND_MSG_SIZE_MB: must be positive, got %d", c.MaxSendMsgSizeMB))
	}

	return errors.Join(errs...)
}

// Database is the connection to the database; an empty Type connects to none.
type Database struct {
	database.Settings
	// QueryType is standard, gorm or empty (both).
	QueryType string
}

type Cache struct {
	// Type is redis, or empty for no cache.
	Type string
	// LoaderTimeout is the default timeout of cache.Remember loaders; <= 0
	// disables it.
	LoaderTimeout time.Duration
}

type Redis struct {
	Host            string
	Username        string
	Password        string
	Prefix          string
	TLS             bool
	DialTimeout     time.Duration
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	PoolTimeout     time.Duration
	PoolSize        int
	MinIdleConns    int
	MaxIdleConns    int
	ConnMaxIdleTime time.Duration
	ConnMaxLifetime time.Duration
	MaxRetries      int
	MinRetryBackoff time.Duration
	MaxRetryBackoff time.Duration
}

// Smtp is the mail server; an empty Host sends no mail.
type Smtp struct {
	Host      string
	Port      int
	Username  string
	Password  string
	FromEmail string
	FromName  string
	// FrontendURL is the address of the front-end the links in the emails
	// point to.
	FrontendURL string
	// Timeout limits each email, from the connection to the server to its
	// answer.
	Timeout time.Duration
	// QueueSize is how many emails wait to be sent in the background; more
	// are dropped, and logged.
	QueueSize int
}

type Token struct {
	AccessTTL         time.Duration
	RefreshTTL        time.Duration
	ActivationTTL     time.Duration
	ForgotPasswordTTL time.Duration

	CleanupInterval  time.Duration
	CleanupRetention time.Duration
	// CleanupTimeout bounds each batch of the cleanup.
	CleanupTimeout time.Duration
	// CleanupBatchSize is the most tokens a batch of the cleanup deletes.
	CleanupBatchSize int
}

// PasswordHash limits the password hashes (bcrypt, ~0.2s of CPU each) of
// the logins, sign-ups and password changes running at once, so a burst of
// them leaves CPU to the other requests: past the limit, they wait up to Wait
// for a turn, then answer 503 SERVER_BUSY.
type PasswordHash struct {
	// Concurrency is the most hashes at once (PASSWORD_HASH_CONCURRENCY);
	// 0 or unset: half of GOMAXPROCS, at least 1.
	Concurrency int
	Wait        time.Duration
}

// DefaultPasswordHashConcurrency is half of GOMAXPROCS, at least 1: the CPUs
// of the container (its CPU limit), or of the machine without one.
func DefaultPasswordHashConcurrency() int {
	return max(1, runtime.GOMAXPROCS(0)/2)
}

// RateLimit limits the requests of each client IP, the login attempts at
// each account and the emails sent to each address. The counts are in Redis
// (REDIS_*), shared by every instance of the app.
type RateLimit struct {
	// Enabled turns the limits on; it requires REDIS_HOST. Off, nothing
	// limits the attempts at a password, and the app warns at startup.
	Enabled bool
	// AuthPerIP is the limit of each client IP on the public routes (login,
	// sign-up, password reset...).
	AuthPerIP ratelimit.Limit
	// LoginPerAccount is the limit of login attempts at each account, from
	// any IP. Past it, the login answers 429 even with the right password,
	// so someone who knows an email can keep its owner out for a while.
	LoginPerAccount ratelimit.Limit
	// EmailsPerAddress is the limit of activation and password reset emails
	// asked for each address.
	EmailsPerAddress ratelimit.Limit
	// BreakerFailures failures of Redis in a row open the circuit of the
	// limiter: for BreakerCooldown, the requests go on without the limit at
	// once, instead of each one waiting for Redis (see ratelimit.Breaker).
	BreakerFailures int
	BreakerCooldown time.Duration
}

// RabbitMQ is the broker: the outbox relay publishes the events to it, and
// the consumers take their messages from it.
type RabbitMQ struct {
	// URL is amqp://user:pass@host:5672/vhost. Empty leaves the broker off:
	// the events the use cases publish wait in the outbox.
	URL string
	// RelayInterval is how often the relay looks for events to publish.
	RelayInterval time.Duration
	// RelayBatchSize is the most events the relay publishes in one
	// transaction.
	RelayBatchSize int
	// OutboxRetention is how long a published event stays in the outbox.
	OutboxRetention time.Duration
	// ConsumerPrefetch is the most messages of each queue processed at a
	// time.
	ConsumerPrefetch int
	// ConsumerTimeout bounds the processing of each message.
	ConsumerTimeout time.Duration
	// InboxRetention is how long the inbox keeps the record of a processed
	// message, which makes its redeliveries a no-op.
	InboxRetention time.Duration
	// QueueType is the type of the queues of the consumers: classic, or
	// quorum, replicated over the nodes of a cluster (see amqpx.Quorum).
	QueueType amqpx.QueueType
}

// Load reads the .env file at path into the environment, when there is one,
// then the configuration from the environment (see FromEnv). A variable
// already set in the environment keeps its value, so the real environment (a
// container, a CI job) overrides the file. A missing file is no error: in a
// container the configuration comes from the environment alone.
func Load(path string) (*Config, error) {
	if err := env.Load(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("loading %s: %w", path, err)
	}
	return FromEnv()
}

// FromEnv reads the configuration from the environment. Durations use Go's
// format, such as 30s, 15m or 168h. It returns an error listing every
// invalid setting, so a typo fails at startup instead of silently falling
// back to the default.
func FromEnv() (*Config, error) {
	r := &env.Reader{}
	cfg := &Config{
		AppName:         env.Get("APP_NAME"),
		DebugMode:       r.Bool("DEBUG_MODE", false),
		ShutdownTimeout: r.Duration("APP_SHUTDOWN_TIMEOUT", DefaultShutdownTimeout),
		ShutdownDelay:   r.Duration("APP_SHUTDOWN_DELAY", 0),
		Log:             readLog(r),

		HTTP:        readHTTP(r),
		GRPC:        readGRPC(r),
		GRPCClients: readGRPCClients(r),
		Database:    readDatabase(r),
		Cache: Cache{
			Type:          strings.ToLower(env.Get("CACHE")),
			LoaderTimeout: r.Duration("CACHE_LOADER_TIMEOUT", DefaultCacheLoaderTimeout),
		},
		Redis:        readRedis(r),
		Smtp:         readSmtp(r),
		RabbitMQ:     readRabbitMQ(r),
		Token:        readToken(r),
		RateLimit:    readRateLimit(r),
		PasswordHash: readPasswordHash(r),
	}

	cfg.HTTP.LogRequests = cfg.Log.Requests
	cfg.GRPC.LogRequests = cfg.Log.Requests

	if cfg.ShutdownDelay < 0 {
		r.Fail("APP_SHUTDOWN_DELAY: must not be negative")
	}
	if err := cfg.HTTP.validate(); err != nil {
		r.Fail("%w", err)
	}
	if cfg.Cache.Type != "" && cfg.Cache.Type != CacheRedis {
		r.Fail("CACHE: unsupported cache %q, want %s or empty", cfg.Cache.Type, CacheRedis)
	}
	if cfg.GRPC.Enabled() {
		if err := cfg.GRPC.validate(); err != nil {
			r.Fail("%w", err)
		}
	}
	// the auth stores users and tokens in the database and sends emails
	if cfg.Database.Type == "" {
		r.Fail("DATABASE_TYPE: required by the auth, which stores users and tokens in the database")
	}
	if !cfg.DebugMode && cfg.Smtp.Host == "" {
		r.Fail("SMTP_HOST: required when DEBUG_MODE=false, to send the activation and password reset emails")
	}
	if cfg.RateLimit.Enabled && cfg.Redis.Host == "" {
		r.Fail("RATE_LIMIT_ENABLED=true requires REDIS_HOST: the counts of the rate limit are in Redis")
	}
	cfg.RefreshCookie = readRefreshCookie(r, cfg.Token.RefreshTTL, cfg.HTTP.CorsOrigins)

	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// readLog reads LOG_LEVEL (debug, info, warn or error), LOG_FORMAT (text or
// json), LOG_REQUESTS (all, failed or none) and LOG_SLOW_REQUESTS; empty, they
// keep the defaults.
func readLog(r *env.Reader) Log {
	cfg := Log{
		Level:    DefaultLogLevel,
		Format:   DefaultLogFormat,
		Requests: logx.Requests{Mode: DefaultLogRequests, Slow: r.Duration("LOG_SLOW_REQUESTS", DefaultLogSlowRequests)},
	}
	if value := env.Get("LOG_LEVEL"); value != "" {
		level, err := logx.ParseLevel(value)
		if err != nil {
			r.Fail("LOG_LEVEL: %w", err)
		}
		cfg.Level = level
	}
	if value := env.Get("LOG_FORMAT"); value != "" {
		format, err := logx.ParseFormat(value)
		if err != nil {
			r.Fail("LOG_FORMAT: %w", err)
		}
		cfg.Format = format
	}
	if value := env.Get("LOG_REQUESTS"); value != "" {
		mode, err := logx.ParseRequestMode(value)
		if err != nil {
			r.Fail("LOG_REQUESTS: %w", err)
		}
		cfg.Requests.Mode = mode
	}
	if cfg.Requests.Slow <= 0 {
		r.Fail("LOG_SLOW_REQUESTS: must be positive")
	}
	return cfg
}

func readHTTP(r *env.Reader) HTTP {
	return HTTP{
		Port:              r.String("HTTP_SERVER_PORT", DefaultHTTPPort),
		IdleTimeout:       r.Duration("HTTP_SERVER_IDLE_TIMEOUT", DefaultHTTPIdleTimeout),
		ReadTimeout:       r.Duration("HTTP_SERVER_READ_TIMEOUT", DefaultHTTPReadTimeout),
		ReadHeaderTimeout: r.Duration("HTTP_SERVER_READ_HEADER_TIMEOUT", DefaultHTTPReadHeaderTimeout),
		WriteTimeout:      r.Duration("HTTP_SERVER_WRITE_TIMEOUT", DefaultHTTPWriteTimeout),
		TrustedProxies:    r.List("HTTP_SERVER_TRUSTED_PROXIES"),
		CorsOrigins:       r.List("HTTP_SERVER_CORS_ORIGINS"),
		TLSEnabled:        r.Bool("HTTP_SERVER_TLS_ENABLED", false),
		TLSCertFile:       env.Get("HTTP_SERVER_TLS_CERT_FILE"),
		TLSKeyFile:        env.Get("HTTP_SERVER_TLS_KEY_FILE"),
	}
}

func readGRPC(r *env.Reader) GRPC {
	return GRPC{
		Port:                  env.Get("GRPC_SERVER_PORT"),
		TLSEnabled:            r.Bool("GRPC_SERVER_TLS_ENABLED", DefaultGRPCTLSEnabled),
		TLSCertFile:           env.Get("GRPC_SERVER_TLS_CERT_FILE"),
		TLSKeyFile:            env.Get("GRPC_SERVER_TLS_KEY_FILE"),
		TLSCAFile:             env.Get("GRPC_SERVER_TLS_CA_FILE"),
		MaxRecvMsgSizeMB:      env.Int(r, "GRPC_SERVER_MAX_RECV_MSG_SIZE_MB", DefaultGRPCMaxRecvMsgSizeMB),
		MaxSendMsgSizeMB:      env.Int(r, "GRPC_SERVER_MAX_SEND_MSG_SIZE_MB", DefaultGRPCMaxSendMsgSizeMB),
		MaxConcurrentStreams:  env.Uint(r, "GRPC_SERVER_MAX_CONCURRENT_STREAMS", uint32(DefaultGRPCMaxConcurrentStreams)),
		KeepaliveMaxConnAge:   r.Duration("GRPC_SERVER_KEEPALIVE_MAX_CONN_AGE", DefaultGRPCKeepaliveMaxConnAge),
		KeepaliveMaxConnGrace: r.Duration("GRPC_SERVER_KEEPALIVE_MAX_CONN_AGE_GRACE", DefaultGRPCKeepaliveMaxConnGrace),
		KeepaliveMaxConnIdle:  r.Duration("GRPC_SERVER_KEEPALIVE_MAX_CONN_IDLE", DefaultGRPCKeepaliveMaxConnIdle),
		KeepaliveTime:         r.Duration("GRPC_SERVER_KEEPALIVE_TIME", DefaultGRPCKeepaliveTime),
		KeepaliveTimeout:      r.Duration("GRPC_SERVER_KEEPALIVE_TIMEOUT", DefaultGRPCKeepaliveTimeout),
		KeepaliveMinTime:      r.Duration("GRPC_SERVER_KEEPALIVE_MIN_TIME", DefaultGRPCKeepaliveMinTime),
		PermitWithoutStream:   r.Bool("GRPC_SERVER_KEEPALIVE_PERMIT_WITHOUT_STREAM", false),
		ReflectionEnabled:     r.Bool("GRPC_SERVER_REFLECTION_ENABLED", false),
	}
}

func readDatabase(r *env.Reader) Database {
	db := Database{
		Settings: database.Settings{
			Type:     strings.ToLower(env.Get("DATABASE_TYPE")),
			Host:     env.Get("DATABASE_HOST"),
			Port:     env.Get("DATABASE_PORT"),
			User:     env.Get("DATABASE_USER"),
			Password: env.Get("DATABASE_PASS"),
			Name:     env.Get("DATABASE_NAME"),
			SSLMode:  env.Get("DATABASE_SSL_MODE"),
			Pool: database.Pool{
				MaxOpen:     env.Int(r, "DATABASE_MAX_OPEN_CONNS", database.DefaultMaxOpenConns),
				MaxIdle:     env.Int(r, "DATABASE_MAX_IDLE_CONNS", database.DefaultMaxIdleConns),
				MaxLifetime: r.Duration("DATABASE_CONN_MAX_LIFETIME", database.DefaultConnMaxLifetime),
				MaxIdleTime: r.Duration("DATABASE_CONN_MAX_IDLE_TIME", database.DefaultConnMaxIdleTime),
			},
		},
		QueryType: strings.ToLower(env.Get("QUERY_TYPE")),
	}
	validatePool(r, db.Pool)
	return db
}

// validatePool fails on a pool database/sql would take otherwise: it reads a
// negative value as no limit, and lowers an idle limit above the open one
// without a word. 0 keeps the default of database/sql (no limit of open
// connections: see database.DefaultMaxOpenConns before choosing it).
func validatePool(r *env.Reader, pool database.Pool) {
	for _, setting := range []struct {
		key      string
		negative bool
	}{
		{"DATABASE_MAX_OPEN_CONNS", pool.MaxOpen < 0},
		{"DATABASE_MAX_IDLE_CONNS", pool.MaxIdle < 0},
		{"DATABASE_CONN_MAX_LIFETIME", pool.MaxLifetime < 0},
		{"DATABASE_CONN_MAX_IDLE_TIME", pool.MaxIdleTime < 0},
	} {
		if setting.negative {
			r.Fail("%s: must not be negative", setting.key)
		}
	}
	if pool.MaxOpen > 0 && pool.MaxIdle > pool.MaxOpen {
		r.Fail("DATABASE_MAX_IDLE_CONNS: %d is more than DATABASE_MAX_OPEN_CONNS (%d)", pool.MaxIdle, pool.MaxOpen)
	}
}

func readRedis(r *env.Reader) Redis {
	return Redis{
		Host:            env.Get("REDIS_HOST"),
		Username:        env.Get("REDIS_USERNAME"),
		Password:        env.Get("REDIS_PASSWORD"),
		Prefix:          env.Get("REDIS_PREFIX"),
		TLS:             r.Bool("REDIS_TLS", true),
		DialTimeout:     r.Duration("REDIS_DIAL_TIMEOUT", DefaultRedisDialTimeout),
		PoolTimeout:     r.Duration("REDIS_POOL_TIMEOUT", DefaultRedisPoolTimeout),
		ReadTimeout:     r.Duration("REDIS_READ_TIMEOUT", DefaultRedisReadTimeout),
		WriteTimeout:    r.Duration("REDIS_WRITE_TIMEOUT", DefaultRedisWriteTimeout),
		PoolSize:        env.Int(r, "REDIS_POOL_SIZE", DefaultRedisPoolSize),
		MinIdleConns:    env.Int(r, "REDIS_MIN_IDLE_CONNS", DefaultRedisMinIdleConns),
		MaxIdleConns:    env.Int(r, "REDIS_MAX_IDLE_CONNS", DefaultRedisMaxIdleConns),
		ConnMaxIdleTime: r.Duration("REDIS_CONN_MAX_IDLE_TIME", DefaultRedisConnMaxIdleTime),
		ConnMaxLifetime: r.Duration("REDIS_CONN_MAX_LIFETIME", DefaultRedisConnMaxLifetime),
		MaxRetries:      env.Int(r, "REDIS_MAX_RETRIES", DefaultRedisMaxRetries),
		MinRetryBackoff: r.Duration("REDIS_MIN_RETRY_BACKOFF", DefaultRedisMinRetryBackoff),
		MaxRetryBackoff: r.Duration("REDIS_MAX_RETRY_BACKOFF", DefaultRedisMaxRetryBackoff),
	}
}

func readRabbitMQ(r *env.Reader) RabbitMQ {
	cfg := RabbitMQ{
		URL:              env.Get("RABBITMQ_URL"),
		RelayInterval:    r.Duration("RABBITMQ_RELAY_INTERVAL", DefaultRelayInterval),
		RelayBatchSize:   env.Int(r, "RABBITMQ_RELAY_BATCH_SIZE", DefaultRelayBatchSize),
		OutboxRetention:  r.Duration("RABBITMQ_OUTBOX_RETENTION", DefaultOutboxRetention),
		ConsumerPrefetch: env.Int(r, "RABBITMQ_CONSUMER_PREFETCH", DefaultConsumerPrefetch),
		ConsumerTimeout:  r.Duration("RABBITMQ_CONSUMER_TIMEOUT", DefaultConsumerTimeout),
		InboxRetention:   r.Duration("RABBITMQ_INBOX_RETENTION", DefaultInboxRetention),
	}
	queueType, err := amqpx.ParseQueueType(env.Get("RABBITMQ_QUEUE_TYPE"))
	if err != nil {
		r.Fail("RABBITMQ_QUEUE_TYPE: %s", strings.TrimPrefix(err.Error(), "amqpx: "))
	}
	cfg.QueueType = queueType
	if cfg.RelayInterval <= 0 {
		r.Fail("RABBITMQ_RELAY_INTERVAL: must be positive, got %s", cfg.RelayInterval)
	}
	if cfg.RelayBatchSize <= 0 {
		r.Fail("RABBITMQ_RELAY_BATCH_SIZE: must be positive, got %d", cfg.RelayBatchSize)
	}
	if cfg.OutboxRetention <= 0 {
		r.Fail("RABBITMQ_OUTBOX_RETENTION: must be positive, got %s", cfg.OutboxRetention)
	}
	if cfg.ConsumerPrefetch <= 0 {
		r.Fail("RABBITMQ_CONSUMER_PREFETCH: must be positive, got %d", cfg.ConsumerPrefetch)
	}
	if cfg.ConsumerTimeout <= 0 {
		r.Fail("RABBITMQ_CONSUMER_TIMEOUT: must be positive, got %s", cfg.ConsumerTimeout)
	}
	if cfg.InboxRetention <= 0 {
		r.Fail("RABBITMQ_INBOX_RETENTION: must be positive, got %s", cfg.InboxRetention)
	}
	return cfg
}

func readSmtp(r *env.Reader) Smtp {
	smtp := Smtp{
		Host:        env.Get("SMTP_HOST"),
		Port:        env.Int(r, "SMTP_PORT", DefaultSmtpPort),
		Username:    env.Get("SMTP_USERNAME"),
		Password:    env.Get("SMTP_PASSWORD"),
		FromEmail:   env.Get("SMTP_FROM_EMAIL"),
		FromName:    env.Get("SMTP_FROM_NAME"),
		FrontendURL: env.Get("SMTP_FRONTEND_URL"),
		Timeout:     r.Duration("SMTP_TIMEOUT", DefaultSmtpTimeout),
		QueueSize:   env.Int(r, "SMTP_QUEUE_SIZE", DefaultSmtpQueueSize),
	}
	if smtp.Timeout <= 0 {
		r.Fail("SMTP_TIMEOUT: must be positive")
	}
	if smtp.QueueSize <= 0 {
		r.Fail("SMTP_QUEUE_SIZE: must be positive")
	}
	return smtp
}

func readToken(r *env.Reader) Token {
	token := Token{
		AccessTTL:         r.Duration("ACCESS_TOKEN_TTL", DefaultTokenTTL),
		RefreshTTL:        r.Duration("REFRESH_TOKEN_TTL", DefaultRefreshTokenTTL),
		ActivationTTL:     r.Duration("ACTIVATION_TOKEN_TTL", DefaultTokenTTL),
		ForgotPasswordTTL: r.Duration("FORGOT_PASSWORD_TOKEN_TTL", DefaultTokenTTL),

		CleanupInterval:  r.Duration("TOKEN_CLEANUP_INTERVAL", DefaultTokenCleanupInterval),
		CleanupRetention: r.Duration("TOKEN_CLEANUP_RETENTION", DefaultTokenCleanupRetention),
		CleanupTimeout:   r.Duration("TOKEN_CLEANUP_TIMEOUT", DefaultTokenCleanupTimeout),
		CleanupBatchSize: env.Int(r, "TOKEN_CLEANUP_BATCH_SIZE", DefaultTokenCleanupBatchSize),
	}
	if token.CleanupInterval <= 0 {
		r.Fail("TOKEN_CLEANUP_INTERVAL: must be positive")
	}
	if token.CleanupTimeout <= 0 {
		r.Fail("TOKEN_CLEANUP_TIMEOUT: must be positive")
	}
	if token.CleanupBatchSize <= 0 {
		r.Fail("TOKEN_CLEANUP_BATCH_SIZE: must be positive")
	}
	return token
}

func readPasswordHash(r *env.Reader) PasswordHash {
	ph := PasswordHash{
		Concurrency: env.Int(r, "PASSWORD_HASH_CONCURRENCY", 0),
		Wait:        r.Duration("PASSWORD_HASH_WAIT", DefaultPasswordHashWait),
	}
	if ph.Concurrency < 0 {
		r.Fail("PASSWORD_HASH_CONCURRENCY: must not be negative")
	}
	if ph.Concurrency <= 0 {
		ph.Concurrency = DefaultPasswordHashConcurrency()
	}
	if ph.Wait < 0 {
		r.Fail("PASSWORD_HASH_WAIT: must not be negative")
	}
	return ph
}

func readRateLimit(r *env.Reader) RateLimit {
	limit := RateLimit{
		Enabled:          r.Bool("RATE_LIMIT_ENABLED", true),
		AuthPerIP:        readLimit(r, "RATE_LIMIT_AUTH_PER_IP", DefaultRateLimitAuthPerIP),
		LoginPerAccount:  readLimit(r, "RATE_LIMIT_LOGIN_PER_ACCOUNT", DefaultRateLimitLoginPerAccount),
		EmailsPerAddress: readLimit(r, "RATE_LIMIT_EMAILS_PER_ADDRESS", DefaultRateLimitEmailsPerAddress),
		BreakerFailures:  env.Int(r, "RATE_LIMIT_BREAKER_FAILURES", ratelimit.DefaultBreakerFailures),
		BreakerCooldown:  r.Duration("RATE_LIMIT_BREAKER_COOLDOWN", ratelimit.DefaultBreakerCooldown),
	}
	if limit.BreakerFailures <= 0 {
		r.Fail("RATE_LIMIT_BREAKER_FAILURES: must be positive")
	}
	if limit.BreakerCooldown <= 0 {
		r.Fail("RATE_LIMIT_BREAKER_COOLDOWN: must be positive")
	}
	return limit
}

// readLimit returns the rate limit in key, written "<requests>/<period>",
// such as 20/1m, or def when it is empty or unset.
func readLimit(r *env.Reader, key string, def ratelimit.Limit) ratelimit.Limit {
	value := env.Get(key)
	if value == "" {
		return def
	}
	limit, err := ratelimit.ParseLimit(value)
	if err != nil {
		r.Fail("%s: invalid rate limit %q, want <requests>/<period>, e.g. 20/1m or 5/15m", key, value)
		return def
	}
	return limit
}

// readRefreshCookie checks the cookie settings at startup, so a mistake in
// .env stops the app instead of breaking the login of the browsers. The
// cookie lives as long as the refresh token.
func readRefreshCookie(r *env.Reader, maxAge time.Duration, corsOrigins []string) authcookie.RefreshToken {
	transport, err := authcookie.ParseTransport(env.Get("REFRESH_TOKEN_TRANSPORT"))
	if err != nil {
		r.Fail("REFRESH_TOKEN_TRANSPORT: %w", err)
	}
	sameSite, err := authcookie.ParseSameSite(env.Get("COOKIE_SAMESITE"))
	if err != nil {
		r.Fail("COOKIE_SAMESITE: %w", err)
	}
	origins, err := authcookie.ParseOrigins(corsOrigins)
	if err != nil {
		r.Fail("HTTP_SERVER_CORS_ORIGINS: %w", err)
	}

	rt := authcookie.RefreshToken{
		Transport:      transport,
		Name:           env.Get("COOKIE_NAME"),
		Domain:         env.Get("COOKIE_DOMAIN"),
		Secure:         r.Bool("COOKIE_SECURE", true),
		Persist:        r.Bool("COOKIE_PERSIST", true),
		MaxAge:         maxAge,
		SameSite:       sameSite,
		AllowedOrigins: origins,
	}
	if err := rt.Validate(); err != nil {
		r.Fail("%w", err)
	}
	return rt
}
