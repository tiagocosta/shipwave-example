package config

import (
	"time"

	"github.com/tiagocosta/shipwave/pkg/grpcx"
)

func (suite *configTestSuite) Test_GivenNoGrpcClients_WhenFromEnv_ThenThereAreNone() {
	cfg := suite.fromEnv(nil)

	suite.Empty(cfg.GRPCClients)
	_, ok := cfg.GRPCClient("billing")
	suite.False(ok)
}

func (suite *configTestSuite) Test_GivenAGrpcClientTarget_WhenFromEnv_ThenUsesTheDefaults() {
	cfg := suite.fromEnv(map[string]string{
		"GRPC_CLIENT_SERVICES":       "billing",
		"GRPC_CLIENT_BILLING_TARGET": "dns:///billing-service:50051",
	})

	client, ok := cfg.GRPCClient("billing")
	suite.Require().True(ok)
	suite.Equal(GRPCClient{
		Name:   "billing",
		Prefix: "GRPC_CLIENT_BILLING_",
		Settings: grpcx.ClientSettings{
			Target:           "dns:///billing-service:50051",
			TLSEnabled:       true,
			Timeout:          10 * time.Second,
			MaxRecvMsgSize:   4 << 20,
			KeepaliveTimeout: 20 * time.Second,
			LoadBalancing:    grpcx.LoadBalancingRoundRobin,
		},
	}, client)
}

// Each service reads only its own variables: nothing leaks to the other.
func (suite *configTestSuite) Test_GivenTwoGrpcClients_WhenFromEnv_ThenEachHasItsOwnSettings() {
	cfg := suite.fromEnv(map[string]string{
		"GRPC_CLIENT_SERVICES":                   " billing-api , auth ",
		"GRPC_CLIENT_BILLING_API_TARGET":         "dns:///billing:50051",
		"GRPC_CLIENT_BILLING_API_TLS_CA_FILE":    "certs/billing-ca.crt",
		"GRPC_CLIENT_BILLING_API_TIMEOUT":        "30s",
		"GRPC_CLIENT_BILLING_API_LOAD_BALANCING": "PICK_FIRST",
		"GRPC_CLIENT_AUTH_TARGET":                "auth.internal:443",
		"GRPC_CLIENT_AUTH_TLS_ENABLED":           "true",
		"GRPC_CLIENT_AUTH_TLS_CA_FILE":           "certs/internal-ca.crt",
		"GRPC_CLIENT_AUTH_TLS_CERT_FILE":         "certs/me.crt",
		"GRPC_CLIENT_AUTH_TLS_KEY_FILE":          "certs/me.key",
		"GRPC_CLIENT_AUTH_TIMEOUT":               "0",
		"GRPC_CLIENT_AUTH_MAX_RECV_MSG_SIZE_MB":  "16",
		"GRPC_CLIENT_AUTH_KEEPALIVE_TIME":        "30s",
		"GRPC_CLIENT_AUTH_KEEPALIVE_TIMEOUT":     "5s",
	})

	suite.Require().Len(cfg.GRPCClients, 2)
	suite.Equal("billing-api", cfg.GRPCClients[0].Name, "in the order of GRPC_CLIENT_SERVICES")
	suite.Equal(GRPCClient{
		Name:   "billing-api",
		Prefix: "GRPC_CLIENT_BILLING_API_",
		Settings: grpcx.ClientSettings{
			Target:           "dns:///billing:50051",
			TLSEnabled:       true,
			TLSCAFile:        "certs/billing-ca.crt",
			Timeout:          30 * time.Second,
			MaxRecvMsgSize:   4 << 20,
			KeepaliveTimeout: 20 * time.Second,
			LoadBalancing:    grpcx.LoadBalancingPickFirst,
		},
	}, cfg.GRPCClients[0])
	suite.Equal(GRPCClient{
		Name:   "auth",
		Prefix: "GRPC_CLIENT_AUTH_",
		Settings: grpcx.ClientSettings{
			Target:           "auth.internal:443",
			TLSEnabled:       true,
			TLSCAFile:        "certs/internal-ca.crt",
			TLSCertFile:      "certs/me.crt",
			TLSKeyFile:       "certs/me.key",
			Timeout:          0,
			MaxRecvMsgSize:   16 << 20,
			KeepaliveTime:    30 * time.Second,
			KeepaliveTimeout: 5 * time.Second,
			LoadBalancing:    grpcx.LoadBalancingRoundRobin,
		},
	}, cfg.GRPCClients[1])
}

func (suite *configTestSuite) Test_GivenAGrpcClientWithoutTLS_WhenFromEnv_ThenReadsIt() {
	cfg := suite.fromEnv(map[string]string{
		"GRPC_CLIENT_SERVICES":            "billing",
		"GRPC_CLIENT_BILLING_TARGET":      "billing:50051",
		"GRPC_CLIENT_BILLING_TLS_ENABLED": "false",
	})

	client, _ := cfg.GRPCClient("billing")
	suite.False(client.Settings.TLSEnabled)
}

func (suite *configTestSuite) Test_GivenInvalidGrpcClientSettings_WhenFromEnv_ThenFails() {
	billing := func(vars map[string]string) map[string]string {
		all := map[string]string{"GRPC_CLIENT_SERVICES": "billing", "GRPC_CLIENT_BILLING_TARGET": "b:1"}
		for k, v := range vars {
			all["GRPC_CLIENT_BILLING_"+k] = v
		}
		return all
	}
	cases := map[string]struct {
		vars map[string]string
		want string
	}{
		"missing target": {
			map[string]string{"GRPC_CLIENT_SERVICES": "billing"},
			`GRPC_CLIENT_BILLING_TARGET: required for the service "billing"`,
		},
		"invalid name": {
			map[string]string{"GRPC_CLIENT_SERVICES": "billing.api"},
			`GRPC_CLIENT_SERVICES: invalid service name "billing.api": use letters, digits, - and _`,
		},
		"name starting with -": {
			map[string]string{"GRPC_CLIENT_SERVICES": "-billing"},
			`invalid service name "-billing"`,
		},
		"listed twice": {
			map[string]string{"GRPC_CLIENT_SERVICES": "billing,billing", "GRPC_CLIENT_BILLING_TARGET": "b:1"},
			`GRPC_CLIENT_SERVICES: service "billing" listed twice`,
		},
		"same variables": {
			map[string]string{"GRPC_CLIENT_SERVICES": "billing-api,billing_api", "GRPC_CLIENT_BILLING_API_TARGET": "b:1"},
			`GRPC_CLIENT_SERVICES: services "billing-api" and "billing_api" both use the variables GRPC_CLIENT_BILLING_API_*`,
		},
		"same variables, case": {
			map[string]string{"GRPC_CLIENT_SERVICES": "billing,Billing", "GRPC_CLIENT_BILLING_TARGET": "b:1"},
			`services "billing" and "Billing" both use the variables GRPC_CLIENT_BILLING_*`,
		},
		"invalid duration": {
			billing(map[string]string{"TIMEOUT": "10"}),
			`GRPC_CLIENT_BILLING_TIMEOUT: invalid duration "10"`,
		},
		"certificate without key": {
			billing(map[string]string{"TLS_CERT_FILE": "me.crt"}),
			"GRPC_CLIENT_BILLING_TLS_CERT_FILE and GRPC_CLIENT_BILLING_TLS_KEY_FILE must be set together",
		},
		"key without certificate": {
			billing(map[string]string{"TLS_KEY_FILE": "me.key"}),
			"GRPC_CLIENT_BILLING_TLS_CERT_FILE and GRPC_CLIENT_BILLING_TLS_KEY_FILE must be set together",
		},
		"CA without TLS": {
			billing(map[string]string{"TLS_ENABLED": "false", "TLS_CA_FILE": "ca.crt"}),
			"GRPC_CLIENT_BILLING_TLS_CA_FILE, GRPC_CLIENT_BILLING_TLS_CERT_FILE and GRPC_CLIENT_BILLING_TLS_KEY_FILE require GRPC_CLIENT_BILLING_TLS_ENABLED=true",
		},
		"certificate without TLS": {
			billing(map[string]string{"TLS_ENABLED": "false", "TLS_CERT_FILE": "me.crt"}),
			"require GRPC_CLIENT_BILLING_TLS_ENABLED=true",
		},
		"key without TLS": {
			billing(map[string]string{"TLS_ENABLED": "false", "TLS_KEY_FILE": "me.key"}),
			"require GRPC_CLIENT_BILLING_TLS_ENABLED=true",
		},
		"negative timeout": {
			billing(map[string]string{"TIMEOUT": "-1s"}),
			"GRPC_CLIENT_BILLING_TIMEOUT: must not be negative, got -1s",
		},
		"zero message size": {
			billing(map[string]string{"MAX_RECV_MSG_SIZE_MB": "0"}),
			"GRPC_CLIENT_BILLING_MAX_RECV_MSG_SIZE_MB: must be positive, got 0",
		},
		"keepalive too short": {
			billing(map[string]string{"KEEPALIVE_TIME": "9s"}),
			"GRPC_CLIENT_BILLING_KEEPALIVE_TIME: must be 0 (off) or at least 10s, got 9s",
		},
		"negative keepalive": {
			billing(map[string]string{"KEEPALIVE_TIME": "-1s"}),
			"GRPC_CLIENT_BILLING_KEEPALIVE_TIME: must be 0 (off) or at least 10s, got -1s",
		},
		"zero keepalive timeout": {
			billing(map[string]string{"KEEPALIVE_TIMEOUT": "0s"}),
			"GRPC_CLIENT_BILLING_KEEPALIVE_TIMEOUT: must be positive, got 0s",
		},
		"unknown load balancing": {
			billing(map[string]string{"LOAD_BALANCING": "random"}),
			`GRPC_CLIENT_BILLING_LOAD_BALANCING: "random", use round_robin or pick_first`,
		},
		"typo in the service": {
			map[string]string{
				"GRPC_CLIENT_SERVICES":       "billing",
				"GRPC_CLIENT_BILLING_TARGET": "b:1",
				"GRPC_CLIENT_BILING_TIMEOUT": "5s",
			},
			"GRPC_CLIENT_BILING_TIMEOUT: unknown variable",
		},
		"typo in the setting": {
			billing(map[string]string{"TLS_CA": "ca.crt"}),
			"GRPC_CLIENT_BILLING_TLS_CA: unknown variable",
		},
		"service not listed": {
			map[string]string{"GRPC_CLIENT_AUTH_TARGET": "a:1"},
			"GRPC_CLIENT_AUTH_TARGET: unknown variable: no service in GRPC_CLIENT_SERVICES uses it",
		},
		"empty variable of a service not listed": {
			map[string]string{"GRPC_CLIENT_AUTH_TIMEOUT": ""},
			"GRPC_CLIENT_AUTH_TIMEOUT: unknown variable",
		},
	}

	for name, tc := range cases {
		suite.Run(name, func() {
			err := suite.fromEnvError(tc.vars)

			suite.Contains(err.Error(), tc.want)
		})
	}
}

func (suite *configTestSuite) Test_GivenTwoInvalidGrpcClients_WhenFromEnv_ThenReportsBoth() {
	err := suite.fromEnvError(map[string]string{
		"GRPC_CLIENT_SERVICES":                     "billing,auth",
		"GRPC_CLIENT_BILLING_TARGET":               "b:1",
		"GRPC_CLIENT_BILLING_MAX_RECV_MSG_SIZE_MB": "0",
		"GRPC_CLIENT_AUTH_TARGET":                  "a:1",
		"GRPC_CLIENT_AUTH_LOAD_BALANCING":          "random",
	})

	suite.Contains(err.Error(), "GRPC_CLIENT_BILLING_MAX_RECV_MSG_SIZE_MB")
	suite.Contains(err.Error(), "GRPC_CLIENT_AUTH_LOAD_BALANCING")
}

func (suite *configTestSuite) Test_GivenTheKeepaliveMinimum_WhenFromEnv_ThenAcceptsIt() {
	cfg := suite.fromEnv(map[string]string{
		"GRPC_CLIENT_SERVICES":               "billing",
		"GRPC_CLIENT_BILLING_TARGET":         "b:1",
		"GRPC_CLIENT_BILLING_KEEPALIVE_TIME": "10s",
	})

	client, _ := cfg.GRPCClient("billing")
	suite.Equal(10*time.Second, client.Settings.KeepaliveTime)
}
