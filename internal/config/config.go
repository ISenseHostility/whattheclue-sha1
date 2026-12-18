// Package config loads and validates all runtime configuration from the
// environment. Nothing environment-specific is compiled into the binary:
// changing a domain, model or credential only requires restarting the
// container with different variables.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Environment names.
const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvStaging     = "staging"
	EnvProduction  = "production"
)

// AI provider names.
const (
	ProviderAnthropic = "anthropic"
	ProviderMock      = "mock"
)

// ModelConfig is the per-purpose model configuration.
type ModelConfig struct {
	Model     string
	Effort    string
	MaxTokens int
}

// Config is the full runtime configuration.
type Config struct {
	AppName   string
	Env       string
	Port      int
	PublicURL *url.URL
	Timezone  *time.Location
	Locale    string
	LogLevel  string
	Image     string
	ImageTag  string
	NoIndex   bool

	DatabaseURL string
	DBMaxConns  int

	AIProvider          string
	AnthropicAPIKey     string
	AnthropicBaseURL    string
	Generation          ModelConfig
	Validation          ModelConfig
	Evaluation          ModelConfig
	FallbackEnabled     bool
	Fallback            ModelConfig
	PromptCaching       bool
	GenerationTimeout   time.Duration
	EvaluationTimeout   time.Duration
	AIMaxConcurrent     int
	AIMaxRetries        int
	AIDailyBudgetUSD    float64
	AIGenerationShare   float64
	AIPricingJSON       string
	EvaluationCacheOn   bool
	ModerationPolicy    string
	MaxRepairRounds     int
	GenerationWorkers   int
	GenerationMaxTries  int
	GenerationDailyJobs int
	MockLatency         time.Duration

	BufferDays        int
	GenerationEnabled bool
	AutoApprove       bool
	SeedMysteries     bool
	SeedBackfillDays  int
	SeedFile          string

	SessionSecret       string
	SessionCookieName   string
	SessionDuration     time.Duration
	SessionCookieSecure bool

	RegistrationEnabled       bool
	GuestLeaderboardEnabled   bool
	EmailVerificationRequired bool

	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string
	SMTPTLS      string // starttls | tls | none

	TrustedProxies []netip.Prefix

	RateLimitEnabled      bool
	GuessPerPlayerPerMin  int
	GuessPerIPPerMin      int
	GuessGlobalPerMin     int
	AuthPerIPPer15Min     int
	NewSessionsPerIPPerHr int
	MaxGuessLength        int

	AdminBootstrapUsername string
	AdminBootstrapEmail    string
	AdminBootstrapPassword string

	GuestRetentionDays int
	SchedulerInterval  time.Duration
	ShutdownGrace      time.Duration
}

// IsProduction reports whether the app runs in the production environment.
func (c *Config) IsProduction() bool { return c.Env == EnvProduction }

// PublicBase returns the public URL without a trailing slash, e.g. "https://whattheclue.com".
func (c *Config) PublicBase() string { return strings.TrimRight(c.PublicURL.String(), "/") }

// EmailEnabled reports whether outgoing email is configured.
func (c *Config) EmailEnabled() bool { return c.SMTPHost != "" && c.SMTPFrom != "" }

// loader accumulates validation errors so that all problems are reported at once.
type loader struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error)
	errs     []string
}

func (l *loader) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Sprintf(format, args...))
}

// raw returns the value of key, honouring a KEY_FILE variant (Docker secrets).
func (l *loader) raw(key string) string {
	if p := strings.TrimSpace(l.getenv(key + "_FILE")); p != "" {
		b, err := l.readFile(p)
		if err != nil {
			l.fail("%s_FILE: cannot read %q: %v", key, p, err)
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	return strings.TrimSpace(l.getenv(key))
}

func (l *loader) str(key, def string) string {
	if v := l.raw(key); v != "" {
		return v
	}
	return def
}

func (l *loader) integer(key string, def, minV, maxV int) int {
	v := l.raw(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.fail("%s: %q is not a whole number", key, v)
		return def
	}
	if n < minV || n > maxV {
		l.fail("%s: %d is out of range (%d–%d)", key, n, minV, maxV)
		return def
	}
	return n
}

func (l *loader) float(key string, def, minV, maxV float64) float64 {
	v := l.raw(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		l.fail("%s: %q is not a number", key, v)
		return def
	}
	if n < minV || n > maxV {
		l.fail("%s: %v is out of range (%v–%v)", key, n, minV, maxV)
		return def
	}
	return n
}

func (l *loader) boolean(key string, def bool) bool {
	v := strings.ToLower(l.raw(key))
	switch v {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	l.fail("%s: %q is not a boolean (use true or false)", key, v)
	return def
}

func (l *loader) oneOf(key, def string, allowed ...string) string {
	v := strings.ToLower(l.str(key, def))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	l.fail("%s: %q is not one of %s", key, v, strings.Join(allowed, ", "))
	return def
}

// duration accepts Go durations ("720h") and a day suffix ("30d").
func (l *loader) duration(key string, def time.Duration) time.Duration {
	v := l.raw(key)
	if v == "" {
		return def
	}
	if strings.HasSuffix(v, "d") {
		if n, err := strconv.Atoi(strings.TrimSuffix(v, "d")); err == nil && n > 0 {
			return time.Duration(n) * 24 * time.Hour
		}
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		l.fail("%s: %q is not a valid duration (examples: 30s, 12h, 30d)", key, v)
		return def
	}
	return d
}

var efforts = []string{"low", "medium", "high", "xhigh", "max"}

func (l *loader) model(prefix, defModel, defEffort string, defMax int) ModelConfig {
	m := ModelConfig{
		Model:     l.str(prefix+"_MODEL", defModel),
		Effort:    l.oneOf(prefix+"_EFFORT", defEffort, efforts...),
		MaxTokens: defMax,
	}
	if defMax > 0 {
		m.MaxTokens = l.integer(prefix+"_MAX_TOKENS", defMax, 256, 128000)
	}
	return m
}

// Load reads configuration from the process environment.
func Load() (*Config, error) {
	return LoadFrom(os.Getenv, os.ReadFile)
}

// localeRe accepts simple BCP 47 language tags (language, optional script and region).
var localeRe = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)

// LoadFrom reads configuration using the given lookup functions (for tests).
func LoadFrom(getenv func(string) string, readFile func(string) ([]byte, error)) (*Config, error) {
	l := &loader{getenv: getenv, readFile: readFile}
	c := &Config{}

	c.AppName = l.str("APP_NAME", "WhatTheClue")
	c.Env = l.oneOf("APP_ENV", EnvDevelopment, EnvDevelopment, EnvTest, EnvStaging, EnvProduction)
	c.Port = l.integer("APP_PORT", 8080, 1, 65535)
	c.Locale = l.str("APP_LOCALE", "en")
	if !localeRe.MatchString(c.Locale) {
		l.fail("APP_LOCALE: %q is not a language tag such as en, en-GB or nl-NL", c.Locale)
	}
	c.LogLevel = l.oneOf("APP_LOG_LEVEL", "info", "debug", "info", "warn", "error")
	c.Image = l.str("APP_IMAGE", "")
	c.ImageTag = l.str("APP_IMAGE_TAG", "")
	c.NoIndex = l.boolean("APP_NOINDEX", c.Env != EnvProduction)

	pub := l.str("APP_PUBLIC_URL", "")
	if pub == "" {
		if c.Env == EnvProduction || c.Env == EnvStaging {
			l.fail("APP_PUBLIC_URL is required in %s (for example https://whattheclue.com)", c.Env)
		}
		pub = fmt.Sprintf("http://localhost:%d", c.Port)
	}
	if u, err := url.Parse(pub); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		l.fail("APP_PUBLIC_URL: %q must be an absolute http(s) URL", pub)
		c.PublicURL = &url.URL{Scheme: "http", Host: "localhost"}
	} else {
		u.Path = strings.TrimRight(u.Path, "/")
		c.PublicURL = u
	}

	tz := l.str("APP_TIMEZONE", "Europe/Amsterdam")
	if loc, err := time.LoadLocation(tz); err != nil {
		l.fail("APP_TIMEZONE: %q is not a known IANA timezone", tz)
		c.Timezone = time.UTC
	} else {
		c.Timezone = loc
	}

	// Database: DATABASE_URL wins; otherwise compose it from POSTGRES_* parts so
	// the password can come from a Docker secret without templating a URL.
	c.DatabaseURL = l.str("DATABASE_URL", "")
	if c.DatabaseURL == "" {
		user, pass, name := l.str("POSTGRES_USER", ""), l.str("POSTGRES_PASSWORD", ""), l.str("POSTGRES_DB", "")
		host, port := l.str("POSTGRES_HOST", ""), l.integer("POSTGRES_PORT", 5432, 1, 65535)
		if user == "" || name == "" || host == "" {
			l.fail("DATABASE_URL is required (or set POSTGRES_HOST, POSTGRES_USER, POSTGRES_PASSWORD and POSTGRES_DB)")
		} else {
			u := url.URL{Scheme: "postgres", User: url.UserPassword(user, pass), Host: fmt.Sprintf("%s:%d", host, port), Path: "/" + name}
			q := url.Values{}
			q.Set("sslmode", l.str("POSTGRES_SSLMODE", "disable"))
			u.RawQuery = q.Encode()
			c.DatabaseURL = u.String()
		}
	}
	c.DBMaxConns = l.integer("DATABASE_MAX_CONNS", 20, 2, 200)

	// AI provider.
	c.AIProvider = l.oneOf("AI_PROVIDER", ProviderAnthropic, ProviderAnthropic, ProviderMock)
	c.AnthropicAPIKey = l.str("ANTHROPIC_API_KEY", "")
	c.AnthropicBaseURL = l.str("ANTHROPIC_BASE_URL", "https://api.anthropic.com")
	if u, err := url.Parse(c.AnthropicBaseURL); err != nil || u.Host == "" {
		l.fail("ANTHROPIC_BASE_URL: %q must be an absolute URL", c.AnthropicBaseURL)
	}
	c.Generation = l.model("AI_GENERATION", "claude-sonnet-5-5", "high", 16000)
	c.Validation = l.model("AI_VALIDATION", "claude-sonnet-5-5", "high", 16000)
	c.Evaluation = l.model("AI_EVALUATION", "claude-haiku-5-5", "medium", 2048)
	c.FallbackEnabled = l.boolean("AI_FALLBACK_ENABLED", false)
	c.Fallback = l.model("AI_FALLBACK", "claude-sonnet-5-5", "medium", 0)
	c.Fallback.MaxTokens = c.Evaluation.MaxTokens
	c.PromptCaching = l.boolean("AI_PROMPT_CACHING_ENABLED", true)
	c.GenerationTimeout = time.Duration(l.integer("AI_GENERATION_TIMEOUT_SECONDS", 300, 10, 3600)) * time.Second
	c.EvaluationTimeout = time.Duration(l.integer("AI_EVALUATION_TIMEOUT_SECONDS", 30, 2, 300)) * time.Second
	c.AIMaxConcurrent = l.integer("AI_MAX_CONCURRENT_REQUESTS", 10, 1, 500)
	c.AIMaxRetries = l.integer("AI_MAX_RETRIES", 2, 0, 6)
	c.AIDailyBudgetUSD = l.float("AI_DAILY_BUDGET_USD", 10, 0, 100000)
	c.AIGenerationShare = l.float("AI_GENERATION_BUDGET_SHARE", 0.6, 0.05, 1)
	c.AIPricingJSON = l.str("AI_PRICING_JSON", "")
	c.EvaluationCacheOn = l.boolean("AI_EVALUATION_CACHE_ENABLED", true)
	c.ModerationPolicy = l.str("MYSTERY_MODERATION_POLICY", "")
	c.MaxRepairRounds = l.integer("MYSTERY_MAX_REPAIR_ROUNDS", 2, 0, 5)
	c.GenerationWorkers = l.integer("MYSTERY_GENERATION_WORKERS", 1, 1, 4)
	c.GenerationMaxTries = l.integer("MYSTERY_GENERATION_MAX_ATTEMPTS", 3, 1, 10)
	c.GenerationDailyJobs = l.integer("MYSTERY_GENERATION_DAILY_JOB_LIMIT", 24, 1, 500)
	c.MockLatency = time.Duration(l.integer("MOCK_AI_LATENCY_MS", 0, 0, 30000)) * time.Millisecond

	if c.AIProvider == ProviderMock && c.Env == EnvProduction {
		l.fail("AI_PROVIDER=mock is not allowed when APP_ENV=production; configure AI_PROVIDER=anthropic and ANTHROPIC_API_KEY")
	}
	if c.AIProvider == ProviderAnthropic && c.AnthropicAPIKey == "" && (c.Env == EnvProduction || c.Env == EnvStaging) {
		l.fail("ANTHROPIC_API_KEY (or ANTHROPIC_API_KEY_FILE) is required when AI_PROVIDER=anthropic in %s", c.Env)
	}

	c.BufferDays = l.integer("MYSTERY_BUFFER_DAYS", 14, 1, 120)
	c.GenerationEnabled = l.boolean("MYSTERY_GENERATION_ENABLED", true)
	c.AutoApprove = l.boolean("MYSTERY_AUTO_APPROVE", true)
	c.SeedMysteries = l.boolean("SEED_MYSTERIES", c.Env != EnvProduction)
	c.SeedBackfillDays = l.integer("SEED_BACKFILL_DAYS", 0, 0, 60)
	c.SeedFile = l.str("SEED_FILE", "")

	c.SessionSecret = l.str("SESSION_SECRET", "")
	switch {
	case c.SessionSecret == "" && (c.Env == EnvDevelopment || c.Env == EnvTest):
		c.SessionSecret = "insecure-development-secret-do-not-use-in-production"
	case len(c.SessionSecret) < 32:
		l.fail("SESSION_SECRET (or SESSION_SECRET_FILE) must be at least 32 characters; generate one with: openssl rand -hex 32")
	}
	c.SessionCookieName = l.str("SESSION_COOKIE_NAME", "wtc_session")
	if strings.ContainsAny(c.SessionCookieName, " ;,=\t") {
		l.fail("SESSION_COOKIE_NAME: %q contains characters that are not allowed in a cookie name", c.SessionCookieName)
	}
	c.SessionDuration = l.duration("SESSION_DURATION", 400*24*time.Hour)
	c.SessionCookieSecure = l.boolean("SESSION_COOKIE_SECURE", c.PublicURL.Scheme == "https")
	if c.Env == EnvProduction && !c.SessionCookieSecure {
		l.fail("SESSION_COOKIE_SECURE must be true in production")
	}

	c.RegistrationEnabled = l.boolean("REGISTRATION_ENABLED", true)
	c.GuestLeaderboardEnabled = l.boolean("GUEST_LEADERBOARD_ENABLED", true)
	c.EmailVerificationRequired = l.boolean("EMAIL_VERIFICATION_REQUIRED", false)

	c.SMTPHost = l.str("SMTP_HOST", "")
	c.SMTPPort = l.integer("SMTP_PORT", 587, 1, 65535)
	c.SMTPUsername = l.str("SMTP_USERNAME", "")
	c.SMTPPassword = l.str("SMTP_PASSWORD", "")
	c.SMTPFrom = l.str("SMTP_FROM", "")
	c.SMTPTLS = l.oneOf("SMTP_TLS", "starttls", "starttls", "tls", "none")
	if c.SMTPHost != "" && c.SMTPFrom == "" {
		l.fail("SMTP_FROM is required when SMTP_HOST is set")
	}
	if c.EmailVerificationRequired && !c.EmailEnabled() {
		l.fail("EMAIL_VERIFICATION_REQUIRED=true needs SMTP_HOST and SMTP_FROM to be configured")
	}

	for _, part := range strings.Split(l.str("TRUSTED_PROXIES", ""), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if addr, err := netip.ParseAddr(part); err == nil {
				c.TrustedProxies = append(c.TrustedProxies, netip.PrefixFrom(addr, addr.BitLen()))
				continue
			}
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			l.fail("TRUSTED_PROXIES: %q is not an IP address or CIDR range", part)
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, p.Masked())
	}

	c.RateLimitEnabled = l.boolean("RATE_LIMIT_ENABLED", true)
	c.GuessPerPlayerPerMin = l.integer("RATE_LIMIT_GUESSES_PER_PLAYER_PER_MINUTE", 12, 1, 10000)
	c.GuessPerIPPerMin = l.integer("RATE_LIMIT_GUESSES_PER_IP_PER_MINUTE", 40, 1, 100000)
	c.GuessGlobalPerMin = l.integer("RATE_LIMIT_GUESSES_GLOBAL_PER_MINUTE", 600, 1, 1000000)
	c.AuthPerIPPer15Min = l.integer("RATE_LIMIT_AUTH_PER_IP_PER_15_MINUTES", 20, 1, 100000)
	c.NewSessionsPerIPPerHr = l.integer("RATE_LIMIT_NEW_SESSIONS_PER_IP_PER_HOUR", 60, 1, 100000)
	c.MaxGuessLength = l.integer("GUESS_MAX_LENGTH", 300, 40, 2000)

	c.AdminBootstrapUsername = l.str("ADMIN_BOOTSTRAP_USERNAME", "")
	c.AdminBootstrapEmail = l.str("ADMIN_BOOTSTRAP_EMAIL", "")
	c.AdminBootstrapPassword = l.str("ADMIN_BOOTSTRAP_PASSWORD", "")
	if (c.AdminBootstrapUsername != "") != (c.AdminBootstrapPassword != "") || (c.AdminBootstrapUsername != "") != (c.AdminBootstrapEmail != "") {
		l.fail("ADMIN_BOOTSTRAP_USERNAME, ADMIN_BOOTSTRAP_EMAIL and ADMIN_BOOTSTRAP_PASSWORD(_FILE) must be set together")
	}

	c.GuestRetentionDays = l.integer("GUEST_RETENTION_DAYS", 400, 7, 3650)
	c.SchedulerInterval = l.duration("SCHEDULER_INTERVAL", time.Minute)
	c.ShutdownGrace = l.duration("SHUTDOWN_GRACE_PERIOD", 25*time.Second)

	if len(l.errs) > 0 {
		return nil, errors.New("invalid configuration:\n  - " + strings.Join(l.errs, "\n  - "))
	}
	return c, nil
}
