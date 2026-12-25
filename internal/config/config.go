package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/alvor-technologies/iag-platform-go/corsenv"
	"github.com/alvor-technologies/iag-platform-go/runtimeenv"
)

type Config struct {
	ServiceName         string
	Addr                string
	Environment         string
	DatabaseURL         string
	UseMemoryStore      bool
	JWTIssuer           string
	JWKSURL             string
	Audience            string // aud claim the service requires on inbound tokens
	GatewayAPIPrefix    string
	ServiceClientID     string
	ServiceClientSecret string
	AuthTokenURL        string
	CORSOrigin          string
	PublicAPIURL        string
	AutoMigrate         bool
	// ApprovalChainsFromDB serves the pricing approval chain from platform-go
	// chainstore, editable and versioned, in place of the rule in code.
	// APPROVAL_CHAINS_FROM_DB, off by default.
	ApprovalChainsFromDB      bool
	SeedOnEmpty               bool
	EventBusEnabled           bool
	KafkaBrokers              []string
	ConsumerEnabled           bool
	ConsumerTopic             string
	ConsumerGroupID           string
	OperationsConsumerEnabled bool
	OperationsConsumerTopic   string
	OperationsConsumerGroupID string
	// FinanceCreditHoldEnabled (FINANCE_CREDIT_HOLD_ENABLED) turns on the
	// iag.finance consumer for customer credit holds and the refusal of new
	// orders for a held customer. Off by default.
	FinanceCreditHoldEnabled bool
	// FinanceCreditCheckEnabled (FINANCE_CREDIT_CHECK_ENABLED) makes an order
	// for a customer held only for being over its credit limit ask Finance's
	// credit-check (needs FINANCE_URL), so a per-order override can let it
	// through. Off by default: the order is then refused as before.
	FinanceCreditCheckEnabled bool
	FinanceTopic              string
	FinanceConsumerGroupID    string
	FinanceURL                string
	FileStorageDir            string
	// S3-compatible object storage. When these are set the attachment store
	// uses the bucket; otherwise it falls back to FileStorageDir, which is a
	// local directory and therefore ephemeral on Railway without a volume.
	S3Endpoint        string
	S3Region          string
	S3Bucket          string
	S3AccessKeyID     string
	S3SecretAccessKey string
	S3UseSSL          bool
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
}

// Load reads configuration from env. Hard cutover: every request must carry a
// verifiable Bearer token with aud=iag.dms. AUTH_MODE and
// GATEWAY_INTERNAL_SECRET no longer exist.
func Load() (Config, error) {
	env := strings.ToLower(strings.TrimSpace(envOr("ENVIRONMENT", envOr("APP_ENV", "development"))))
	issuer := envOr("JWT_ISSUER", "http://localhost:3001")
	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	useMemory := strings.EqualFold(envOr("STORE_MODE", ""), "memory")

	cfg := Config{
		ServiceName:               envOr("SERVICE_NAME", "dms"),
		Addr:                      ListenAddr(),
		Environment:               env,
		DatabaseURL:               dbURL,
		UseMemoryStore:            useMemory,
		JWTIssuer:                 issuer,
		JWKSURL:                   envOr("JWKS_URL", strings.TrimRight(issuer, "/")+"/.well-known/jwks.json"),
		Audience:                  envOr("AUDIENCE", "iag.dms"),
		GatewayAPIPrefix:          strings.TrimSpace(envOr("GATEWAY_API_PREFIX", "/api/v1/dms")),
		ServiceClientID:           envOr("SERVICE_CLIENT_ID", "iag-dms"),
		ServiceClientSecret:       strings.TrimSpace(os.Getenv("SERVICE_CLIENT_SECRET")),
		AuthTokenURL:              envOr("AUTH_TOKEN_URL", strings.TrimRight(issuer, "/")+"/oauth/token"),
		CORSOrigin:                corsenv.Allowlist(corsenv.DefaultDevOrigins),
		PublicAPIURL:              strings.TrimRight(strings.TrimSpace(envOr("PUBLIC_API_URL", "http://localhost:8080")), "/"),
		AutoMigrate:               envOr("AUTO_MIGRATE", "true") != "false",
		ApprovalChainsFromDB:      strings.EqualFold(os.Getenv("APPROVAL_CHAINS_FROM_DB"), "true"),
		SeedOnEmpty:               envOr("SEED_ON_EMPTY", "true") != "false",
		EventBusEnabled:           strings.EqualFold(os.Getenv("EVENT_BUS_ENABLED"), "true"),
		KafkaBrokers:              parseBrokers(os.Getenv("KAFKA_BROKERS")),
		ConsumerEnabled:           strings.EqualFold(os.Getenv("CONSUMER_ENABLED"), "true"),
		ConsumerTopic:             envOr("CONSUMER_TOPIC", "iag.commercial"),
		ConsumerGroupID:           envOr("CONSUMER_GROUP_ID", "iag-dms"),
		OperationsConsumerEnabled: strings.EqualFold(os.Getenv("OPERATIONS_CONSUMER_ENABLED"), "true"),
		OperationsConsumerTopic:   envOr("OPERATIONS_CONSUMER_TOPIC", "iag.operations"),
		OperationsConsumerGroupID: envOr("OPERATIONS_CONSUMER_GROUP_ID", "iag-dms.operations"),
		FinanceCreditHoldEnabled:  strings.EqualFold(os.Getenv("FINANCE_CREDIT_HOLD_ENABLED"), "true"),
		FinanceCreditCheckEnabled: strings.EqualFold(os.Getenv("FINANCE_CREDIT_CHECK_ENABLED"), "true"),
		FinanceTopic:              envOr("FINANCE_TOPIC", "iag.finance"),
		FinanceConsumerGroupID:    envOr("FINANCE_CONSUMER_GROUP_ID", "iag-dms.finance"),
		FinanceURL:                strings.TrimRight(strings.TrimSpace(os.Getenv("FINANCE_URL")), "/"),
		FileStorageDir:            envOr("FILE_STORAGE_DIR", "./data/attachments"),
		S3Endpoint:                envOr("S3_ENDPOINT", ""),
		// "auto" is Cloudflare R2's convention and the default the rest of the
		// platform uses; set a real region for AWS or MinIO.
		S3Region:          envOr("S3_REGION", "auto"),
		S3Bucket:          envOr("S3_BUCKET", ""),
		S3AccessKeyID:     envOr("S3_ACCESS_KEY_ID", ""),
		S3SecretAccessKey: envOr("S3_SECRET_ACCESS_KEY", ""),
		// Only a literal "false" disables TLS, so a typo fails safe.
		S3UseSSL:     !strings.EqualFold(envOr("S3_USE_SSL", "true"), "false"),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}
	return cfg, cfg.Validate()
}

func (c Config) Validate() error {
	if !c.UseMemoryStore && c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required unless STORE_MODE=memory")
	}
	if c.Audience == "" {
		return fmt.Errorf("AUDIENCE is required (e.g. iag.dms)")
	}
	if c.JWKSURL == "" {
		return fmt.Errorf("JWKS_URL is required")
	}
	if c.IsProduction() {
		if c.HasWildcardCORS() {
			return fmt.Errorf("set ALLOWED_ORIGINS in production (not *)")
		}
		if strings.TrimSpace(c.ServiceClientSecret) == "" {
			return fmt.Errorf("SERVICE_CLIENT_SECRET is required in production")
		}
		if len(strings.TrimSpace(c.ServiceClientSecret)) < 16 {
			return fmt.Errorf("SERVICE_CLIENT_SECRET must be at least 16 characters in production")
		}
		if c.AutoMigrate {
			return fmt.Errorf("AUTO_MIGRATE must be false in production (run migrations out of band)")
		}
		if c.SeedOnEmpty {
			return fmt.Errorf("SEED_ON_EMPTY must be false in production")
		}
		if c.UseMemoryStore {
			return fmt.Errorf("STORE_MODE=memory is not allowed in production")
		}
	}
	return nil
}

func (c Config) IsProduction() bool {
	return c.Environment == "production" || c.Environment == "prod"
}

// StrictRBAC denies access when a verified token carries no permissions
// (fail-closed).
func (c Config) StrictRBAC() bool { return c.HardenedRuntime() }

// HardenedRuntime reports whether production safeguards apply.
//
// The decision lives in shared/platform-go/runtimeenv so there is one copy of
// it. It used to be inlined here, and in twelve other services, which is how
// two of them were missed when the fail-open bug was fixed.
func (c Config) HardenedRuntime() bool {
	return runtimeenv.Hardened(c.Environment)
}

func (c Config) HasWildcardCORS() bool {
	for _, o := range strings.Split(c.CORSOrigin, ",") {
		if strings.TrimSpace(o) == "*" {
			return true
		}
	}
	return c.CORSOrigin == "*"
}

func parseBrokers(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
