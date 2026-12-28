package server

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

type httpTestSuite struct {
	suite.Suite
	log    *slog.Logger
	logs   *logtest.Recorder
	cfg    config.HTTP
	server *HTTP
}

func TestHTTPTestSuite(t *testing.T) {
	suite.Run(t, new(httpTestSuite))
}

func (suite *httpTestSuite) SetupTest() {
	suite.log, suite.logs = logtest.New()
	suite.cfg = config.HTTP{
		Port:              freePort(suite.T()),
		IdleTimeout:       time.Minute,
		ReadTimeout:       time.Minute,
		ReadHeaderTimeout: time.Minute,
		WriteTimeout:      time.Minute,
	}
	suite.server = nil
}

// TearDownTest stops the server a test left running.
func (suite *httpTestSuite) TearDownTest() {
	if suite.server != nil {
		_ = suite.server.Server.Close()
	}
}

// freePort returns a TCP port no one listens on.
func freePort(t *testing.T) string {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	return fmt.Sprint(lis.Addr().(*net.TCPAddr).Port)
}

// serverStartTimeout is how long a test waits for its server to accept
// connections: long enough for a busy machine, such as one running many test
// packages at once.
const serverStartTimeout = 10 * time.Second

// waitListening waits until a server accepts connections on port. done gets
// what its Serve returns: if Serve returns first, waitListening returns at
// once with that error, so a port taken between freePort and Serve shows up
// as such and not as a slow start.
func waitListening(port string, done <-chan error, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the server did not start in %s", timeout)
		}
		select {
		case err := <-done:
			return fmt.Errorf("the server stopped before accepting connections: %w", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (suite *httpTestSuite) newHTTP(debugMode bool, handler http.Handler) *HTTP {
	s, err := NewHTTP(suite.cfg, debugMode, handler, suite.log)
	suite.Require().NoError(err)
	suite.server = s
	return s
}

// serve starts the server and waits until it accepts connections. The
// channel gets what Serve returns.
func (suite *httpTestSuite) serve(s *HTTP) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()

	suite.Require().NoError(waitListening(suite.cfg.Port, done, serverStartTimeout))
	return done
}

func (suite *httpTestSuite) Test_GivenAServerListening_WhenWaitListening_ThenItReturns() {
	lis, err := net.Listen("tcp", "127.0.0.1:"+suite.cfg.Port)
	suite.Require().NoError(err)
	defer lis.Close()

	suite.NoError(waitListening(suite.cfg.Port, make(chan error), time.Second))
}

func (suite *httpTestSuite) Test_GivenThePortIsTaken_WhenWaitListening_ThenItFailsAtOnceWithTheErrorOfServe() {
	lis, err := net.Listen("tcp", ":"+suite.cfg.Port)
	suite.Require().NoError(err)
	defer lis.Close()
	s := suite.newHTTP(false, http.NotFoundHandler())
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	began := time.Now()

	// nothing listens on another free port: only Serve can end the wait
	err = waitListening(freePort(suite.T()), done, serverStartTimeout)

	suite.ErrorContains(err, "the server stopped before accepting connections: http server")
	suite.Less(time.Since(began), time.Second, "it does not wait for the timeout")
}

func (suite *httpTestSuite) Test_GivenNoServerStarts_WhenWaitListening_ThenItFailsAfterTheTimeout() {
	began := time.Now()

	err := waitListening(freePort(suite.T()), make(chan error), 500*time.Millisecond)

	suite.EqualError(err, "the server did not start in 500ms")
	took := time.Since(began)
	suite.GreaterOrEqual(took, 500*time.Millisecond)
	suite.Less(took, 900*time.Millisecond, "it gives up at the timeout")
}

func (suite *httpTestSuite) Test_GivenTheSettings_WhenNewHTTP_ThenTheServerUsesThem() {
	suite.cfg = config.HTTP{
		Port:              "8080",
		IdleTimeout:       11 * time.Second,
		ReadTimeout:       12 * time.Second,
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      14 * time.Second,
	}
	s, err := NewHTTP(suite.cfg, true, http.NotFoundHandler(), suite.log)

	suite.Require().NoError(err)
	suite.Equal(":8080", s.Server.Addr)
	suite.Equal(11*time.Second, s.Server.IdleTimeout)
	suite.Equal(12*time.Second, s.Server.ReadTimeout)
	suite.Equal(3*time.Second, s.Server.ReadHeaderTimeout)
	suite.Equal(14*time.Second, s.Server.WriteTimeout)
	s.Server.ErrorLog.Print("http: TLS handshake error")
	suite.Equal([]logtest.Record{{Level: slog.LevelError, Message: "http: TLS handshake error", Attrs: map[string]any{}}},
		suite.logs.Records(), "the errors of net/http go to the app's logger")
}

func (suite *httpTestSuite) Test_GivenAnInvalidTrustedProxy_WhenNewHTTP_ThenFails() {
	suite.cfg.TrustedProxies = []string{"not-an-ip"}

	s, err := NewHTTP(suite.cfg, false, http.NotFoundHandler(), slog.New(slog.DiscardHandler))

	suite.ErrorContains(err, "http server")
	suite.Nil(s)
}

func (suite *httpTestSuite) Test_GivenAnInvalidCorsOrigin_WhenNewHTTP_ThenFails() {
	suite.cfg.CorsOrigins = []string{"*"}

	s, err := NewHTTP(suite.cfg, false, http.NotFoundHandler(), slog.New(slog.DiscardHandler))

	suite.Error(err)
	suite.Nil(s)
}

// The handler sees the client IP from the trusted proxy, and its panics
// become a 500.
func (suite *httpTestSuite) Test_GivenATrustedProxy_WhenARequestComes_ThenTheHandlerSeesTheClientIP() {
	suite.cfg.TrustedProxies = []string{"192.0.2.1"}
	var remoteAddr, forwarded string
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteAddr, forwarded = r.RemoteAddr, r.Header.Get("X-Forwarded-For")
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	s.Server.Handler.ServeHTTP(httptest.NewRecorder(), req)

	suite.True(strings.HasPrefix(remoteAddr, "203.0.113.7"), remoteAddr)
	suite.Empty(forwarded, "the header is removed")
}

func (suite *httpTestSuite) Test_GivenAPanic_WhenARequestComes_ThenAnswers500AndLogsIt() {
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))

	rec := httptest.NewRecorder()
	s.Server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	suite.Equal(http.StatusInternalServerError, rec.Code)
	panicked, ok := suite.logs.Find("http panic")
	suite.Require().True(ok)
	suite.Equal("boom", panicked.Attrs["panic"])
}

func (suite *httpTestSuite) Test_GivenACorsOrigin_WhenAPreflightComes_ThenItIsAnsweredBeforeTheHandler() {
	suite.cfg.CorsOrigins = []string{"http://localhost:5173"}
	called := false
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodOptions, "/api", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	rec := httptest.NewRecorder()
	s.Server.Handler.ServeHTTP(rec, req)

	suite.Equal("http://localhost:5173", rec.Header().Get("Access-Control-Allow-Origin"))
	suite.False(called)
}

// Every request is logged, in and outside the debug mode.
func (suite *httpTestSuite) Test_GivenEitherMode_WhenARequestComes_ThenItIsLogged() {
	for _, debugMode := range []bool{true, false} {
		suite.SetupTest()
		suite.cfg.TrustedProxies = []string{"10.0.0.1"} // no plain HTTP warning
		s := suite.newHTTP(debugMode, http.NotFoundHandler())

		s.Server.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/logged", nil))

		records := suite.logs.Records()
		suite.Require().Len(records, 1, "debug mode %v", debugMode)
		suite.Equal(slog.LevelInfo, records[0].Level)
		suite.Equal("http request", records[0].Message)
		suite.Equal("/logged", records[0].Attrs["path"])
		suite.Equal(int64(http.StatusNotFound), records[0].Attrs["status"])
	}
}

// LOG_REQUESTS=failed: the failed requests only.
func (suite *httpTestSuite) Test_GivenOnlyTheFailedRequests_WhenRequestsCome_ThenOnlyTheFailedOneIsLogged() {
	suite.cfg.TrustedProxies = []string{"10.0.0.1"} // no plain HTTP warning
	suite.cfg.LogRequests = logx.Requests{Mode: logx.FailedRequests, Slow: time.Minute}
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/failed" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))

	for _, path := range []string{"/fine", "/failed"} {
		s.Server.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	records := suite.logs.Records()
	suite.Require().Len(records, 1)
	suite.Equal("/failed", records[0].Attrs["path"])
}

// Each request has an id, sent back in X-Request-ID, that its records carry.
func (suite *httpTestSuite) Test_GivenARequest_WhenServed_ThenItHasAnIdInTheResponseAndTheLogs() {
	suite.cfg.TrustedProxies = []string{"10.0.0.1"} // no plain HTTP warning
	var seen string
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = requestid.From(r.Context())
		panic("boom")
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-ID", "from-the-proxy-1")
	s.Server.Handler.ServeHTTP(rec, req)

	suite.Equal("from-the-proxy-1", rec.Header().Get("X-Request-ID"))
	suite.Equal("from-the-proxy-1", seen)
	suite.Equal([]string{"http panic", "http request"}, suite.logs.Messages())
	for _, record := range suite.logs.Records() {
		suite.Equal("from-the-proxy-1", record.Attrs["request_id"], record.Message)
	}
}

// The request log is outside the recovery: it logs the 500 of a panic.
func (suite *httpTestSuite) Test_GivenAHandlerPanic_WhenARequestComes_ThenThe500IsLogged() {
	s := suite.newHTTP(true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))

	s.Server.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/panic", nil))

	request, ok := suite.logs.Find("http request")
	suite.Require().True(ok)
	suite.Equal(int64(http.StatusInternalServerError), request.Attrs["status"])
}

// listening checks the record of Serve.
func (suite *httpTestSuite) listening(tls bool) {
	record, ok := suite.logs.Find("http server listening")
	suite.Require().True(ok)
	suite.Equal(slog.LevelInfo, record.Level)
	suite.Equal(map[string]any{"addr": ":" + suite.cfg.Port, "tls": tls}, record.Attrs)
}

func (suite *httpTestSuite) Test_GivenAServer_WhenServeAndShutdown_ThenServesUntilShutdown() {
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello")
	}))
	done := suite.serve(s)

	res, err := http.Get("http://127.0.0.1:" + suite.cfg.Port + "/")
	suite.Require().NoError(err)
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	suite.Equal("hello", string(body))
	suite.listening(false)

	s.Shutdown(context.Background())

	suite.NoError(<-done, "a server stopped by Shutdown is no error")
	exited, ok := suite.logs.Find("http server exited cleanly")
	suite.Require().True(ok)
	suite.Equal(slog.LevelInfo, exited.Level)
	for _, record := range suite.logs.Records() {
		suite.Less(record.Level, slog.LevelError, record.Message)
	}
}

func (suite *httpTestSuite) Test_GivenAShutdownServer_WhenServe_ThenReturnsAtOnce() {
	s := suite.newHTTP(false, http.NotFoundHandler())
	s.Shutdown(context.Background())

	suite.NoError(s.Serve())
}

func (suite *httpTestSuite) Test_GivenAPortInUse_WhenServe_ThenFails() {
	lis, err := net.Listen("tcp", ":"+suite.cfg.Port)
	suite.Require().NoError(err)
	defer lis.Close()
	s := suite.newHTTP(false, http.NotFoundHandler())

	suite.ErrorContains(s.Serve(), "http server")
}

// A request running at the end of the shutdown timeout is closed: Shutdown
// does not wait for it.
func (suite *httpTestSuite) Test_GivenARunningRequest_WhenShutdownTimesOut_ThenClosesIt() {
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
	}))
	done := suite.serve(s)

	requestErr := make(chan error, 1)
	go func() {
		res, err := http.Get("http://127.0.0.1:" + suite.cfg.Port + "/slow")
		if err == nil {
			_ = res.Body.Close()
		}
		requestErr <- err
	}()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	s.Shutdown(ctx)

	suite.GreaterOrEqual(time.Since(began), 200*time.Millisecond, "it waits for the running request first")
	suite.Less(time.Since(began), 2*time.Second)
	forced, ok := suite.logs.Find("http server forced to shutdown")
	suite.Require().True(ok)
	suite.Equal(slog.LevelError, forced.Level)
	suite.ErrorIs(forced.Attrs["error"].(error), context.DeadlineExceeded)
	suite.Error(<-requestErr, "the connection of the request is closed")
	suite.NoError(<-done)
}

// A client sending its headers slowly (slowloris) is cut at
// HTTP_SERVER_READ_HEADER_TIMEOUT, not at HTTP_SERVER_READ_TIMEOUT.
func (suite *httpTestSuite) Test_GivenASlowClient_WhenTheHeadersTimeOut_ThenTheConnectionIsClosed() {
	suite.cfg.ReadTimeout = 30 * time.Second
	suite.cfg.ReadHeaderTimeout = 200 * time.Millisecond
	s := suite.newHTTP(false, http.NotFoundHandler())
	done := suite.serve(s)
	defer func() {
		s.Shutdown(context.Background())
		suite.NoError(<-done)
	}()

	conn, err := net.Dial("tcp", "127.0.0.1:"+suite.cfg.Port)
	suite.Require().NoError(err)
	defer conn.Close()
	_, err = fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: localhost\r\n") // the headers never end
	suite.Require().NoError(err)

	began := time.Now()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = io.ReadAll(bufio.NewReader(conn))

	suite.NoError(err, "the server closed the connection")
	suite.Less(time.Since(began), 3*time.Second)
}

// writeCertificate writes a self-signed certificate of 127.0.0.1, and its
// key, to PEM files, and gives the pool a client trusts it with.
func writeCertificate(t *testing.T) (certFile, keyFile string, pool *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return certFile, keyFile, pool
}

// withTLS turns TLS on, with a new certificate, and gives a client that
// trusts it.
func (suite *httpTestSuite) withTLS(maxVersion uint16) *http.Client {
	certFile, keyFile, pool := writeCertificate(suite.T())
	suite.cfg.TLSEnabled, suite.cfg.TLSCertFile, suite.cfg.TLSKeyFile = true, certFile, keyFile
	transport := &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: pool, MaxVersion: maxVersion},
		ForceAttemptHTTP2: true,
	}
	suite.T().Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

func (suite *httpTestSuite) Test_GivenTLS_WhenARequestComes_ThenItIsServedOverHTTPS() {
	client := suite.withTLS(0)
	s := suite.newHTTP(false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello")
	}))
	done := suite.serve(s)

	res, err := client.Get("https://127.0.0.1:" + suite.cfg.Port + "/")
	suite.Require().NoError(err)
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	suite.Equal("hello", string(body))
	suite.Require().NotNil(res.TLS)
	suite.GreaterOrEqual(res.TLS.Version, uint16(tls.VersionTLS12))
	suite.Equal(2, res.ProtoMajor, "HTTP/2 stays on")
	suite.listening(true)
	suite.Zero(suite.logs.Count(plainHTTPWarning))

	s.Shutdown(context.Background())
	suite.NoError(<-done)
}

func (suite *httpTestSuite) Test_GivenTLS_WhenAPlainHTTPRequestComes_ThenItIsRefused() {
	suite.withTLS(0)
	s := suite.newHTTP(false, http.NotFoundHandler())
	suite.serve(s)

	res, err := http.Get("http://127.0.0.1:" + suite.cfg.Port + "/")

	suite.Require().NoError(err)
	_ = res.Body.Close()
	suite.Equal(http.StatusBadRequest, res.StatusCode, "the request never reaches the handler in clear text")
}

func (suite *httpTestSuite) Test_GivenTLS_WhenAClientOffersOnlyTLS11_ThenTheHandshakeFails() {
	client := suite.withTLS(tls.VersionTLS11)
	s := suite.newHTTP(false, http.NotFoundHandler())
	suite.serve(s)

	_, err := client.Get("https://127.0.0.1:" + suite.cfg.Port + "/")

	suite.Error(err, "TLS 1.2 or later")
	// asked for, not left to Go's default, which GODEBUG can lower
	suite.Equal(uint16(tls.VersionTLS12), s.Server.TLSConfig.MinVersion)
}

func (suite *httpTestSuite) Test_GivenAMissingCertificate_WhenNewHTTP_ThenFails() {
	suite.cfg.TLSEnabled = true
	suite.cfg.TLSCertFile = filepath.Join(suite.T().TempDir(), "missing.pem")
	suite.cfg.TLSKeyFile = suite.cfg.TLSCertFile

	s, err := NewHTTP(suite.cfg, false, http.NotFoundHandler(), slog.New(slog.DiscardHandler))

	suite.Nil(s)
	suite.ErrorContains(err, "http server: load the TLS certificate")
}

// Outside the debug mode, plain HTTP with no trusted proxy may be traffic no
// one encrypts: the server warns, once, when it is created.
func (suite *httpTestSuite) Test_GivenPlainHTTPWithoutAProxy_WhenNewHTTP_ThenItWarns() {
	suite.newHTTP(false, http.NotFoundHandler())

	suite.Equal([]logtest.Record{{Level: slog.LevelWarn, Message: plainHTTPWarning, Attrs: map[string]any{}}},
		suite.logs.Records())
	suite.Contains(plainHTTPWarning, "HTTP_SERVER_TLS_ENABLED=true")
	suite.Contains(plainHTTPWarning, "HTTP_SERVER_TRUSTED_PROXIES")
}

func (suite *httpTestSuite) Test_GivenAProxyTLSOrTheDebugMode_WhenNewHTTP_ThenItDoesNotWarn() {
	for name, setup := range map[string]func() bool{
		"a trusted proxy": func() bool { suite.cfg.TrustedProxies = []string{"10.0.0.1"}; return false },
		"TLS":             func() bool { suite.withTLS(0); return false },
		"debug mode":      func() bool { return true },
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			debugMode := setup()

			suite.newHTTP(debugMode, http.NotFoundHandler())

			suite.Empty(suite.logs.Records())
		})
	}
}
