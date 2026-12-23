// Package config loads and validates the environment variables defined in
// NOVA_BUILD_SPEC.md Section 4.4. It fails fast with a clear message when a
// required value is missing or invalid.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

// Environment names accepted by NOVA_ENV.
const (
	EnvDevelopment = "development"
	EnvStaging     = "staging"
	EnvProduction  = "production"
)

// Crypto engine names accepted by NOVA_CRYPTO_ENGINE.
const (
	CryptoEngineDevStaticECDH = "dev-static-ecdh"
	CryptoEngineSignal        = "signal"
)

// MinSecretBytes is the minimum decoded length for both JWT secrets.
const MinSecretBytes = 32

// DataKeyBytes is the exact decoded length of the AES-256-GCM data key.
const DataKeyBytes = 32

// Development-only placeholder values shipped in .env.example. They must be
// replaced before staging or production startup.
const (
	placeholderJWTSecret      = "ZGV2LW9ubHktand0LXNlY3JldC1yZXBsYWNlLW1lLTMyYnl0ZXM="     // nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret //nolint:gosec // dev placeholder, not a credential
	placeholderAdminJWTSecret = "ZGV2LW9ubHktYWRtaW4tand0LXNlY3JldC1yZXBsYWNlLW1lLTMyYnk=" // nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret //nolint:gosec // dev placeholder, not a credential
	placeholderDataKey        = "ZGV2LW9ubHktZGF0YS1rZXktZG8tbm90LXVzZSEhISE="             // nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret //nolint:gosec // dev placeholder, not a credential
	placeholderS3AccessKey    = "minioadmin"
	placeholderS3SecretKey    = "minioadmin" //nolint:gosec // local MinIO dev default, not a production credential
)

// Push provider names accepted by NOVA_PUSH_PROVIDER.
const (
	PushProviderLog     = "log"
	PushProviderFCM     = "fcm"
	PushProviderAPNS    = "apns"
	PushProviderWebPush = "webpush"
)

// OpenTelemetry trace exporter names accepted by NOVA_OTEL_TRACES_EXPORTER.
const (
	TraceExporterNone     = "none"
	TraceExporterStdout   = "stdout"
	TraceExporterOTLPHTTP = "otlphttp"
)

// DefaultMetricsAddr is the dedicated internal listener for /metrics.
const DefaultMetricsAddr = ":9090"

// Push holds outbound push-provider settings. Providers stay disabled unless
// their complete credential set is present; the default is the log-only stub.
type Push struct {
	Provider        string
	FCMEndpoint     string
	FCMToken        string
	APNSEndpoint    string
	APNSToken       string
	APNSTopic       string
	WebPushEndpoint string
	WebPushToken    string
}

// S3 holds object-storage settings.
type S3 struct {
	Endpoint      string
	AccessKey     string
	SecretKey     string
	PrivateBucket string
	PublicBucket  string
}

// Config is the validated process configuration.
type Config struct {
	Env            string
	HTTPAddr       string
	PublicAPIURL   string
	WebOrigin      string
	AdminOrigin    string
	DBURL          string
	RedisURL       string
	JWTSecret      []byte
	AdminJWTSecret []byte
	DataKey        []byte
	S3             S3
	SMTPAddr       string
	MailFrom       string
	WebAuthnRPID   string
	WebAuthnRPName string
	CryptoEngine   string
	Push           Push
	MetricsAddr    string
	OTelExporter   string
	OTelEndpoint   string

	// TrustedProxies are the CIDRs allowed to set client-IP forwarding headers.
	TrustedProxies []netip.Prefix
}

// Load reads the process environment and validates it.
func Load() (*Config, error) {
	return Parse(os.Getenv)
}

// Parse validates configuration read through getenv. It is exported so tests
// can supply a fake environment.
func Parse(getenv func(string) string) (*Config, error) {
	cfg := &Config{
		Env:          strings.TrimSpace(getenv("NOVA_ENV")),
		HTTPAddr:     strings.TrimSpace(getenv("NOVA_HTTP_ADDR")),
		PublicAPIURL: strings.TrimSpace(getenv("NOVA_PUBLIC_API_URL")),
		WebOrigin:    strings.TrimSpace(getenv("NOVA_WEB_ORIGIN")),
		AdminOrigin:  strings.TrimSpace(getenv("NOVA_ADMIN_ORIGIN")),
		DBURL:        strings.TrimSpace(getenv("NOVA_DB_URL")),
		RedisURL:     strings.TrimSpace(getenv("NOVA_REDIS_URL")),
		S3: S3{
			Endpoint:      strings.TrimSpace(getenv("NOVA_S3_ENDPOINT")),
			AccessKey:     strings.TrimSpace(getenv("NOVA_S3_ACCESS_KEY")),
			SecretKey:     strings.TrimSpace(getenv("NOVA_S3_SECRET_KEY")),
			PrivateBucket: strings.TrimSpace(getenv("NOVA_S3_PRIVATE_BUCKET")),
			PublicBucket:  strings.TrimSpace(getenv("NOVA_S3_PUBLIC_BUCKET")),
		},
		SMTPAddr:       strings.TrimSpace(getenv("NOVA_SMTP_ADDR")),
		MailFrom:       strings.TrimSpace(getenv("NOVA_MAIL_FROM")),
		WebAuthnRPID:   strings.TrimSpace(getenv("NOVA_WEBAUTHN_RP_ID")),
		WebAuthnRPName: strings.TrimSpace(getenv("NOVA_WEBAUTHN_RP_NAME")),
		CryptoEngine:   strings.TrimSpace(getenv("NOVA_CRYPTO_ENGINE")),
		MetricsAddr:    strings.TrimSpace(getenv("NOVA_METRICS_ADDR")),
		OTelExporter:   strings.TrimSpace(getenv("NOVA_OTEL_TRACES_EXPORTER")),
		OTelEndpoint:   strings.TrimSpace(getenv("NOVA_OTEL_EXPORTER_OTLP_ENDPOINT")),
		Push: Push{
			Provider:        strings.TrimSpace(getenv("NOVA_PUSH_PROVIDER")),
			FCMEndpoint:     strings.TrimSpace(getenv("NOVA_PUSH_FCM_ENDPOINT")),
			FCMToken:        strings.TrimSpace(getenv("NOVA_PUSH_FCM_TOKEN")),
			APNSEndpoint:    strings.TrimSpace(getenv("NOVA_PUSH_APNS_ENDPOINT")),
			APNSToken:       strings.TrimSpace(getenv("NOVA_PUSH_APNS_TOKEN")),
			APNSTopic:       strings.TrimSpace(getenv("NOVA_PUSH_APNS_TOPIC")),
			WebPushEndpoint: strings.TrimSpace(getenv("NOVA_PUSH_WEBPUSH_ENDPOINT")),
			WebPushToken:    strings.TrimSpace(getenv("NOVA_PUSH_WEBPUSH_TOKEN")),
		},
	}

	var errs []error

	trustedProxies, err := parseTrustedProxies(getenv("NOVA_TRUSTED_PROXIES"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.TrustedProxies = trustedProxies

	if cfg.MetricsAddr == "" {
		cfg.MetricsAddr = DefaultMetricsAddr
	} else if _, _, err := net.SplitHostPort(cfg.MetricsAddr); err != nil {
		errs = append(errs, fmt.Errorf("NOVA_METRICS_ADDR must be host:port: %w", err))
	}

	if cfg.OTelExporter == "" {
		cfg.OTelExporter = TraceExporterNone
	}
	switch cfg.OTelExporter {
	case TraceExporterNone, TraceExporterStdout:
	case TraceExporterOTLPHTTP:
		if cfg.OTelEndpoint == "" {
			errs = append(errs, errors.New("NOVA_OTEL_EXPORTER_OTLP_ENDPOINT is required for NOVA_OTEL_TRACES_EXPORTER=otlphttp"))
		} else {
			parsed, err := url.Parse(cfg.OTelEndpoint)
			if err != nil || parsed.Scheme == "" || parsed.Host == "" {
				errs = append(errs, errors.New("NOVA_OTEL_EXPORTER_OTLP_ENDPOINT must be an absolute URL"))
			} else if cfg.IsProduction() && parsed.Scheme != "https" {
				errs = append(errs, errors.New("NOVA_OTEL_EXPORTER_OTLP_ENDPOINT must use https in production"))
			}
		}
	default:
		errs = append(errs, fmt.Errorf("NOVA_OTEL_TRACES_EXPORTER must be one of %q, %q, %q",
			TraceExporterNone, TraceExporterStdout, TraceExporterOTLPHTTP))
	}

	for _, required := range []struct {
		name  string
		value string
	}{
		{"NOVA_ENV", cfg.Env},
		{"NOVA_HTTP_ADDR", cfg.HTTPAddr},
		{"NOVA_PUBLIC_API_URL", cfg.PublicAPIURL},
		{"NOVA_WEB_ORIGIN", cfg.WebOrigin},
		{"NOVA_ADMIN_ORIGIN", cfg.AdminOrigin},
		{"NOVA_DB_URL", cfg.DBURL},
		{"NOVA_REDIS_URL", cfg.RedisURL},
		{"NOVA_JWT_SECRET", getenv("NOVA_JWT_SECRET")},
		{"NOVA_ADMIN_JWT_SECRET", getenv("NOVA_ADMIN_JWT_SECRET")},
		{"NOVA_DATA_KEY", getenv("NOVA_DATA_KEY")},
		{"NOVA_S3_ENDPOINT", cfg.S3.Endpoint},
		{"NOVA_S3_ACCESS_KEY", cfg.S3.AccessKey},
		{"NOVA_S3_SECRET_KEY", cfg.S3.SecretKey},
		{"NOVA_S3_PRIVATE_BUCKET", cfg.S3.PrivateBucket},
		{"NOVA_S3_PUBLIC_BUCKET", cfg.S3.PublicBucket},
		{"NOVA_SMTP_ADDR", cfg.SMTPAddr},
		{"NOVA_MAIL_FROM", cfg.MailFrom},
		{"NOVA_WEBAUTHN_RP_ID", cfg.WebAuthnRPID},
		{"NOVA_WEBAUTHN_RP_NAME", cfg.WebAuthnRPName},
		{"NOVA_CRYPTO_ENGINE", cfg.CryptoEngine},
	} {
		if required.value == "" {
			errs = append(errs, fmt.Errorf("%s is required", required.name))
		}
	}

	switch cfg.Env {
	case "":
		// Already reported as missing.
	case EnvDevelopment, EnvStaging, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("NOVA_ENV must be one of %q, %q, %q", EnvDevelopment, EnvStaging, EnvProduction))
	}

	cfg.JWTSecret = decodeSecret("NOVA_JWT_SECRET", getenv("NOVA_JWT_SECRET"), MinSecretBytes, &errs)
	cfg.AdminJWTSecret = decodeSecret("NOVA_ADMIN_JWT_SECRET", getenv("NOVA_ADMIN_JWT_SECRET"), MinSecretBytes, &errs)
	cfg.DataKey = decodeSecret("NOVA_DATA_KEY", getenv("NOVA_DATA_KEY"), DataKeyBytes, &errs)

	if len(cfg.DataKey) > 0 && len(cfg.DataKey) != DataKeyBytes {
		errs = append(errs, fmt.Errorf("NOVA_DATA_KEY must decode to exactly %d bytes", DataKeyBytes))
	}
	if len(cfg.JWTSecret) > 0 && len(cfg.AdminJWTSecret) > 0 &&
		base64.StdEncoding.EncodeToString(cfg.JWTSecret) == base64.StdEncoding.EncodeToString(cfg.AdminJWTSecret) {
		errs = append(errs, errors.New("NOVA_JWT_SECRET and NOVA_ADMIN_JWT_SECRET must be different"))
	}

	switch cfg.CryptoEngine {
	case "":
		// Already reported as missing.
	case CryptoEngineDevStaticECDH:
		if cfg.Env == EnvProduction {
			errs = append(errs, fmt.Errorf("NOVA_CRYPTO_ENGINE must not be %q in production", CryptoEngineDevStaticECDH))
		}
	case CryptoEngineSignal:
	default:
		errs = append(errs, fmt.Errorf("NOVA_CRYPTO_ENGINE must be %q or %q", CryptoEngineDevStaticECDH, CryptoEngineSignal))
	}

	if cfg.Push.Provider == "" {
		cfg.Push.Provider = PushProviderLog
	}
	switch cfg.Push.Provider {
	case PushProviderLog:
	case PushProviderFCM:
		if cfg.Push.FCMEndpoint == "" || cfg.Push.FCMToken == "" {
			errs = append(errs, errors.New("NOVA_PUSH_FCM_ENDPOINT and NOVA_PUSH_FCM_TOKEN are required for NOVA_PUSH_PROVIDER=fcm"))
		}
	case PushProviderAPNS:
		if cfg.Push.APNSEndpoint == "" || cfg.Push.APNSToken == "" || cfg.Push.APNSTopic == "" {
			errs = append(errs, errors.New("NOVA_PUSH_APNS_ENDPOINT, NOVA_PUSH_APNS_TOKEN and NOVA_PUSH_APNS_TOPIC are required for NOVA_PUSH_PROVIDER=apns"))
		}
	case PushProviderWebPush:
		if cfg.Push.WebPushEndpoint == "" || cfg.Push.WebPushToken == "" {
			errs = append(errs, errors.New("NOVA_PUSH_WEBPUSH_ENDPOINT and NOVA_PUSH_WEBPUSH_TOKEN are required for NOVA_PUSH_PROVIDER=webpush"))
		}
	default:
		errs = append(errs, fmt.Errorf("NOVA_PUSH_PROVIDER must be one of %q, %q, %q, %q",
			PushProviderLog, PushProviderFCM, PushProviderAPNS, PushProviderWebPush))
	}

	for _, u := range []struct {
		name  string
		value string
	}{
		{"NOVA_PUBLIC_API_URL", cfg.PublicAPIURL},
		{"NOVA_WEB_ORIGIN", cfg.WebOrigin},
		{"NOVA_ADMIN_ORIGIN", cfg.AdminOrigin},
		{"NOVA_DB_URL", cfg.DBURL},
		{"NOVA_REDIS_URL", cfg.RedisURL},
		{"NOVA_S3_ENDPOINT", cfg.S3.Endpoint},
		{"NOVA_PUSH_FCM_ENDPOINT", cfg.Push.FCMEndpoint},
		{"NOVA_PUSH_APNS_ENDPOINT", cfg.Push.APNSEndpoint},
		{"NOVA_PUSH_WEBPUSH_ENDPOINT", cfg.Push.WebPushEndpoint},
	} {
		if u.value == "" {
			continue
		}
		parsed, err := url.Parse(u.value)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			errs = append(errs, fmt.Errorf("%s must be an absolute URL", u.name))
		}
	}

	if cfg.IsProduction() && cfg.Push.Provider != PushProviderLog {
		for _, u := range []struct{ name, value string }{
			{"NOVA_PUSH_FCM_ENDPOINT", cfg.Push.FCMEndpoint},
			{"NOVA_PUSH_APNS_ENDPOINT", cfg.Push.APNSEndpoint},
			{"NOVA_PUSH_WEBPUSH_ENDPOINT", cfg.Push.WebPushEndpoint},
		} {
			if u.value == "" {
				continue
			}
			parsed, err := url.Parse(u.value)
			if err == nil && parsed.Scheme != "https" {
				errs = append(errs, fmt.Errorf("%s must use https in production", u.name))
			}
		}
	}

	if cfg.MailFrom != "" && !strings.Contains(cfg.MailFrom, "@") {
		errs = append(errs, errors.New("NOVA_MAIL_FROM must contain an email address"))
	}

	rejectPlaceholders(cfg.Env, getenv, &errs)

	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid configuration:\n- %w", errors.Join(errs...))
	}
	return cfg, nil
}

// IsProduction reports whether the process runs with the production profile.
func (c *Config) IsProduction() bool {
	return c.Env == EnvProduction
}

func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var prefixes []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("NOVA_TRUSTED_PROXIES contains invalid CIDR %q: %w", item, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

func rejectPlaceholders(env string, getenv func(string) string, errs *[]error) {
	if env != EnvStaging && env != EnvProduction {
		return
	}
	for _, placeholder := range []struct{ name, value string }{
		{"NOVA_JWT_SECRET", placeholderJWTSecret},
		{"NOVA_ADMIN_JWT_SECRET", placeholderAdminJWTSecret},
		{"NOVA_DATA_KEY", placeholderDataKey},
		{"NOVA_S3_ACCESS_KEY", placeholderS3AccessKey},
		{"NOVA_S3_SECRET_KEY", placeholderS3SecretKey},
	} {
		if strings.TrimSpace(getenv(placeholder.name)) == placeholder.value {
			*errs = append(*errs, fmt.Errorf(
				"%s is a development placeholder and must be replaced in %s", placeholder.name, env))
		}
	}
}

func decodeSecret(name, raw string, wantAtLeast int, errs *[]error) []byte {
	if raw == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s must be valid standard base64: %w", name, err))
		return nil
	}
	if len(decoded) < wantAtLeast {
		*errs = append(*errs, fmt.Errorf("%s must decode to at least %d bytes", name, wantAtLeast))
	}
	return decoded
}
