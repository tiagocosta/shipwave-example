// Package server runs the app's HTTP and gRPC servers. It is the app's own
// code: change the middlewares, options and logs as the app needs.
package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave/pkg/httpmw"
)

// HTTP is the app's HTTP server.
type HTTP struct {
	// Server is the net/http server, with the settings from .env. Its
	// Handler is the app's router inside the middlewares (see Middlewares):
	// serve it with httptest for end-to-end tests.
	Server *http.Server
	log    *slog.Logger
}

// plainHTTPWarning is logged when the server starts without TLS outside the
// debug mode, with no proxy in front of it that it knows of.
const plainHTTPWarning = "the http server speaks plain HTTP and trusts no proxy: unless a proxy in front of it " +
	"terminates HTTPS, the passwords and tokens travel unencrypted. Set HTTP_SERVER_TLS_ENABLED=true, " +
	"or list the proxy in HTTP_SERVER_TRUSTED_PROXIES"

// NewHTTP creates the HTTP server of handler, the router with the app's
// routes, served inside the middlewares (see Middlewares). It fails on a
// setting the middlewares refuse, such as an invalid trusted proxy, and on a
// TLS certificate it cannot load.
//
// With TLS on (HTTP_SERVER_TLS_ENABLED) it serves HTTPS, TLS 1.2 or later,
// with the certificate read here: restart the app to take a renewed one.
// Off, it serves plain HTTP, for a proxy that terminates HTTPS in front of
// it; outside the debug mode, with no trusted proxy, it warns that nothing
// may be encrypting the traffic. Its logs, and those of net/http, go to log.
func NewHTTP(cfg config.HTTP, debugMode bool, handler http.Handler, log *slog.Logger) (*HTTP, error) {
	mw, err := Middlewares(cfg, log)
	if err != nil {
		return nil, fmt.Errorf("http server: %w", err)
	}

	server := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           mw(handler),
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
		IdleTimeout:       cfg.IdleTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		WriteTimeout:      cfg.WriteTimeout,
	}
	switch {
	case cfg.TLSEnabled:
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("http server: load the TLS certificate: %w", err)
		}
		server.TLSConfig = &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		}
	case !debugMode && len(cfg.TrustedProxies) == 0:
		log.Warn(plainHTTPWarning)
	}

	return &HTTP{Server: server, log: log}, nil
}

// Middlewares returns the middlewares served around the app's router, from
// the outside in:
//
//	client IP (HTTP_SERVER_TRUSTED_PROXIES) → request id → request log →
//	panic recovery → CORS (HTTP_SERVER_CORS_ORIGINS) → router
//
// The client IP comes first, so the log has it, and the router finds it in
// r.RemoteAddr (read it with httpx.ClientIP), with the X-Forwarded-For and
// X-Real-IP headers removed. The request id (X-Request-ID, sent back in the
// response) comes before the log and the recovery, so every record of the
// request carries it as request_id; read it with requestid.From(ctx). The log
// is outside the recovery, so it logs the 500 of a panic. CORS answers the
// preflights before the router. The request log is an info record per request
// ("http request"), or only per failed or slow one (LOG_REQUESTS=failed).
func Middlewares(cfg config.HTTP, log *slog.Logger) (httpmw.Middleware, error) {
	realIP, err := httpmw.RealIP(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	cors, err := httpmw.CORS(cfg.CorsOrigins)
	if err != nil {
		return nil, err
	}

	return httpmw.Chain(realIP, httpmw.RequestID(), httpmw.Logger(log, cfg.LogRequests), httpmw.Recovery(log), cors), nil
}

// Serve listens on the port, with TLS when it is on, and blocks until the
// server stops. It returns nil when the server is stopped by Shutdown (even
// before it started), and the error otherwise, such as a port already in use.
func (s *HTTP) Serve() error {
	var err error
	if s.Server.TLSConfig != nil {
		s.log.Info("http server listening", slog.String("addr", s.Server.Addr), slog.Bool("tls", true))
		// the certificate is in TLSConfig
		err = s.Server.ListenAndServeTLS("", "")
	} else {
		s.log.Info("http server listening", slog.String("addr", s.Server.Addr), slog.Bool("tls", false))
		err = s.Server.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}

// Shutdown stops the server: it waits for the running requests until ctx
// ends, and then closes those left.
func (s *HTTP) Shutdown(ctx context.Context) {
	if err := s.Server.Shutdown(ctx); err != nil {
		s.log.Error("http server forced to shutdown", slog.Any("error", err))
		_ = s.Server.Close()
		return
	}
	s.log.Info("http server exited cleanly")
}
