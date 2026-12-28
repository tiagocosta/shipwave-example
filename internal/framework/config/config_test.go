package config

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

// settingPrefixes are the prefixes of the variables the configuration reads.
var settingPrefixes = []string{
	"APP_", "DEBUG_MODE", "LOG_", "HTTP_SERVER_", "GRPC_", "DATABASE_", "QUERY_TYPE",
	"CACHE", "REDIS_", "SMTP_",
	"RABBITMQ_",
	"ACCESS_TOKEN_", "REFRESH_TOKEN_", "ACTIVATION_TOKEN_", "FORGOT_PASSWORD_TOKEN_",
	"TOKEN_CLEANUP_", "COOKIE_", "RATE_LIMIT_", "PASSWORD_HASH_",
}

type configTestSuite struct {
	suite.Suite
}

func TestConfigTestSuite(t *testing.T) {
	suite.Run(t, new(configTestSuite))
}

// SetupTest unsets the settings of the environment the tests run in, such as
// a CI job's, so each test starts from the defaults.
func (suite *configTestSuite) SetupTest() {
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		for _, prefix := range settingPrefixes {
			if strings.HasPrefix(key, prefix) {
				suite.unset(key)
			}
		}
	}
	// required by the auth, and by its rate limit, on by default
	suite.setEnv(map[string]string{"DATABASE_TYPE": "postgres", "SMTP_HOST": "localhost", "REDIS_HOST": "localhost:6379"})
}

// unset removes key from the environment until the end of the test.
func (suite *configTestSuite) unset(key string) {
	suite.T().Setenv(key, "") // restores the value at the end of the test
	suite.Require().NoError(os.Unsetenv(key))
}

func (suite *configTestSuite) setEnv(vars map[string]string) {
	for key, value := range vars {
		suite.T().Setenv(key, value)
	}
}

func (suite *configTestSuite) fromEnv(vars map[string]string) *Config {
	suite.setEnv(vars)
	cfg, err := FromEnv()
	suite.Require().NoError(err)
	return cfg
}

func (suite *configTestSuite) fromEnvError(vars map[string]string) error {
	suite.setEnv(vars)
	cfg, err := FromEnv()
	suite.Require().Error(err)
	suite.Nil(cfg)
	return err
}

func (suite *configTestSuite) Test_GivenAnInvalidPool_WhenFromEnv_ThenFailsNamingTheVariable() {
	for name, invalid := range map[string]map[string]string{
		"negative open":   {"DATABASE_MAX_OPEN_CONNS": "-1"},
		"negative idle":   {"DATABASE_MAX_IDLE_CONNS": "-1"},
		"negative life":   {"DATABASE_CONN_MAX_LIFETIME": "-1s"},
		"negative idling": {"DATABASE_CONN_MAX_IDLE_TIME": "-1s"},
		"not a number":    {"DATABASE_MAX_OPEN_CONNS": "many"},
		"not a duration":  {"DATABASE_CONN_MAX_LIFETIME": "30"},
		"idle above open": {"DATABASE_MAX_OPEN_CONNS": "10", "DATABASE_MAX_IDLE_CONNS": "11"},
	} {
		vars := map[string]string{"DATABASE_TYPE": "postgres", "SMTP_HOST": "localhost", "REDIS_HOST": "localhost:6379"}
		var key string
		for k, v := range invalid {
			vars[k] = v
			key = k
		}
		if name == "idle above open" {
			key = "DATABASE_MAX_IDLE_CONNS: 11 is more than DATABASE_MAX_OPEN_CONNS (10)"
		}

		suite.ErrorContains(suite.fromEnvError(vars), key, name)
	}
}

func (suite *configTestSuite) Test_GivenAZeroPool_WhenFromEnv_ThenDatabaseSQLKeepsItsDefaults() {
	cfg := suite.fromEnv(map[string]string{
		"DATABASE_TYPE": "postgres", "SMTP_HOST": "localhost", "REDIS_HOST": "localhost:6379",
		"DATABASE_MAX_OPEN_CONNS": "0", "DATABASE_MAX_IDLE_CONNS": "5",
		"DATABASE_CONN_MAX_LIFETIME": "0", "DATABASE_CONN_MAX_IDLE_TIME": "0",
	})

	suite.Equal(database.Pool{MaxIdle: 5}, cfg.Database.Pool, "no limit of open connections, so any idle one")
}

func (suite *configTestSuite) Test_GivenNoSettings_WhenFromEnv_ThenUsesTheDefaults() {
	cfg := suite.fromEnv(nil)

	suite.False(cfg.DebugMode)
	suite.Equal(DefaultShutdownTimeout, cfg.ShutdownTimeout)
	suite.Zero(cfg.ShutdownDelay, "stops at once")
	suite.Equal(Log{
		Level: slog.LevelInfo, Format: logx.Text,
		Requests: logx.Requests{Mode: logx.AllRequests, Slow: time.Second},
	}, cfg.Log)

	suite.Equal(HTTP{
		Port:              DefaultHTTPPort,
		IdleTimeout:       DefaultHTTPIdleTimeout,
		ReadTimeout:       DefaultHTTPReadTimeout,
		ReadHeaderTimeout: DefaultHTTPReadHeaderTimeout,
		WriteTimeout:      DefaultHTTPWriteTimeout,
		LogRequests:       cfg.Log.Requests,
	}, cfg.HTTP)

	suite.False(cfg.GRPC.Enabled())
	suite.Equal(GRPC{
		TLSEnabled:            true,
		MaxRecvMsgSizeMB:      DefaultGRPCMaxRecvMsgSizeMB,
		MaxSendMsgSizeMB:      DefaultGRPCMaxSendMsgSizeMB,
		MaxConcurrentStreams:  DefaultGRPCMaxConcurrentStreams,
		KeepaliveMaxConnAge:   DefaultGRPCKeepaliveMaxConnAge,
		KeepaliveMaxConnGrace: DefaultGRPCKeepaliveMaxConnGrace,
		KeepaliveMaxConnIdle:  DefaultGRPCKeepaliveMaxConnIdle,
		KeepaliveTime:         DefaultGRPCKeepaliveTime,
		KeepaliveTimeout:      DefaultGRPCKeepaliveTimeout,
		KeepaliveMinTime:      DefaultGRPCKeepaliveMinTime,
		LogRequests:           cfg.Log.Requests,
	}, cfg.GRPC)

	suite.Equal(Cache{LoaderTimeout: DefaultCacheLoaderTimeout}, cfg.Cache)
	suite.Equal(Redis{
		Host:            "localhost:6379", // set by SetupTest, for the rate limit
		TLS:             true,
		DialTimeout:     DefaultRedisDialTimeout,
		PoolTimeout:     DefaultRedisPoolTimeout,
		ReadTimeout:     DefaultRedisReadTimeout,
		WriteTimeout:    DefaultRedisWriteTimeout,
		PoolSize:        DefaultRedisPoolSize,
		MinIdleConns:    DefaultRedisMinIdleConns,
		MaxIdleConns:    DefaultRedisMaxIdleConns,
		ConnMaxIdleTime: DefaultRedisConnMaxIdleTime,
		ConnMaxLifetime: DefaultRedisConnMaxLifetime,
		MaxRetries:      DefaultRedisMaxRetries,
		MinRetryBackoff: DefaultRedisMinRetryBackoff,
		MaxRetryBackoff: DefaultRedisMaxRetryBackoff,
	}, cfg.Redis)
	suite.Equal(DefaultSmtpPort, cfg.Smtp.Port)
	suite.Equal(DefaultSmtpTimeout, cfg.Smtp.Timeout)
	suite.Equal(10*time.Second, DefaultSmtpTimeout)
	suite.Equal(DefaultSmtpQueueSize, cfg.Smtp.QueueSize)
	suite.Equal(100, DefaultSmtpQueueSize)
	suite.Equal(database.DefaultPool(), cfg.Database.Pool, "a limit of open connections, even without the variables")
}

func (suite *configTestSuite) Test_GivenSettings_WhenFromEnv_ThenReadsThem() {
	cfg := suite.fromEnv(map[string]string{
		"APP_NAME":             "github.com/acme/shop",
		"DEBUG_MODE":           "true",
		"APP_SHUTDOWN_TIMEOUT": "3s",
		"APP_SHUTDOWN_DELAY":   "5s",
		"LOG_LEVEL":            "warn",
		"LOG_FORMAT":           "json",
		"LOG_REQUESTS":         "failed",
		"LOG_SLOW_REQUESTS":    "250ms",

		"HTTP_SERVER_PORT":                "8080",
		"HTTP_SERVER_IDLE_TIMEOUT":        "1m",
		"HTTP_SERVER_READ_TIMEOUT":        "2m",
		"HTTP_SERVER_READ_HEADER_TIMEOUT": "3s",
		"HTTP_SERVER_WRITE_TIMEOUT":       "4m",
		"HTTP_SERVER_TRUSTED_PROXIES":     "10.0.0.1, 10.1.0.0/16",
		"HTTP_SERVER_CORS_ORIGINS":        "http://localhost:5173",
		"HTTP_SERVER_TLS_ENABLED":         "true",
		"HTTP_SERVER_TLS_CERT_FILE":       "/etc/tls/cert.pem",
		"HTTP_SERVER_TLS_KEY_FILE":        "/etc/tls/key.pem",

		"DATABASE_TYPE":     "Postgres",
		"DATABASE_HOST":     "db",
		"DATABASE_PORT":     "5433",
		"DATABASE_USER":     "app",
		"DATABASE_PASS":     "secret",
		"DATABASE_NAME":     "shop",
		"DATABASE_SSL_MODE": "require",
		"QUERY_TYPE":        "Gorm",

		"DATABASE_MAX_OPEN_CONNS":     "40",
		"DATABASE_MAX_IDLE_CONNS":     "10",
		"DATABASE_CONN_MAX_LIFETIME":  "1h",
		"DATABASE_CONN_MAX_IDLE_TIME": "2m",

		"CACHE":                    "Redis",
		"CACHE_LOADER_TIMEOUT":     "0",
		"REDIS_HOST":               "redis:6379",
		"REDIS_USERNAME":           "default",
		"REDIS_PASSWORD":           "pass",
		"REDIS_PREFIX":             "shop",
		"REDIS_TLS":                "false",
		"REDIS_DIAL_TIMEOUT":       "1s",
		"REDIS_POOL_TIMEOUT":       "2s",
		"REDIS_READ_TIMEOUT":       "3s",
		"REDIS_WRITE_TIMEOUT":      "4s",
		"REDIS_POOL_SIZE":          "7",
		"REDIS_MIN_IDLE_CONNS":     "1",
		"REDIS_MAX_IDLE_CONNS":     "2",
		"REDIS_CONN_MAX_IDLE_TIME": "1m",
		"REDIS_CONN_MAX_LIFETIME":  "2m",
		"REDIS_MAX_RETRIES":        "3",
		"REDIS_MIN_RETRY_BACKOFF":  "1ms",
		"REDIS_MAX_RETRY_BACKOFF":  "2ms",

		"SMTP_HOST":         "mail",
		"SMTP_PORT":         "2525",
		"SMTP_USERNAME":     "user",
		"SMTP_PASSWORD":     "pw",
		"SMTP_FROM_EMAIL":   "me@shop.com",
		"SMTP_FROM_NAME":    "Shop",
		"SMTP_FRONTEND_URL": "https://shop.com",
		"SMTP_TIMEOUT":      "3s",
		"SMTP_QUEUE_SIZE":   "7",
	})

	suite.Equal("github.com/acme/shop", cfg.AppName)
	suite.True(cfg.DebugMode)
	suite.Equal(3*time.Second, cfg.ShutdownTimeout)
	suite.Equal(5*time.Second, cfg.ShutdownDelay)
	failedOrSlow := logx.Requests{Mode: logx.FailedRequests, Slow: 250 * time.Millisecond}
	suite.Equal(Log{Level: slog.LevelWarn, Format: logx.JSON, Requests: failedOrSlow}, cfg.Log)
	suite.Equal(failedOrSlow, cfg.GRPC.LogRequests, "and the grpc server")

	suite.Equal(HTTP{
		Port:              "8080",
		IdleTimeout:       time.Minute,
		ReadTimeout:       2 * time.Minute,
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      4 * time.Minute,
		TrustedProxies:    []string{"10.0.0.1", "10.1.0.0/16"},
		CorsOrigins:       []string{"http://localhost:5173"},
		LogRequests:       failedOrSlow,
		TLSEnabled:        true,
		TLSCertFile:       "/etc/tls/cert.pem",
		TLSKeyFile:        "/etc/tls/key.pem",
	}, cfg.HTTP)
	suite.Equal(":8080", cfg.HTTP.Addr())

	suite.Equal("postgres", cfg.Database.Type, "the type is lowercased")
	suite.Equal("db", cfg.Database.Host)
	suite.Equal("5433", cfg.Database.Port)
	suite.Equal("app", cfg.Database.User)
	suite.Equal("secret", cfg.Database.Password)
	suite.Equal("shop", cfg.Database.Name)
	suite.Equal("require", cfg.Database.SSLMode)
	suite.Equal("gorm", cfg.Database.QueryType, "the query type is lowercased")
	suite.Equal(database.Pool{MaxOpen: 40, MaxIdle: 10, MaxLifetime: time.Hour, MaxIdleTime: 2 * time.Minute}, cfg.Database.Pool)
	suite.NotEmpty(cfg.Database.DSN())

	suite.Equal(Cache{Type: CacheRedis, LoaderTimeout: 0}, cfg.Cache)
	suite.Equal(Redis{
		Host:            "redis:6379",
		Username:        "default",
		Password:        "pass",
		Prefix:          "shop",
		TLS:             false,
		DialTimeout:     time.Second,
		PoolTimeout:     2 * time.Second,
		ReadTimeout:     3 * time.Second,
		WriteTimeout:    4 * time.Second,
		PoolSize:        7,
		MinIdleConns:    1,
		MaxIdleConns:    2,
		ConnMaxIdleTime: time.Minute,
		ConnMaxLifetime: 2 * time.Minute,
		MaxRetries:      3,
		MinRetryBackoff: time.Millisecond,
		MaxRetryBackoff: 2 * time.Millisecond,
	}, cfg.Redis)

	suite.Equal(Smtp{
		Host:        "mail",
		Port:        2525,
		Username:    "user",
		Password:    "pw",
		FromEmail:   "me@shop.com",
		FromName:    "Shop",
		FrontendURL: "https://shop.com",
		Timeout:     3 * time.Second,
		QueueSize:   7,
	}, cfg.Smtp)
}

func (suite *configTestSuite) Test_GivenInvalidSmtpSettings_WhenFromEnv_ThenFailsNamingTheVariable() {
	cases := map[string]struct{ key, value, want string }{
		"zero timeout":     {"SMTP_TIMEOUT", "0s", "SMTP_TIMEOUT: must be positive"},
		"negative timeout": {"SMTP_TIMEOUT", "-1s", "SMTP_TIMEOUT: must be positive"},
		"bad timeout":      {"SMTP_TIMEOUT", "soon", "SMTP_TIMEOUT: invalid duration"},
		"zero queue":       {"SMTP_QUEUE_SIZE", "0", "SMTP_QUEUE_SIZE: must be positive"},
		"negative queue":   {"SMTP_QUEUE_SIZE", "-1", "SMTP_QUEUE_SIZE: must be positive"},
		"bad queue":        {"SMTP_QUEUE_SIZE", "many", "SMTP_QUEUE_SIZE"},
	}

	for name, tc := range cases {
		err := suite.fromEnvError(map[string]string{tc.key: tc.value})

		suite.ErrorContains(err, tc.want, name)
	}
}

func (suite *configTestSuite) Test_GivenInvalidValues_WhenFromEnv_ThenReportsEveryOne() {
	err := suite.fromEnvError(map[string]string{
		"DEBUG_MODE":               "yes",
		"HTTP_SERVER_READ_TIMEOUT": "30",
		"REDIS_POOL_SIZE":          "many",
	})

	suite.ErrorContains(err, "invalid configuration")
	suite.ErrorContains(err, "DEBUG_MODE")
	suite.ErrorContains(err, "HTTP_SERVER_READ_TIMEOUT")
	suite.ErrorContains(err, "REDIS_POOL_SIZE")
}

func (suite *configTestSuite) Test_GivenAnInvalidShutdownDelay_WhenFromEnv_ThenFailsNamingTheVariable() {
	for value, want := range map[string]string{
		"-1s":  "APP_SHUTDOWN_DELAY: must not be negative",
		"5":    "APP_SHUTDOWN_DELAY",
		"soon": "APP_SHUTDOWN_DELAY",
	} {
		err := suite.fromEnvError(map[string]string{"APP_SHUTDOWN_DELAY": value})

		suite.ErrorContains(err, want, value)
	}
}

func (suite *configTestSuite) Test_GivenEachLogLevel_WhenFromEnv_ThenReadsIt() {
	cases := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"ERROR": slog.LevelError,
	}
	for value, want := range cases {
		cfg := suite.fromEnv(map[string]string{"LOG_LEVEL": value})

		suite.Equal(want, cfg.Log.Level, value)
	}
}

func (suite *configTestSuite) Test_GivenAnInvalidLogLevelAndFormat_WhenFromEnv_ThenReportsBoth() {
	err := suite.fromEnvError(map[string]string{"LOG_LEVEL": "verbose", "LOG_FORMAT": "xml"})

	suite.ErrorContains(err, `LOG_LEVEL: invalid log level: it must be debug, info, warn or error: "verbose"`)
	suite.ErrorContains(err, `LOG_FORMAT: invalid log format: it must be text or json: "xml"`)
	suite.ErrorIs(err, logx.ErrInvalidLevel)
	suite.ErrorIs(err, logx.ErrInvalidFormat)
}

func (suite *configTestSuite) Test_GivenInvalidRequestLogSettings_WhenFromEnv_ThenFailsNamingTheVariable() {
	err := suite.fromEnvError(map[string]string{"LOG_REQUESTS": "errors"})
	suite.ErrorContains(err, `LOG_REQUESTS: invalid request log mode: it must be all, failed or none: "errors"`)
	suite.ErrorIs(err, logx.ErrInvalidRequestMode)

	for _, value := range []string{"0s", "-1s"} {
		err := suite.fromEnvError(map[string]string{"LOG_SLOW_REQUESTS": value})
		suite.ErrorContains(err, "LOG_SLOW_REQUESTS: must be positive", value)
	}
}

func (suite *configTestSuite) Test_GivenNoRequests_WhenFromEnv_ThenReadsIt() {
	cfg := suite.fromEnv(map[string]string{"LOG_REQUESTS": "NONE"})

	suite.Equal(logx.NoRequests, cfg.Log.Requests.Mode)
}

func (suite *configTestSuite) Test_GivenHTTPSWithoutTheKey_WhenFromEnv_ThenFails() {
	err := suite.fromEnvError(map[string]string{
		"HTTP_SERVER_TLS_ENABLED":   "true",
		"HTTP_SERVER_TLS_CERT_FILE": "cert.pem",
	})

	suite.ErrorContains(err, "HTTP_SERVER_TLS_ENABLED=true requires HTTP_SERVER_TLS_CERT_FILE and HTTP_SERVER_TLS_KEY_FILE")
}

func (suite *configTestSuite) Test_GivenHTTPSWithoutTheCertificate_WhenFromEnv_ThenFails() {
	err := suite.fromEnvError(map[string]string{
		"HTTP_SERVER_TLS_ENABLED":  "true",
		"HTTP_SERVER_TLS_KEY_FILE": "key.pem",
	})

	suite.ErrorContains(err, "HTTP_SERVER_TLS_ENABLED=true requires HTTP_SERVER_TLS_CERT_FILE and HTTP_SERVER_TLS_KEY_FILE")
}

// A certificate with TLS off would be served by no one: the setting is
// probably a mistake.
func (suite *configTestSuite) Test_GivenACertificateWithHTTPSOff_WhenFromEnv_ThenFails() {
	for _, name := range []string{"HTTP_SERVER_TLS_CERT_FILE", "HTTP_SERVER_TLS_KEY_FILE"} {
		suite.Run(name, func() {
			err := suite.fromEnvError(map[string]string{name: "file.pem"})

			suite.ErrorContains(err, "HTTP_SERVER_TLS_CERT_FILE and HTTP_SERVER_TLS_KEY_FILE require HTTP_SERVER_TLS_ENABLED=true")
		})
	}
}

func (suite *configTestSuite) Test_GivenAnUnsupportedCache_WhenFromEnv_ThenFails() {
	err := suite.fromEnvError(map[string]string{"CACHE": "memcached"})

	suite.ErrorContains(err, `CACHE: unsupported cache "memcached"`)
}

func (suite *configTestSuite) Test_GivenTheGrpcServerOn_WhenFromEnv_ThenReadsIt() {
	cfg := suite.fromEnv(map[string]string{
		"GRPC_SERVER_PORT":                            "50051",
		"GRPC_SERVER_TLS_ENABLED":                     "true",
		"GRPC_SERVER_TLS_CERT_FILE":                   "server.crt",
		"GRPC_SERVER_TLS_KEY_FILE":                    "server.key",
		"GRPC_SERVER_TLS_CA_FILE":                     "ca.crt",
		"GRPC_SERVER_MAX_RECV_MSG_SIZE_MB":            "8",
		"GRPC_SERVER_MAX_SEND_MSG_SIZE_MB":            "16",
		"GRPC_SERVER_MAX_CONCURRENT_STREAMS":          "100",
		"GRPC_SERVER_KEEPALIVE_MAX_CONN_AGE":          "1m",
		"GRPC_SERVER_KEEPALIVE_MAX_CONN_AGE_GRACE":    "2m",
		"GRPC_SERVER_KEEPALIVE_MAX_CONN_IDLE":         "3m",
		"GRPC_SERVER_KEEPALIVE_TIME":                  "4m",
		"GRPC_SERVER_KEEPALIVE_TIMEOUT":               "5s",
		"GRPC_SERVER_KEEPALIVE_MIN_TIME":              "6s",
		"GRPC_SERVER_KEEPALIVE_PERMIT_WITHOUT_STREAM": "true",
		"GRPC_SERVER_REFLECTION_ENABLED":              "true",
	})

	suite.True(cfg.GRPC.Enabled())
	suite.Equal(GRPC{
		Port:                  "50051",
		TLSEnabled:            true,
		TLSCertFile:           "server.crt",
		TLSKeyFile:            "server.key",
		TLSCAFile:             "ca.crt",
		MaxRecvMsgSizeMB:      8,
		MaxSendMsgSizeMB:      16,
		MaxConcurrentStreams:  100,
		KeepaliveMaxConnAge:   time.Minute,
		KeepaliveMaxConnGrace: 2 * time.Minute,
		KeepaliveMaxConnIdle:  3 * time.Minute,
		KeepaliveTime:         4 * time.Minute,
		KeepaliveTimeout:      5 * time.Second,
		KeepaliveMinTime:      6 * time.Second,
		PermitWithoutStream:   true,
		ReflectionEnabled:     true,
		LogRequests:           cfg.Log.Requests,
	}, cfg.GRPC)
	suite.Equal(":50051", cfg.GRPC.Addr())
	suite.Equal(8<<20, cfg.GRPC.MaxRecvMsgSize())
	suite.Equal(16<<20, cfg.GRPC.MaxSendMsgSize())
}

func (suite *configTestSuite) Test_GivenInvalidGrpcSettings_WhenTheServerIsOn_ThenFromEnvFails() {
	err := suite.fromEnvError(map[string]string{
		"GRPC_SERVER_PORT":                 "70000",
		"GRPC_SERVER_TLS_ENABLED":          "true",
		"GRPC_SERVER_MAX_RECV_MSG_SIZE_MB": "0",
		"GRPC_SERVER_MAX_SEND_MSG_SIZE_MB": "-1",
	})

	suite.ErrorContains(err, `GRPC_SERVER_PORT: invalid port "70000"`)
	suite.ErrorContains(err, "GRPC_SERVER_TLS_ENABLED=true requires GRPC_SERVER_TLS_CERT_FILE and GRPC_SERVER_TLS_KEY_FILE")
	suite.ErrorContains(err, "GRPC_SERVER_MAX_RECV_MSG_SIZE_MB: must be positive, got 0")
	suite.ErrorContains(err, "GRPC_SERVER_MAX_SEND_MSG_SIZE_MB: must be positive, got -1")
}

func (suite *configTestSuite) Test_GivenTLSWithoutTheKey_WhenTheGrpcServerIsOn_ThenFromEnvFails() {
	err := suite.fromEnvError(map[string]string{
		"GRPC_SERVER_PORT":          "50051",
		"GRPC_SERVER_TLS_ENABLED":   "true",
		"GRPC_SERVER_TLS_CERT_FILE": "server.crt",
	})

	suite.ErrorContains(err, "GRPC_SERVER_TLS_ENABLED=true requires GRPC_SERVER_TLS_CERT_FILE and GRPC_SERVER_TLS_KEY_FILE")
}

func (suite *configTestSuite) Test_GivenACAWithoutTLS_WhenTheGrpcServerIsOn_ThenFromEnvFails() {
	err := suite.fromEnvError(map[string]string{
		"GRPC_SERVER_PORT":        "50051",
		"GRPC_SERVER_TLS_ENABLED": "false",
		"GRPC_SERVER_TLS_CA_FILE": "ca.crt",
	})

	suite.ErrorContains(err, "GRPC_SERVER_TLS_CA_FILE (mutual TLS) requires GRPC_SERVER_TLS_ENABLED=true")
}

func (suite *configTestSuite) Test_GivenInvalidGrpcSettings_WhenTheServerIsOff_ThenFromEnvIgnoresThem() {
	cfg := suite.fromEnv(map[string]string{
		"GRPC_SERVER_TLS_ENABLED":          "true",
		"GRPC_SERVER_MAX_RECV_MSG_SIZE_MB": "0",
	})

	suite.False(cfg.GRPC.Enabled(), "an app without gRPC server does not need its settings")
}

func (suite *configTestSuite) Test_GivenNoDatabase_WhenFromEnv_ThenFails() {
	err := suite.fromEnvError(map[string]string{"DATABASE_TYPE": ""})

	suite.ErrorContains(err, "DATABASE_TYPE: required by the auth")
}

func (suite *configTestSuite) Test_GivenNoMailServer_WhenNotInDebugMode_ThenFromEnvFails() {
	err := suite.fromEnvError(map[string]string{"SMTP_HOST": "", "DEBUG_MODE": "false"})

	suite.ErrorContains(err, "SMTP_HOST: required when DEBUG_MODE=false")
}

func (suite *configTestSuite) Test_GivenNoMailServer_WhenInDebugMode_ThenFromEnvSucceeds() {
	cfg := suite.fromEnv(map[string]string{"SMTP_HOST": "", "DEBUG_MODE": "true"})

	suite.Empty(cfg.Smtp.Host, "the emails go to the log")
}

func (suite *configTestSuite) Test_GivenNoTokenSettings_WhenFromEnv_ThenUsesTheDefaults() {
	cfg := suite.fromEnv(nil)

	suite.Equal(Token{
		AccessTTL:         DefaultTokenTTL,
		RefreshTTL:        DefaultRefreshTokenTTL,
		ActivationTTL:     DefaultTokenTTL,
		ForgotPasswordTTL: DefaultTokenTTL,
		CleanupInterval:   DefaultTokenCleanupInterval,
		CleanupRetention:  DefaultTokenCleanupRetention,
		CleanupTimeout:    DefaultTokenCleanupTimeout,
		CleanupBatchSize:  DefaultTokenCleanupBatchSize,
	}, cfg.Token)
	suite.Equal(time.Hour, DefaultTokenCleanupInterval)
	suite.Equal(30*time.Second, DefaultTokenCleanupTimeout)
	suite.Equal(1000, DefaultTokenCleanupBatchSize)
	suite.Equal(authcookie.RefreshToken{
		Transport: authcookie.TransportBody,
		Secure:    true,
		Persist:   true,
		MaxAge:    DefaultRefreshTokenTTL,
		SameSite:  http.SameSiteStrictMode,
	}, cfg.RefreshCookie)
}

func (suite *configTestSuite) Test_GivenTokenSettings_WhenFromEnv_ThenReadsThem() {
	cfg := suite.fromEnv(map[string]string{
		"ACCESS_TOKEN_TTL":          "1m",
		"REFRESH_TOKEN_TTL":         "2h",
		"ACTIVATION_TOKEN_TTL":      "3m",
		"FORGOT_PASSWORD_TOKEN_TTL": "4m",
		"TOKEN_CLEANUP_INTERVAL":    "5h",
		"TOKEN_CLEANUP_RETENTION":   "6h",
		"TOKEN_CLEANUP_TIMEOUT":     "7s",
		"TOKEN_CLEANUP_BATCH_SIZE":  "8",
	})

	suite.Equal(Token{
		AccessTTL:         time.Minute,
		RefreshTTL:        2 * time.Hour,
		ActivationTTL:     3 * time.Minute,
		ForgotPasswordTTL: 4 * time.Minute,
		CleanupInterval:   5 * time.Hour,
		CleanupRetention:  6 * time.Hour,
		CleanupTimeout:    7 * time.Second,
		CleanupBatchSize:  8,
	}, cfg.Token)
	suite.Equal(2*time.Hour, cfg.RefreshCookie.MaxAge, "the cookie lives as long as the refresh token")
}

func (suite *configTestSuite) Test_GivenInvalidTokenCleanupSettings_WhenFromEnv_ThenFailsNamingTheVariable() {
	cases := map[string]struct{ key, value, want string }{
		"zero interval":  {"TOKEN_CLEANUP_INTERVAL", "0s", "TOKEN_CLEANUP_INTERVAL: must be positive"},
		"zero timeout":   {"TOKEN_CLEANUP_TIMEOUT", "0s", "TOKEN_CLEANUP_TIMEOUT: must be positive"},
		"negative batch": {"TOKEN_CLEANUP_BATCH_SIZE", "-1", "TOKEN_CLEANUP_BATCH_SIZE: must be positive"},
		"zero batch":     {"TOKEN_CLEANUP_BATCH_SIZE", "0", "TOKEN_CLEANUP_BATCH_SIZE: must be positive"},
		"bad batch":      {"TOKEN_CLEANUP_BATCH_SIZE", "many", "TOKEN_CLEANUP_BATCH_SIZE"},
	}

	for name, tc := range cases {
		err := suite.fromEnvError(map[string]string{tc.key: tc.value})

		suite.ErrorContains(err, tc.want, name)
	}
}

func (suite *configTestSuite) Test_GivenNoPasswordHashSettings_WhenFromEnv_ThenHalfOfGOMAXPROCSWaitingASecond() {
	for _, value := range []string{"", "0"} {
		cfg := suite.fromEnv(map[string]string{"PASSWORD_HASH_CONCURRENCY": value})

		suite.Equal(PasswordHash{Concurrency: max(1, runtime.GOMAXPROCS(0)/2), Wait: time.Second}, cfg.PasswordHash, "%q", value)
	}
}

func (suite *configTestSuite) Test_GivenGOMAXPROCS_WhenDefaultPasswordHashConcurrency_ThenHalfOfItAtLeastOne() {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	for procs, want := range map[int]int{1: 1, 2: 1, 3: 1, 4: 2, 9: 4} {
		runtime.GOMAXPROCS(procs)

		suite.Equal(want, DefaultPasswordHashConcurrency(), "GOMAXPROCS %d", procs)
	}
}

func (suite *configTestSuite) Test_GivenPasswordHashSettings_WhenFromEnv_ThenReadsThem() {
	cfg := suite.fromEnv(map[string]string{"PASSWORD_HASH_CONCURRENCY": "3", "PASSWORD_HASH_WAIT": "250ms"})

	suite.Equal(PasswordHash{Concurrency: 3, Wait: 250 * time.Millisecond}, cfg.PasswordHash)
}

func (suite *configTestSuite) Test_GivenInvalidPasswordHashSettings_WhenFromEnv_ThenFailsNamingTheVariable() {
	for _, tc := range []struct{ concurrency, wait, err string }{
		{"-1", "1s", "PASSWORD_HASH_CONCURRENCY: must not be negative"},
		{"two", "1s", "PASSWORD_HASH_CONCURRENCY"},
		{"2", "-1s", "PASSWORD_HASH_WAIT: must not be negative"},
	} {
		err := suite.fromEnvError(map[string]string{"PASSWORD_HASH_CONCURRENCY": tc.concurrency, "PASSWORD_HASH_WAIT": tc.wait})

		suite.ErrorContains(err, tc.err)
	}
}

func (suite *configTestSuite) Test_GivenNoRateLimitSettings_WhenFromEnv_ThenTheLimitIsOnWithTheDefaults() {
	cfg := suite.fromEnv(nil)

	suite.Equal(RateLimit{
		Enabled:          true,
		AuthPerIP:        DefaultRateLimitAuthPerIP,
		LoginPerAccount:  DefaultRateLimitLoginPerAccount,
		EmailsPerAddress: DefaultRateLimitEmailsPerAddress,
		BreakerFailures:  ratelimit.DefaultBreakerFailures,
		BreakerCooldown:  ratelimit.DefaultBreakerCooldown,
	}, cfg.RateLimit)
	suite.Equal(ratelimit.Limit{Requests: 20, Period: time.Minute}, DefaultRateLimitAuthPerIP)
	suite.Equal(ratelimit.Limit{Requests: 5, Period: 15 * time.Minute}, DefaultRateLimitLoginPerAccount)
	suite.Equal(ratelimit.Limit{Requests: 3, Period: time.Hour}, DefaultRateLimitEmailsPerAddress)
}

func (suite *configTestSuite) Test_GivenRateLimitSettings_WhenFromEnv_ThenReadsThem() {
	cfg := suite.fromEnv(map[string]string{
		"RATE_LIMIT_ENABLED":            "false",
		"RATE_LIMIT_AUTH_PER_IP":        "5/30s",
		"RATE_LIMIT_LOGIN_PER_ACCOUNT":  "10/1h",
		"RATE_LIMIT_EMAILS_PER_ADDRESS": "2/10m",
		"RATE_LIMIT_BREAKER_FAILURES":   "4",
		"RATE_LIMIT_BREAKER_COOLDOWN":   "1m",
	})

	suite.Equal(RateLimit{
		Enabled:          false,
		AuthPerIP:        ratelimit.Limit{Requests: 5, Period: 30 * time.Second},
		LoginPerAccount:  ratelimit.Limit{Requests: 10, Period: time.Hour},
		EmailsPerAddress: ratelimit.Limit{Requests: 2, Period: 10 * time.Minute},
		BreakerFailures:  4,
		BreakerCooldown:  time.Minute,
	}, cfg.RateLimit)
}

func (suite *configTestSuite) Test_GivenTheRateLimitOnWithoutRedis_WhenFromEnv_ThenFails() {
	err := suite.fromEnvError(map[string]string{"REDIS_HOST": ""})

	suite.ErrorContains(err, "RATE_LIMIT_ENABLED=true requires REDIS_HOST")
}

func (suite *configTestSuite) Test_GivenTheRateLimitOff_WhenFromEnvWithoutRedis_ThenSucceeds() {
	cfg := suite.fromEnv(map[string]string{"REDIS_HOST": "", "RATE_LIMIT_ENABLED": "false"})

	suite.False(cfg.RateLimit.Enabled)
}

func (suite *configTestSuite) Test_GivenInvalidRateLimitSettings_WhenFromEnv_ThenReportsEveryOne() {
	err := suite.fromEnvError(map[string]string{
		"RATE_LIMIT_ENABLED":            "maybe",
		"RATE_LIMIT_AUTH_PER_IP":        "20 a minute",
		"RATE_LIMIT_LOGIN_PER_ACCOUNT":  "0/15m",
		"RATE_LIMIT_EMAILS_PER_ADDRESS": "3/forever",
	})

	suite.ErrorContains(err, "RATE_LIMIT_ENABLED: invalid boolean")
	suite.ErrorContains(err, `RATE_LIMIT_AUTH_PER_IP: invalid rate limit "20 a minute", want <requests>/<period>`)
	suite.ErrorContains(err, `RATE_LIMIT_LOGIN_PER_ACCOUNT: invalid rate limit "0/15m"`)
	suite.ErrorContains(err, `RATE_LIMIT_EMAILS_PER_ADDRESS: invalid rate limit "3/forever"`)
}

func (suite *configTestSuite) Test_GivenInvalidBreakerSettings_WhenFromEnv_ThenFailsNamingTheVariable() {
	cases := map[string]struct{ key, value, want string }{
		"zero failures":     {"RATE_LIMIT_BREAKER_FAILURES", "0", "RATE_LIMIT_BREAKER_FAILURES: must be positive"},
		"negative failures": {"RATE_LIMIT_BREAKER_FAILURES", "-2", "RATE_LIMIT_BREAKER_FAILURES: must be positive"},
		"zero cooldown":     {"RATE_LIMIT_BREAKER_COOLDOWN", "0s", "RATE_LIMIT_BREAKER_COOLDOWN: must be positive"},
		"bad cooldown":      {"RATE_LIMIT_BREAKER_COOLDOWN", "later", "RATE_LIMIT_BREAKER_COOLDOWN"},
	}

	for name, tc := range cases {
		err := suite.fromEnvError(map[string]string{tc.key: tc.value})

		suite.ErrorContains(err, tc.want, name)
	}
}

func (suite *configTestSuite) Test_GivenCookieSettings_WhenFromEnv_ThenBuildsTheRefreshCookie() {
	cfg := suite.fromEnv(map[string]string{
		"REFRESH_TOKEN_TRANSPORT":  "Both",
		"COOKIE_NAME":              "shop_refresh_token",
		"COOKIE_DOMAIN":            "shop.com",
		"COOKIE_SECURE":            "false",
		"COOKIE_PERSIST":           "false",
		"COOKIE_SAMESITE":          "lax",
		"HTTP_SERVER_CORS_ORIGINS": "HTTP://LOCALHOST:5173/,http://localhost:5173",
	})

	suite.Equal(authcookie.RefreshToken{
		Transport:      authcookie.TransportBoth,
		Name:           "shop_refresh_token",
		Domain:         "shop.com",
		Secure:         false,
		Persist:        false,
		MaxAge:         DefaultRefreshTokenTTL,
		SameSite:       http.SameSiteLaxMode,
		AllowedOrigins: []string{"http://localhost:5173"},
	}, cfg.RefreshCookie)
	suite.Empty(cfg.RefreshCookie.Path, "the engine sets it to the auth routes")
}

func (suite *configTestSuite) Test_GivenInvalidCookieSettings_WhenFromEnv_ThenReportsEveryOne() {
	err := suite.fromEnvError(map[string]string{
		"REFRESH_TOKEN_TRANSPORT":  "header",
		"COOKIE_SAMESITE":          "never",
		"HTTP_SERVER_CORS_ORIGINS": "*",
	})

	suite.ErrorContains(err, "REFRESH_TOKEN_TRANSPORT")
	suite.ErrorContains(err, "COOKIE_SAMESITE")
	suite.ErrorContains(err, "HTTP_SERVER_CORS_ORIGINS")
}

func (suite *configTestSuite) Test_GivenSameSiteNoneWithoutSecure_WhenFromEnv_ThenFails() {
	err := suite.fromEnvError(map[string]string{
		"REFRESH_TOKEN_TRANSPORT": "cookie",
		"COOKIE_SAMESITE":         "none",
		"COOKIE_SECURE":           "false",
	})

	suite.ErrorContains(err, "COOKIE_SECURE=true")
}

func (suite *configTestSuite) Test_GivenNoEnvFile_WhenLoad_ThenTheConfigurationComesFromTheEnvironment() {
	path := filepath.Join(suite.T().TempDir(), ".env")
	suite.setEnv(map[string]string{"HTTP_SERVER_PORT": "9100"}) // as in a container

	cfg, err := Load(path)

	suite.Require().NoError(err)
	suite.Equal("9100", cfg.HTTP.Port)
}

func (suite *configTestSuite) Test_GivenAnEnvFileThatCannotBeRead_WhenLoad_ThenFails() {
	path := suite.T().TempDir() // a folder: it exists, but is no file

	cfg, err := Load(path)

	suite.ErrorContains(err, "loading "+path)
	suite.Nil(cfg)
}

func (suite *configTestSuite) Test_GivenAnEnvFile_WhenLoad_ThenTheEnvironmentOverridesIt() {
	path := filepath.Join(suite.T().TempDir(), ".env")
	suite.Require().NoError(os.WriteFile(path, []byte("HTTP_SERVER_PORT=9000\nAPP_SHUTDOWN_TIMEOUT=1s\n"), 0o600))
	suite.unset("HTTP_SERVER_PORT")     // Load sets it: restored at the end of the test
	suite.unset("APP_SHUTDOWN_TIMEOUT") // set below, as by a container
	suite.setEnv(map[string]string{"APP_SHUTDOWN_TIMEOUT": "2s"})

	cfg, err := Load(path)

	suite.Require().NoError(err)
	suite.Equal("9000", cfg.HTTP.Port, "read from the file")
	suite.Equal(2*time.Second, cfg.ShutdownTimeout, "the environment wins")
}

func (suite *configTestSuite) Test_GivenNoRabbitMQSettings_WhenFromEnv_ThenTheBrokerIsOffWithTheDefaults() {
	cfg := suite.fromEnv(nil)

	suite.Equal(RabbitMQ{
		RelayInterval:    DefaultRelayInterval,
		RelayBatchSize:   DefaultRelayBatchSize,
		OutboxRetention:  DefaultOutboxRetention,
		ConsumerPrefetch: DefaultConsumerPrefetch,
		ConsumerTimeout:  DefaultConsumerTimeout,
		InboxRetention:   DefaultInboxRetention,
		QueueType:        amqpx.Classic,
	}, cfg.RabbitMQ)
}

func (suite *configTestSuite) Test_GivenRabbitMQSettings_WhenFromEnv_ThenReadsThem() {
	cfg := suite.fromEnv(map[string]string{
		"RABBITMQ_URL":               "amqp://app:secret@rabbitmq:5672/shop",
		"RABBITMQ_RELAY_INTERVAL":    "250ms",
		"RABBITMQ_RELAY_BATCH_SIZE":  "500",
		"RABBITMQ_OUTBOX_RETENTION":  "24h",
		"RABBITMQ_CONSUMER_PREFETCH": "3",
		"RABBITMQ_CONSUMER_TIMEOUT":  "2m",
		"RABBITMQ_INBOX_RETENTION":   "720h",
		"RABBITMQ_QUEUE_TYPE":        "quorum",
	})

	suite.Equal(RabbitMQ{
		URL:              "amqp://app:secret@rabbitmq:5672/shop",
		RelayInterval:    250 * time.Millisecond,
		RelayBatchSize:   500,
		OutboxRetention:  24 * time.Hour,
		ConsumerPrefetch: 3,
		ConsumerTimeout:  2 * time.Minute,
		InboxRetention:   720 * time.Hour,
		QueueType:        amqpx.Quorum,
	}, cfg.RabbitMQ)
}

func (suite *configTestSuite) Test_GivenInvalidRabbitMQSettings_WhenFromEnv_ThenReportsEveryOne() {
	err := suite.fromEnvError(map[string]string{
		"RABBITMQ_RELAY_INTERVAL":    "0",
		"RABBITMQ_RELAY_BATCH_SIZE":  "-1",
		"RABBITMQ_OUTBOX_RETENTION":  "-1h",
		"RABBITMQ_CONSUMER_PREFETCH": "0",
		"RABBITMQ_CONSUMER_TIMEOUT":  "0s",
		"RABBITMQ_INBOX_RETENTION":   "0s",
		"RABBITMQ_QUEUE_TYPE":        "stream",
	})

	suite.ErrorContains(err, "RABBITMQ_RELAY_INTERVAL: must be positive")
	suite.ErrorContains(err, "RABBITMQ_RELAY_BATCH_SIZE: must be positive")
	suite.ErrorContains(err, "RABBITMQ_OUTBOX_RETENTION: must be positive")
	suite.ErrorContains(err, "RABBITMQ_CONSUMER_PREFETCH: must be positive")
	suite.ErrorContains(err, "RABBITMQ_CONSUMER_TIMEOUT: must be positive")
	suite.ErrorContains(err, "RABBITMQ_INBOX_RETENTION: must be positive")
	suite.ErrorContains(err, `RABBITMQ_QUEUE_TYPE: unknown queue type "stream" (want classic or quorum)`)
}

// The .env generated with the project must load. It is skipped when the
// project has no .env, such as in a CI job that sets the environment.
func (suite *configTestSuite) Test_GivenTheProjectEnvFile_WhenFromEnv_ThenItLoads() {
	vars, err := godotenv.Read(filepath.Join("..", "..", "..", ".env"))
	if os.IsNotExist(err) {
		suite.T().Skip("the project has no .env")
	}
	suite.Require().NoError(err)

	cfg := suite.fromEnv(vars)

	suite.NotEmpty(cfg.AppName)
}
