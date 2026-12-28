package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"

	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave/pkg/grpcauth"
	"github.com/tiagocosta/shipwave/pkg/grpcx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"
)

// GRPC is the app's gRPC server.
type GRPC struct {
	// Server is the grpc-go server, with the settings from .env. Register the
	// app's services on it before Serve:
	//
	//	pb.RegisterUserServiceServer(app.GRPC.Server, handler)
	Server *grpc.Server
	// Auth is the auth policy of the services: declare the rule of each
	// service registered on Server, as Serve refuses to start with a service
	// that has none:
	//
	//	pb.RegisterUserServiceServer(app.GRPC.Server, handler)
	//	app.GRPC.Auth.Service(pb.UserService_ServiceDesc.ServiceName, grpcauth.Required)
	Auth *grpcauth.Policy
	// health is the standard health service (grpc.health.v1.Health).
	health *health.Server
	addr   string
	log    *slog.Logger
}

// NewGRPC creates the gRPC server with the settings from .env (GRPC_SERVER_*).
// It serves the standard health service, and server reflection when
// GRPC_SERVER_REFLECTION_ENABLED is true.
//
// The calls of the methods that Auth protects are authenticated with
// authenticate, which returns the context the service runs with. The health
// and reflection services are public.
//
// Each call gets a request id (the x-request-id metadata, or a new one) and
// is logged ("grpc request"); then come the panic recovery and the
// authentication. Pass
// the app's interceptors in opts with grpc.ChainUnaryInterceptor and
// grpc.ChainStreamInterceptor, which run them inside these, in order
// (grpc.UnaryInterceptor would run outside them).
func NewGRPC(cfg config.GRPC, authenticate grpcauth.Authenticator, log *slog.Logger, opts ...grpc.ServerOption) (*GRPC, error) {
	policy := grpcauth.NewPolicy()
	options := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(grpcx.RequestIDUnary(), grpcx.LoggerUnary(log, cfg.LogRequests), grpcx.RecoveryUnary(log),
			grpcauth.UnaryServerInterceptor(policy, authenticate)),
		grpc.ChainStreamInterceptor(grpcx.RequestIDStream(), grpcx.LoggerStream(log, cfg.LogRequests), grpcx.RecoveryStream(log),
			grpcauth.StreamServerInterceptor(policy, authenticate)),
		grpc.MaxRecvMsgSize(cfg.MaxRecvMsgSize()),
		grpc.MaxSendMsgSize(cfg.MaxSendMsgSize()),
		grpc.MaxConcurrentStreams(cfg.MaxConcurrentStreams),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle:     cfg.KeepaliveMaxConnIdle,
			MaxConnectionAge:      cfg.KeepaliveMaxConnAge,
			MaxConnectionAgeGrace: cfg.KeepaliveMaxConnGrace,
			Time:                  cfg.KeepaliveTime,
			Timeout:               cfg.KeepaliveTimeout,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             cfg.KeepaliveMinTime,
			PermitWithoutStream: cfg.PermitWithoutStream,
		}),
	}
	if cfg.TLSEnabled {
		creds, err := grpcx.ServerCredentials(cfg.TLSCertFile, cfg.TLSKeyFile, cfg.TLSCAFile)
		if err != nil {
			return nil, fmt.Errorf("grpc server: %w", err)
		}
		options = append(options, grpc.Creds(creds))
	}

	s := &GRPC{
		Server: grpc.NewServer(append(options, opts...)...),
		Auth:   policy,
		health: health.NewServer(),
		addr:   cfg.Addr(),
		log:    log,
	}
	healthpb.RegisterHealthServer(s.Server, s.health)
	if cfg.ReflectionEnabled {
		reflection.Register(s.Server)
	}
	for name := range s.Server.GetServiceInfo() {
		s.Auth.Service(name, grpcauth.Public)
	}
	return s, nil
}

// Serve listens on the port and blocks until the server stops. It first
// reports SERVING to the health checks for every service registered. It
// returns nil when the server is stopped by Shutdown (even before it
// started), and the error otherwise, such as a port already in use or a
// service registered without its rule in Auth.
func (s *GRPC) Serve() error {
	if err := s.Auth.Verify(s.Server); err != nil {
		return fmt.Errorf("grpc server: %w", err)
	}

	for name := range s.Server.GetServiceInfo() {
		if !strings.HasPrefix(name, "grpc.health.") && !strings.HasPrefix(name, "grpc.reflection.") {
			s.health.SetServingStatus(name, healthpb.HealthCheckResponse_SERVING)
		}
	}

	lis, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("grpc server: %w", err)
	}

	s.log.Info("grpc server listening", slog.String("addr", s.addr))
	if err := s.Server.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("grpc server: %w", err)
	}
	return nil
}

// Drain reports NOT_SERVING to the health checks, for every service, while
// the calls are still served: the clients that check the health stop
// sending new ones before Shutdown.
func (s *GRPC) Drain() {
	s.health.Shutdown()
}

// Shutdown stops the server. It reports NOT_SERVING to the health checks
// (see Drain), then waits for the running calls until ctx ends and cancels
// those left.
func (s *GRPC) Shutdown(ctx context.Context) {
	s.Drain()

	done := make(chan struct{})
	go func() {
		s.Server.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		s.log.Info("grpc server exited cleanly")
	case <-ctx.Done():
		s.Server.Stop()
		<-done
		// Not an error: long-lived streams (such as health Watch) only end here.
		s.log.Info("grpc server stopped at the shutdown timeout: the calls still running were canceled")
	}
}
