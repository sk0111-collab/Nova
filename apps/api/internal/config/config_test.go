package config

import (
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"
)

func validEnv() map[string]string {
	return map[string]string{
		"NOVA_ENV":               "development",
		"NOVA_HTTP_ADDR":         ":8080",
		"NOVA_PUBLIC_API_URL":    "http://localhost:8080",
		"NOVA_WEB_ORIGIN":        "http://localhost:3000",
		"NOVA_ADMIN_ORIGIN":      "http://localhost:3001",
		"NOVA_DB_URL":            "postgres://nova:nova_dev@localhost:5432/nova?sslmode=disable",
		"NOVA_REDIS_URL":         "redis://localhost:6379/0",
		"NOVA_JWT_SECRET":        base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		"NOVA_ADMIN_JWT_SECRET":  base64.StdEncoding.EncodeToString([]byte("abcdef0123456789abcdef0123456789")),
		"NOVA_DATA_KEY":          base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		"NOVA_S3_ENDPOINT":       "http://localhost:9000",
		"NOVA_S3_ACCESS_KEY":     "minioadmin",
		"NOVA_S3_SECRET_KEY":     "minioadmin",
		"NOVA_S3_PRIVATE_BUCKET": "nova-private",
		"NOVA_S3_PUBLIC_BUCKET":  "nova-public",
		"NOVA_SMTP_ADDR":         "localhost:1025",
		"NOVA_MAIL_FROM":         "Nova <no-reply@nova.local>",
		"NOVA_WEBAUTHN_RP_ID":    "localhost",
		"NOVA_WEBAUTHN_RP_NAME":  "Nova",
		"NOVA_CRYPTO_ENGINE":     "dev-static-ecdh",
	}
}

func parseEnv(env map[string]string) (*Config, error) {
	return Parse(func(key string) string { return env[key] })
}

func TestParseValid(t *testing.T) {
	cfg, err := parseEnv(validEnv())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Env != EnvDevelopment {
		t.Fatalf("env = %q", cfg.Env)
	}
	if len(cfg.JWTSecret) != 32 {
		t.Fatalf("jwt secret length = %d", len(cfg.JWTSecret))
	}
	if len(cfg.DataKey) != DataKeyBytes {
		t.Fatalf("data key length = %d", len(cfg.DataKey))
	}
	if cfg.S3.PrivateBucket != "nova-private" {
		t.Fatalf("private bucket = %q", cfg.S3.PrivateBucket)
	}
}

func TestParseMissingRequired(t *testing.T) {
	env := validEnv()
	delete(env, "NOVA_REDIS_URL")
	_, err := parseEnv(env)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "NOVA_REDIS_URL is required") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsShortSecrets(t *testing.T) {
	env := validEnv()
	env["NOVA_JWT_SECRET"] = base64.StdEncoding.EncodeToString([]byte("too-short"))
	_, err := parseEnv(env)
	if err == nil || !strings.Contains(err.Error(), "NOVA_JWT_SECRET must decode to at least 32 bytes") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsEqualSecrets(t *testing.T) {
	env := validEnv()
	env["NOVA_ADMIN_JWT_SECRET"] = env["NOVA_JWT_SECRET"]
	_, err := parseEnv(env)
	if err == nil || !strings.Contains(err.Error(), "must be different") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsWrongDataKeyLength(t *testing.T) {
	env := validEnv()
	env["NOVA_DATA_KEY"] = base64.StdEncoding.EncodeToString(make([]byte, 16))
	_, err := parseEnv(env)
	if err == nil || !strings.Contains(err.Error(), "NOVA_DATA_KEY") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsDevEngineInProduction(t *testing.T) {
	env := validEnv()
	env["NOVA_ENV"] = "production"
	_, err := parseEnv(env)
	if err == nil || !strings.Contains(err.Error(), "must not be \"dev-static-ecdh\" in production") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsInvalidURL(t *testing.T) {
	env := validEnv()
	env["NOVA_DB_URL"] = "not a url"
	_, err := parseEnv(env)
	if err == nil || !strings.Contains(err.Error(), "NOVA_DB_URL must be an absolute URL") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsPlaceholderSecretsOutsideDevelopment(t *testing.T) {
	for _, envName := range []string{EnvStaging, EnvProduction} {
		t.Run(envName, func(t *testing.T) {
			env := validEnv()
			env["NOVA_ENV"] = envName
			env["NOVA_JWT_SECRET"] = placeholderJWTSecret
			_, err := parseEnv(env)
			if err == nil || !strings.Contains(err.Error(), "NOVA_JWT_SECRET is a development placeholder") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestParseRejectsPlaceholderS3CredentialsOutsideDevelopment(t *testing.T) {
	for _, key := range []string{"NOVA_S3_ACCESS_KEY", "NOVA_S3_SECRET_KEY"} {
		t.Run(key, func(t *testing.T) {
			env := validEnv()
			env["NOVA_ENV"] = EnvStaging
			env["NOVA_S3_ACCESS_KEY"] = "non-placeholder-access"
			env["NOVA_S3_SECRET_KEY"] = "non-placeholder-secret"
			env[key] = "minioadmin"
			_, err := parseEnv(env)
			if err == nil || !strings.Contains(err.Error(), key+" is a development placeholder") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestParseAllowsPlaceholdersInDevelopment(t *testing.T) {
	env := validEnv()
	env["NOVA_ENV"] = EnvDevelopment
	env["NOVA_JWT_SECRET"] = placeholderJWTSecret
	env["NOVA_ADMIN_JWT_SECRET"] = placeholderAdminJWTSecret
	env["NOVA_DATA_KEY"] = placeholderDataKey
	if _, err := parseEnv(env); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseTrustedProxies(t *testing.T) {
	env := validEnv()
	env["NOVA_TRUSTED_PROXIES"] = "10.0.0.0/8, ::1/128"
	cfg, err := parseEnv(env)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("trusted proxies = %#v", cfg.TrustedProxies)
	}
	for i := range want {
		if cfg.TrustedProxies[i] != want[i] {
			t.Fatalf("trusted proxy %d = %s, want %s", i, cfg.TrustedProxies[i], want[i])
		}
	}
}

func TestParseRejectsInvalidTrustedProxy(t *testing.T) {
	env := validEnv()
	env["NOVA_TRUSTED_PROXIES"] = "not-a-cidr"
	_, err := parseEnv(env)
	if err == nil || !strings.Contains(err.Error(), "NOVA_TRUSTED_PROXIES") {
		t.Fatalf("error = %v", err)
	}
}

func TestParsePushDefaultsToLogProvider(t *testing.T) {
	cfg, err := parseEnv(validEnv())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Push.Provider != PushProviderLog {
		t.Fatalf("push provider = %q, want %q", cfg.Push.Provider, PushProviderLog)
	}
}

func TestParseRejectsIncompletePushCredentials(t *testing.T) {
	cases := map[string]map[string]string{
		"fcm missing token": {
			"NOVA_PUSH_PROVIDER":     "fcm",
			"NOVA_PUSH_FCM_ENDPOINT": "https://fcm.test/send",
		},
		"apns missing topic": {
			"NOVA_PUSH_PROVIDER":      "apns",
			"NOVA_PUSH_APNS_ENDPOINT": "https://apns.test",
			"NOVA_PUSH_APNS_TOKEN":    "secret",
		},
		"webpush missing token": {
			"NOVA_PUSH_PROVIDER":         "webpush",
			"NOVA_PUSH_WEBPUSH_ENDPOINT": "https://push.test/send",
		},
		"webpush missing endpoint": {
			"NOVA_PUSH_PROVIDER":      "webpush",
			"NOVA_PUSH_WEBPUSH_TOKEN": "secret",
		},
		"unknown provider": {
			"NOVA_PUSH_PROVIDER": "sms",
		},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			for key, value := range overrides {
				env[key] = value
			}
			_, err := parseEnv(env)
			if err == nil || !strings.Contains(err.Error(), "NOVA_PUSH_PROVIDER") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestParseAllowsConfiguredPushProviders(t *testing.T) {
	cases := []map[string]string{
		{
			"NOVA_PUSH_PROVIDER":     "fcm",
			"NOVA_PUSH_FCM_ENDPOINT": "https://fcm.test/send",
			"NOVA_PUSH_FCM_TOKEN":    "secret",
		},
		{
			"NOVA_PUSH_PROVIDER":      "apns",
			"NOVA_PUSH_APNS_ENDPOINT": "https://apns.test",
			"NOVA_PUSH_APNS_TOKEN":    "secret",
			"NOVA_PUSH_APNS_TOPIC":    "com.example.nova",
		},
		{
			"NOVA_PUSH_PROVIDER":         "webpush",
			"NOVA_PUSH_WEBPUSH_ENDPOINT": "https://push.test/send",
			"NOVA_PUSH_WEBPUSH_TOKEN":    "secret",
		},
	}
	for _, overrides := range cases {
		env := validEnv()
		for key, value := range overrides {
			env[key] = value
		}
		if _, err := parseEnv(env); err != nil {
			t.Fatalf("provider %s: unexpected error: %v", overrides["NOVA_PUSH_PROVIDER"], err)
		}
	}
}

func TestParseObservabilityDefaults(t *testing.T) {
	cfg, err := parseEnv(validEnv())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.MetricsAddr != DefaultMetricsAddr {
		t.Fatalf("metrics addr = %q, want %q", cfg.MetricsAddr, DefaultMetricsAddr)
	}
	if cfg.OTelExporter != TraceExporterNone {
		t.Fatalf("trace exporter = %q, want %q", cfg.OTelExporter, TraceExporterNone)
	}
}

func TestParseRejectsInvalidObservabilityConfig(t *testing.T) {
	cases := []struct {
		name    string
		changes map[string]string
		want    string
	}{
		{"metrics addr", map[string]string{"NOVA_METRICS_ADDR": "9090"}, "NOVA_METRICS_ADDR must be host:port"},
		{"trace exporter", map[string]string{"NOVA_OTEL_TRACES_EXPORTER": "jaeger"}, "NOVA_OTEL_TRACES_EXPORTER must be one of"},
		{"otlp endpoint missing", map[string]string{"NOVA_OTEL_TRACES_EXPORTER": "otlphttp"}, "NOVA_OTEL_EXPORTER_OTLP_ENDPOINT is required"},
		{"otlp endpoint relative", map[string]string{
			"NOVA_OTEL_TRACES_EXPORTER":        "otlphttp",
			"NOVA_OTEL_EXPORTER_OTLP_ENDPOINT": "collector:4318",
		}, "NOVA_OTEL_EXPORTER_OTLP_ENDPOINT must be an absolute URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := validEnv()
			for key, value := range tc.changes {
				env[key] = value
			}
			_, err := parseEnv(env)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
