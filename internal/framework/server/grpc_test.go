package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave/pkg/grpcauth"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// echoServiceName is a service written by hand for the tests, as protoc
// would generate it: Echo answers its input, Wait runs until it is canceled
// and Panic panics.
const echoServiceName = "test.Echo"

type echoAPI interface {
	Echo(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
	Wait(grpc.ServerStream) error
	Panic(grpc.ServerStream) error
}

var echoServiceDesc = grpc.ServiceDesc{
	ServiceName: echoServiceName,
	HandlerType: (*echoAPI)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(wrapperspb.StringValue)
			if err := dec(in); err != nil {
				return nil, err
			}
			call := func(ctx context.Context, req any) (any, error) {
				return srv.(echoAPI).Echo(ctx, req.(*wrapperspb.StringValue))
			}
			if interceptor == nil {
				return call(ctx, in)
			}
			return interceptor(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + echoServiceName + "/Echo"}, call)
		},
	}},
	Streams: []grpc.StreamDesc{
		{
			StreamName:    "Wait",
			ServerStreams: true,
			Handler:       func(srv any, stream grpc.ServerStream) error { return srv.(echoAPI).Wait(stream) },
		},
		{
			StreamName:    "Panic",
			ServerStreams: true,
			Handler:       func(srv any, stream grpc.ServerStream) error { return srv.(echoAPI).Panic(stream) },
		},
	},
}

const slowEchoDelay = 300 * time.Millisecond

type echoServer struct {
	// waiting receives a value when a Wait stream starts.
	waiting chan struct{}
}

func (s *echoServer) Echo(_ context.Context, in *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	switch in.GetValue() {
	case "panic":
		panic("boom")
	case "slow":
		time.Sleep(slowEchoDelay)
	}
	return wrapperspb.String("echo: " + in.GetValue()), nil
}

func (s *echoServer) Wait(stream grpc.ServerStream) error {
	s.waiting <- struct{}{}
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (s *echoServer) Panic(grpc.ServerStream) error {
	panic("stream boom")
}

type grpcTestSuite struct {
	suite.Suite
	log  *slog.Logger
	logs *logtest.Recorder
	cfg  config.GRPC
	echo *echoServer
	// echoRule is the auth rule of the echo service.
	echoRule grpcauth.Rule
}

// panicked checks the record of a panic recovered in method.
func (suite *grpcTestSuite) panicked(method, value string) {
	record, ok := suite.logs.Find("grpc panic")
	suite.Require().True(ok, "the panic was logged")
	suite.Equal(slog.LevelError, record.Level)
	suite.Equal(method, record.Attrs["method"])
	suite.Equal(value, record.Attrs["panic"])
	suite.NotEmpty(record.Attrs["stack"])
}

// noErrors checks no record is at error level.
func (suite *grpcTestSuite) noErrors(msgAndArgs ...any) {
	for _, record := range suite.logs.Records() {
		suite.Less(record.Level, slog.LevelError, append([]any{record.Message}, msgAndArgs...)...)
	}
}

func TestGRPCTestSuite(t *testing.T) {
	suite.Run(t, new(grpcTestSuite))
}

func (suite *grpcTestSuite) SetupTest() {
	suite.log, suite.logs = logtest.New()
	suite.cfg = config.GRPC{
		Port:                 freePort(suite.T()),
		MaxRecvMsgSizeMB:     4,
		MaxSendMsgSizeMB:     4,
		MaxConcurrentStreams: 100,
		KeepaliveMinTime:     10 * time.Second,
	}
	suite.echo = &echoServer{waiting: make(chan struct{}, 10)}
	suite.echoRule = grpcauth.Public
}

// authenticate accepts the token "valid", as the app's authenticator does a
// valid access token, adding the user to the log scope, and panics on the
// token "panic".
func (suite *grpcTestSuite) authenticate(ctx context.Context, token string) (context.Context, error) {
	switch token {
	case "valid":
		logx.Add(ctx, slog.Int("user_id", 7))
		return ctx, nil
	case "panic":
		panic("auth boom")
	}
	return nil, status.Error(codes.Unauthenticated, "invalid or expired token")
}

// newGRPC creates the server with the echo service registered, with
// echoRule.
func (suite *grpcTestSuite) newGRPC(opts ...grpc.ServerOption) *GRPC {
	s, err := NewGRPC(suite.cfg, suite.authenticate, suite.log, opts...)
	suite.Require().NoError(err)
	s.Server.RegisterService(&echoServiceDesc, suite.echo)
	s.Auth.Service(echoServiceName, suite.echoRule)
	return s
}

// serve starts s and returns a function that waits for Serve to return. The
// server is stopped at the end of the test.
func (suite *grpcTestSuite) serve(s *GRPC) (wait func() error) {
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	suite.T().Cleanup(s.Server.Stop)

	suite.Require().NoError(waitListening(suite.cfg.Port, done, serverStartTimeout))
	return func() error { return <-done }
}

func (suite *grpcTestSuite) dial() *grpc.ClientConn {
	conn, err := grpc.NewClient("127.0.0.1:"+suite.cfg.Port, grpc.WithTransportCredentials(insecure.NewCredentials()))
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = conn.Close() })
	return conn
}

func echo(conn *grpc.ClientConn, value string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out := new(wrapperspb.StringValue)
	err := conn.Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String(value), out)
	return out.GetValue(), err
}

func (suite *grpcTestSuite) health(conn *grpc.ClientConn, service string) (healthpb.HealthCheckResponse_ServingStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: service})
	return res.GetStatus(), err
}

// openWaitStream opens a Wait stream, which runs until it is canceled, and
// returns once the server is running it.
func (suite *grpcTestSuite) openWaitStream(conn *grpc.ClientConn) grpc.ClientStream {
	ctx, cancel := context.WithCancel(context.Background())
	suite.T().Cleanup(cancel)
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/"+echoServiceName+"/Wait")
	suite.Require().NoError(err)
	suite.Require().NoError(stream.CloseSend())
	select {
	case <-suite.echo.waiting:
	case <-time.After(2 * time.Second):
		suite.FailNow("the Wait stream did not start")
	}
	return stream
}

func (suite *grpcTestSuite) listServices(conn *grpc.ClientConn) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	stream, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	err = stream.Send(&reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{},
	})
	// io.EOF: the server ended the stream, and Recv returns its status
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	res, err := stream.Recv()
	if err != nil {
		return nil, err
	}

	var names []string
	for _, s := range res.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	return names, nil
}

func (suite *grpcTestSuite) Test_GivenAServer_WhenServeAndShutdown_ThenServesUntilShutdown() {
	s := suite.newGRPC()
	wait := suite.serve(s)
	conn := suite.dial()

	got, err := echo(conn, "hi")
	suite.Require().NoError(err)
	suite.Equal("echo: hi", got)
	listening, ok := suite.logs.Find("grpc server listening")
	suite.Require().True(ok)
	suite.Equal(":"+suite.cfg.Port, listening.Attrs["addr"])

	s.Shutdown(context.Background())

	suite.NoError(wait(), "a server stopped by Shutdown is no error")
	suite.Equal(1, suite.logs.Count("grpc server exited cleanly"))
	suite.noErrors()
}

func (suite *grpcTestSuite) Test_GivenAServer_WhenServe_ThenTheHealthServiceReportsEveryService() {
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	server, err := suite.health(conn, "")
	suite.Require().NoError(err)
	suite.Equal(healthpb.HealthCheckResponse_SERVING, server, "the server as a whole")

	echoStatus, err := suite.health(conn, echoServiceName)
	suite.Require().NoError(err)
	suite.Equal(healthpb.HealthCheckResponse_SERVING, echoStatus)

	_, err = suite.health(conn, "test.Unknown")
	suite.Equal(codes.NotFound, status.Code(err))
}

// On the shutdown signal the app drains first: the health checks say
// NOT_SERVING, for every service, while the calls are still served.
func (suite *grpcTestSuite) Test_GivenAServer_WhenDrain_ThenTheHealthIsNotServingAndTheCallsAreStillServed() {
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	s.Drain()

	for _, service := range []string{"", echoServiceName} {
		got, err := suite.health(conn, service)
		suite.Require().NoError(err)
		suite.Equal(healthpb.HealthCheckResponse_NOT_SERVING, got, "service %q", service)
	}
	got, err := echo(conn, "hi")
	suite.Require().NoError(err)
	suite.Equal("echo: hi", got)
}

// Health watchers learn the server is going away before it closes.
func (suite *grpcTestSuite) Test_GivenAHealthWatcher_WhenShutdown_ThenItGetsNotServing() {
	s := suite.newGRPC()
	wait := suite.serve(s)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	watch, err := healthpb.NewHealthClient(suite.dial()).Watch(ctx, &healthpb.HealthCheckRequest{})
	suite.Require().NoError(err)
	first, err := watch.Recv()
	suite.Require().NoError(err)
	suite.Equal(healthpb.HealthCheckResponse_SERVING, first.GetStatus())

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelShutdown()
	go s.Shutdown(shutdownCtx)

	next, err := watch.Recv()
	suite.Require().NoError(err)
	suite.Equal(healthpb.HealthCheckResponse_NOT_SERVING, next.GetStatus())
	suite.NoError(wait())
}

func (suite *grpcTestSuite) Test_GivenNoReflection_WhenListingServices_ThenFails() {
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)

	_, err := suite.listServices(suite.dial())

	suite.Equal(codes.Unimplemented, status.Code(err))
}

func (suite *grpcTestSuite) Test_GivenReflection_WhenListingServices_ThenListsThem() {
	suite.cfg.ReflectionEnabled = true
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)

	services, err := suite.listServices(suite.dial())

	suite.Require().NoError(err)
	suite.Contains(services, echoServiceName)
	suite.Contains(services, healthpb.Health_ServiceDesc.ServiceName)
}

func (suite *grpcTestSuite) Test_GivenAPanicInACall_WhenCalled_ThenAnswersInternalAndKeepsServing() {
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := echo(conn, "panic")

	suite.Equal(codes.Internal, status.Code(err))
	suite.Equal("internal server error", status.Convert(err).Message(), "the panic must not leak")
	suite.panicked("/test.Echo/Echo", "boom")

	got, err := echo(conn, "still up")
	suite.Require().NoError(err, "a panic must not stop the server")
	suite.Equal("echo: still up", got)
}

func (suite *grpcTestSuite) Test_GivenAPanicInAStream_WhenCalled_ThenAnswersInternal() {
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/"+echoServiceName+"/Panic")
	suite.Require().NoError(err)
	suite.Require().NoError(stream.CloseSend())

	err = stream.RecvMsg(new(wrapperspb.StringValue))

	suite.Equal(codes.Internal, status.Code(err))
	suite.panicked("/test.Echo/Panic", "stream boom")
}

func (suite *grpcTestSuite) Test_GivenAppInterceptors_WhenCalled_ThenTheyRunInOrderInsideTheRecovery() {
	var mu sync.Mutex
	var calls []string
	record := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, name)
	}
	s := suite.newGRPC(grpc.ChainUnaryInterceptor(
		func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			record("first")
			return handler(ctx, req)
		},
		func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			record("second")
			if req.(*wrapperspb.StringValue).GetValue() == "deny" {
				panic("interceptor boom")
			}
			return handler(ctx, req)
		},
	))
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := echo(conn, "hi")
	suite.Require().NoError(err)
	_, err = echo(conn, "deny")

	suite.Equal(codes.Internal, status.Code(err), "a panic in an app interceptor is recovered")
	suite.panicked("/test.Echo/Echo", "interceptor boom")
	mu.Lock()
	defer mu.Unlock()
	suite.Equal([]string{"first", "second", "first", "second"}, calls)
}

// Each call gets the request id the client sends, or a new one, and one
// "grpc request" record with it.
func (suite *grpcTestSuite) Test_GivenACallWithARequestID_WhenCalled_ThenTheServiceAndTheLogsHaveIt() {
	var served string
	s := suite.newGRPC(grpc.ChainUnaryInterceptor(
		func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			served, _ = requestid.From(ctx)
			return handler(ctx, req)
		},
	))
	defer s.Shutdown(context.Background())
	suite.serve(s)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, requestid.MetadataKey, "r-1")

	var header metadata.MD
	err := suite.dial().Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String("hi"), new(wrapperspb.StringValue), grpc.Header(&header))

	suite.Require().NoError(err)
	suite.Equal("r-1", served)
	suite.Equal([]string{"r-1"}, header.Get(requestid.MetadataKey), "sent back to the client")
	record, ok := suite.logs.Find("grpc request")
	suite.Require().True(ok)
	suite.Equal(slog.LevelInfo, record.Level)
	suite.Equal("/test.Echo/Echo", record.Attrs["method"])
	suite.Equal("OK", record.Attrs["code"])
	suite.Equal("r-1", record.Attrs["request_id"])
}

// LOG_REQUESTS=failed: the failed calls only.
func (suite *grpcTestSuite) Test_GivenOnlyTheFailedCalls_WhenCalled_ThenOnlyTheFailedOneIsLogged() {
	suite.cfg.LogRequests = logx.Requests{Mode: logx.FailedRequests, Slow: time.Minute}
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := echo(conn, "hi")
	suite.Require().NoError(err)
	_, err = echo(conn, "panic")
	suite.Require().Equal(codes.Internal, status.Code(err))

	var calls []string
	for _, record := range suite.logs.Records() {
		if record.Message == "grpc request" {
			calls = append(calls, record.Attrs["code"].(string))
		}
	}
	suite.Equal([]string{"Internal"}, calls)
}

func (suite *grpcTestSuite) Test_GivenAPanic_WhenCalled_ThenTheRequestLogHasInternal() {
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)

	_, err := echo(suite.dial(), "panic")

	suite.Equal(codes.Internal, status.Code(err))
	record, ok := suite.logs.Find("grpc request")
	suite.Require().True(ok, "the logger is outside the recovery")
	suite.Equal("Internal", record.Attrs["code"])
	panicked, _ := suite.logs.Find("grpc panic")
	suite.Equal(record.Attrs["request_id"], panicked.Attrs["request_id"], "a new id, the same in both")
	suite.Regexp(`^[0-9a-f]{32}$`, record.Attrs["request_id"])
}

func (suite *grpcTestSuite) Test_GivenARunningCall_WhenShutdown_ThenItFinishes() {
	s := suite.newGRPC()
	wait := suite.serve(s)
	conn := suite.dial()

	type result struct {
		got string
		err error
	}
	slow := make(chan result, 1)
	go func() {
		got, err := echo(conn, "slow")
		slow <- result{got, err}
	}()
	time.Sleep(slowEchoDelay / 3) // the call is running

	s.Shutdown(context.Background())

	r := <-slow
	suite.NoError(r.err, "a running call must finish")
	suite.Equal("echo: slow", r.got)
	suite.NoError(wait())
	suite.Equal(1, suite.logs.Count("grpc server exited cleanly"))
}

// A call still running when ctx ends is canceled.
func (suite *grpcTestSuite) Test_GivenALongCall_WhenShutdownTimesOut_ThenItIsCanceled() {
	s := suite.newGRPC()
	wait := suite.serve(s)
	stream := suite.openWaitStream(suite.dial())

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	s.Shutdown(ctx)

	suite.GreaterOrEqual(time.Since(began), 200*time.Millisecond, "it waits for the running call first")
	suite.Less(time.Since(began), 2*time.Second)
	suite.Error(stream.RecvMsg(new(wrapperspb.StringValue)), "the call is canceled")
	suite.NoError(wait())
	suite.Equal(1, suite.logs.Count("grpc server stopped at the shutdown timeout: the calls still running were canceled"))
	suite.Zero(suite.logs.Count("grpc server exited cleanly"))
	suite.noErrors("reaching the timeout is not an error")
}

// The settings reach the server: here, the size of the messages received.
func (suite *grpcTestSuite) Test_GivenAMaxRecvMsgSize_WhenAMessageIsBigger_ThenItIsRefused() {
	suite.cfg.MaxRecvMsgSizeMB = 1
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := echo(conn, strings.Repeat("a", 900*1024))
	suite.NoError(err, "under the limit")

	_, err = echo(conn, strings.Repeat("a", 2*1024*1024))
	suite.Equal(codes.ResourceExhausted, status.Code(err))
}

func (suite *grpcTestSuite) Test_GivenAMaxSendMsgSize_WhenAnAnswerIsBigger_ThenItIsRefused() {
	suite.cfg.MaxRecvMsgSizeMB = 8
	suite.cfg.MaxSendMsgSizeMB = 1
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := echo(conn, strings.Repeat("a", 900*1024))
	suite.NoError(err, "under the limit")

	_, err = echo(conn, strings.Repeat("a", 2*1024*1024))
	suite.Equal(codes.ResourceExhausted, status.Code(err))
}

func (suite *grpcTestSuite) Test_GivenAShutdownServer_WhenServe_ThenReturnsAtOnce() {
	s := suite.newGRPC()
	s.Shutdown(context.Background())

	suite.NoError(s.Serve())
}

func (suite *grpcTestSuite) Test_GivenAPortInUse_WhenServe_ThenFails() {
	lis, err := net.Listen("tcp", ":"+suite.cfg.Port)
	suite.Require().NoError(err)
	defer lis.Close()
	s := suite.newGRPC()

	suite.ErrorContains(s.Serve(), "grpc server")
}

func (suite *grpcTestSuite) Test_GivenAMissingCertificate_WhenNewGRPC_ThenFails() {
	suite.cfg.TLSEnabled = true
	suite.cfg.TLSCertFile = filepath.Join(suite.T().TempDir(), "server.crt")
	suite.cfg.TLSKeyFile = filepath.Join(suite.T().TempDir(), "server.key")

	s, err := NewGRPC(suite.cfg, suite.authenticate, suite.log)

	suite.ErrorContains(err, "grpc server")
	suite.Nil(s)
}

// withToken returns a context of 2 seconds sending the access token.
func withToken(token string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	return metadata.AppendToOutgoingContext(ctx, grpcauth.MetadataKey, "Bearer "+token), cancel
}

func (suite *grpcTestSuite) Test_GivenAServiceWithoutAuthRule_WhenServe_ThenFails() {
	s, err := NewGRPC(suite.cfg, suite.authenticate, suite.log)
	suite.Require().NoError(err)
	s.Server.RegisterService(&echoServiceDesc, suite.echo)

	err = s.Serve()

	suite.EqualError(err, `grpc server: service "test.Echo" has no auth policy: declare it with Policy.Service`)
	suite.Zero(suite.logs.Count("grpc server listening"), "it fails before listening")
}

func (suite *grpcTestSuite) Test_GivenAProtectedService_WhenCalled_ThenOnlyAValidTokenGetsThrough() {
	suite.echoRule = grpcauth.Required
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := echo(conn, "hi")
	suite.Equal(codes.Unauthenticated, status.Code(err), "no token")

	ctx, cancel := withToken("expired")
	defer cancel()
	err = conn.Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String("hi"), new(wrapperspb.StringValue))
	suite.Equal(codes.Unauthenticated, status.Code(err), "a token the authenticator refuses")

	ctx, cancel = withToken("valid")
	defer cancel()
	out := new(wrapperspb.StringValue)
	suite.logs.Reset()
	suite.Require().NoError(conn.Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String("hi"), out))
	suite.Equal("echo: hi", out.GetValue())
	record, ok := suite.logs.Find("grpc request")
	suite.Require().True(ok)
	suite.Equal(int64(7), record.Attrs["user_id"], "the authentication, inside the logger, adds the user to the scope")
}

func (suite *grpcTestSuite) Test_GivenAProtectedStream_WhenOpenedWithoutToken_ThenUnauthenticated() {
	suite.echoRule = grpcauth.Required
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stream, err := suite.dial().NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/"+echoServiceName+"/Wait")
	suite.Require().NoError(err)
	suite.Require().NoError(stream.CloseSend())

	err = stream.RecvMsg(new(wrapperspb.StringValue))

	suite.Equal(codes.Unauthenticated, status.Code(err))
	suite.Empty(suite.echo.waiting, "the stream must not run")
}

// The health checks and the reflection work without a token, even when the
// app's services require one.
func (suite *grpcTestSuite) Test_GivenProtectedServices_WhenCallingHealthAndReflection_ThenTheyArePublic() {
	suite.cfg.ReflectionEnabled = true
	suite.echoRule = grpcauth.Required
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)
	conn := suite.dial()

	_, err := suite.health(conn, echoServiceName)
	suite.NoError(err)
	_, err = suite.listServices(conn)
	suite.NoError(err)
}

// The authentication runs inside the panic recovery.
func (suite *grpcTestSuite) Test_GivenAPanicInTheAuthentication_WhenCalled_ThenAnswersInternal() {
	suite.echoRule = grpcauth.Required
	s := suite.newGRPC()
	defer s.Shutdown(context.Background())
	suite.serve(s)

	ctx, cancel := withToken("panic")
	defer cancel()
	err := suite.dial().Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String("hi"), new(wrapperspb.StringValue))

	suite.Equal(codes.Internal, status.Code(err))
	suite.panicked("/test.Echo/Echo", "auth boom")
}
