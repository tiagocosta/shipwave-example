package config

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tiagocosta/shipwave/pkg/env"
	"github.com/tiagocosta/shipwave/pkg/grpcx"
)

// GRPCClientServicesVar lists the names of the gRPC services the app calls.
const GRPCClientServicesVar = "GRPC_CLIENT_SERVICES"

// Defaults of the settings of each gRPC service the app calls.
const (
	DefaultGRPCClientTLSEnabled       = true
	DefaultGRPCClientTimeout          = 10 * time.Second
	DefaultGRPCClientMaxRecvMsgSizeMB = 4
	DefaultGRPCClientKeepaliveTimeout = 20 * time.Second
)

const grpcClientPrefix = "GRPC_CLIENT_"

// grpcClientSuffixes are the settings of each service, read from
// GRPC_CLIENT_<NAME>_<SUFFIX>.
var grpcClientSuffixes = []string{
	"TARGET", "TLS_ENABLED", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE", "TIMEOUT",
	"MAX_RECV_MSG_SIZE_MB", "KEEPALIVE_TIME", "KEEPALIVE_TIMEOUT", "LOAD_BALANCING",
}

var grpcServiceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// GRPCClient is how the app calls one gRPC service, read from the
// GRPC_CLIENT_<NAME>_* variables. Each service has its own settings: it
// usually belongs to another app, with its own certificates and limits.
type GRPCClient struct {
	// Name is the name in GRPC_CLIENT_SERVICES.
	Name string
	// Prefix is the start of the service's variables, e.g.
	// GRPC_CLIENT_BILLING_API_.
	Prefix string
	// Settings are the connection settings, for grpcx.NewClient.
	Settings grpcx.ClientSettings
}

// GRPCClient returns the settings of the service called name in
// GRPC_CLIENT_SERVICES.
func (c *Config) GRPCClient(name string) (GRPCClient, bool) {
	for _, client := range c.GRPCClients {
		if client.Name == name {
			return client, true
		}
	}
	return GRPCClient{}, false
}

// GRPCClientEnvPrefix returns the start of the variables of the service
// called name: GRPC_CLIENT_ and the name in upper case, with "-" as "_".
func GRPCClientEnvPrefix(name string) string {
	return grpcClientPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "_"
}

func readGRPCClients(r *env.Reader) []GRPCClient {
	var clients []GRPCClient
	prefixes := map[string]string{} // prefix -> name

	for _, name := range r.List(GRPCClientServicesVar) {
		if !grpcServiceNamePattern.MatchString(name) {
			r.Fail("%s: invalid service name %q: use letters, digits, - and _", GRPCClientServicesVar, name)
			continue
		}
		prefix := GRPCClientEnvPrefix(name)
		if other, taken := prefixes[prefix]; taken {
			if other == name {
				r.Fail("%s: service %q listed twice", GRPCClientServicesVar, name)
			} else {
				r.Fail("%s: services %q and %q both use the variables %s*", GRPCClientServicesVar, other, name, prefix)
			}
			continue
		}
		prefixes[prefix] = name
		clients = append(clients, readGRPCClient(r, name, prefix))
	}

	checkGRPCClientVars(r, prefixes)
	return clients
}

func readGRPCClient(r *env.Reader, name, prefix string) GRPCClient {
	v := func(suffix string) string { return prefix + suffix }
	s := grpcx.ClientSettings{
		Target:           env.Get(v("TARGET")),
		TLSEnabled:       r.Bool(v("TLS_ENABLED"), DefaultGRPCClientTLSEnabled),
		TLSCAFile:        env.Get(v("TLS_CA_FILE")),
		TLSCertFile:      env.Get(v("TLS_CERT_FILE")),
		TLSKeyFile:       env.Get(v("TLS_KEY_FILE")),
		Timeout:          r.Duration(v("TIMEOUT"), DefaultGRPCClientTimeout),
		MaxRecvMsgSize:   env.Int(r, v("MAX_RECV_MSG_SIZE_MB"), DefaultGRPCClientMaxRecvMsgSizeMB) << 20,
		KeepaliveTime:    r.Duration(v("KEEPALIVE_TIME"), 0),
		KeepaliveTimeout: r.Duration(v("KEEPALIVE_TIMEOUT"), DefaultGRPCClientKeepaliveTimeout),
		LoadBalancing:    strings.ToLower(r.String(v("LOAD_BALANCING"), grpcx.LoadBalancingRoundRobin)),
	}

	if s.Target == "" {
		r.Fail("%s: required for the service %q", v("TARGET"), name)
	}
	if (s.TLSCertFile == "") != (s.TLSKeyFile == "") {
		r.Fail("%s and %s must be set together", v("TLS_CERT_FILE"), v("TLS_KEY_FILE"))
	}
	if !s.TLSEnabled && (s.TLSCAFile != "" || s.TLSCertFile != "" || s.TLSKeyFile != "") {
		r.Fail("%s, %s and %s require %s=true", v("TLS_CA_FILE"), v("TLS_CERT_FILE"), v("TLS_KEY_FILE"), v("TLS_ENABLED"))
	}
	if s.Timeout < 0 {
		r.Fail("%s: must not be negative, got %s", v("TIMEOUT"), s.Timeout)
	}
	if s.MaxRecvMsgSize <= 0 {
		r.Fail("%s: must be positive, got %d", v("MAX_RECV_MSG_SIZE_MB"), s.MaxRecvMsgSize>>20)
	}
	if s.KeepaliveTime != 0 && s.KeepaliveTime < grpcx.MinClientKeepaliveTime {
		r.Fail("%s: must be 0 (off) or at least %s, got %s", v("KEEPALIVE_TIME"), grpcx.MinClientKeepaliveTime, s.KeepaliveTime)
	}
	if s.KeepaliveTimeout <= 0 {
		r.Fail("%s: must be positive, got %s", v("KEEPALIVE_TIMEOUT"), s.KeepaliveTimeout)
	}
	if s.LoadBalancing != grpcx.LoadBalancingRoundRobin && s.LoadBalancing != grpcx.LoadBalancingPickFirst {
		r.Fail("%s: %q, use %s or %s", v("LOAD_BALANCING"), s.LoadBalancing,
			grpcx.LoadBalancingRoundRobin, grpcx.LoadBalancingPickFirst)
	}

	return GRPCClient{Name: name, Prefix: prefix, Settings: s}
}

// checkGRPCClientVars reports the GRPC_CLIENT_* variables that belong to no
// listed service, such as a typo (GRPC_CLIENT_BILING_TIMEOUT) or a service
// left out of GRPC_CLIENT_SERVICES: ignoring them would leave the service
// with a default (for TLS, the system's CAs) without notice.
func checkGRPCClientVars(r *env.Reader, prefixes map[string]string) {
	var unknown []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, grpcClientPrefix) && key != GRPCClientServicesVar && !isGRPCClientVar(key, prefixes) {
			unknown = append(unknown, key)
		}
	}

	slices.Sort(unknown)
	for _, key := range unknown {
		r.Fail("%s: unknown variable: no service in %s uses it (check the name, and that the service is listed)", key, GRPCClientServicesVar)
	}
}

func isGRPCClientVar(key string, prefixes map[string]string) bool {
	for prefix := range prefixes {
		if suffix, ok := strings.CutPrefix(key, prefix); ok && slices.Contains(grpcClientSuffixes, suffix) {
			return true
		}
	}
	return false
}
