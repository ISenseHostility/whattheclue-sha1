package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, env map[string]string, files map[string]string) (*Config, error) {
	t.Helper()
	return LoadFrom(
		func(k string) string { return env[k] },
		func(p string) ([]byte, error) {
			if v, ok := files[p]; ok {
				return []byte(v), nil
			}
			return nil, errors.New("no such file")
		},
	)
}

func production() map[string]string {
	return map[string]string{
		"APP_ENV":           "production",
		"APP_PUBLIC_URL":    "https://whattheclue.com",
		"DATABASE_URL":      "postgres://wtc:secret@db:5432/wtc",
		"AI_PROVIDER":       "anthropic",
		"ANTHROPIC_API_KEY": "sk-ant-test",
		"SESSION_SECRET":    strings.Repeat("s", 48),
	}
}

func TestDefaultsMatchTheDocumentedConfiguration(t *testing.T) {
	c, err := load(t, production(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Generation.Model != "claude-sonnet-5-5" || c.Generation.Effort != "high" || c.Generation.MaxTokens != 16000 {
		t.Errorf("generation = %+v", c.Generation)
	}
	if c.Validation.Model != "claude-sonnet-5-5" || c.Validation.Effort != "high" || c.Validation.MaxTokens != 16000 {
		t.Errorf("validation = %+v", c.Validation)
	}
	if c.Evaluation.Model != "claude-haiku-5-5" || c.Evaluation.Effort != "medium" || c.Evaluation.MaxTokens != 2048 {
		t.Errorf("evaluation = %+v", c.Evaluation)
	}
	if c.FallbackEnabled {
		t.Error("the evaluation fallback must be off by default")
	}
	if !c.PromptCaching || !c.GenerationEnabled {
		t.Error("prompt caching and generation should default to on")
	}
	if c.GenerationTimeout != 300*time.Second || c.EvaluationTimeout != 30*time.Second {
		t.Errorf("timeouts = %v / %v", c.GenerationTimeout, c.EvaluationTimeout)
	}
	if c.AIMaxConcurrent != 10 || c.AIDailyBudgetUSD != 10 || c.BufferDays != 14 {
		t.Errorf("limits = %d / %v / %d", c.AIMaxConcurrent, c.AIDailyBudgetUSD, c.BufferDays)
	}
	if c.Timezone.String() != "Europe/Amsterdam" || c.Port != 8080 {
		t.Errorf("timezone = %s, port = %d", c.Timezone, c.Port)
	}
	if !c.SessionCookieSecure || c.NoIndex || c.SeedMysteries {
		t.Errorf("production defaults: secure=%v noindex=%v seeds=%v", c.SessionCookieSecure, c.NoIndex, c.SeedMysteries)
	}
	if c.PublicBase() != "https://whattheclue.com" {
		t.Errorf("public base = %q", c.PublicBase())
	}
}

func TestMockProviderIsRefusedInProduction(t *testing.T) {
	env := production()
	env["AI_PROVIDER"] = "mock"
	delete(env, "ANTHROPIC_API_KEY")
	_, err := load(t, env, nil)
	if err == nil || !strings.Contains(err.Error(), "AI_PROVIDER=mock is not allowed") {
		t.Fatalf("err = %v", err)
	}
}

func TestProductionRequiresRealSecrets(t *testing.T) {
	cases := map[string]func(map[string]string){
		"ANTHROPIC_API_KEY":     func(e map[string]string) { delete(e, "ANTHROPIC_API_KEY") },
		"SESSION_SECRET":        func(e map[string]string) { e["SESSION_SECRET"] = "short" },
		"APP_PUBLIC_URL":        func(e map[string]string) { delete(e, "APP_PUBLIC_URL") },
		"DATABASE_URL":          func(e map[string]string) { delete(e, "DATABASE_URL") },
		"SESSION_COOKIE_SECURE": func(e map[string]string) { e["SESSION_COOKIE_SECURE"] = "false" },
	}
	for want, mutate := range cases {
		t.Run(want, func(t *testing.T) {
			env := production()
			mutate(env)
			_, err := load(t, env, nil)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want mention of %s", err, want)
			}
		})
	}
}

func TestAllProblemsAreReportedTogether(t *testing.T) {
	env := production()
	env["APP_PORT"] = "eighty"
	env["APP_TIMEZONE"] = "Mars/Olympus"
	env["AI_EVALUATION_EFFORT"] = "extreme"
	_, err := load(t, env, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"APP_PORT", "APP_TIMEZONE", "AI_EVALUATION_EFFORT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
}

func TestSecretsFromFiles(t *testing.T) {
	env := production()
	delete(env, "ANTHROPIC_API_KEY")
	delete(env, "SESSION_SECRET")
	env["ANTHROPIC_API_KEY_FILE"] = "/run/secrets/anthropic_api_key"
	env["SESSION_SECRET_FILE"] = "/run/secrets/session_secret"
	c, err := load(t, env, map[string]string{
		"/run/secrets/anthropic_api_key": "sk-ant-from-file\n",
		"/run/secrets/session_secret":    strings.Repeat("f", 40) + "\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.AnthropicAPIKey != "sk-ant-from-file" {
		t.Errorf("api key = %q (trailing newline must be trimmed)", c.AnthropicAPIKey)
	}
	if c.SessionSecret != strings.Repeat("f", 40) {
		t.Errorf("session secret not read from file")
	}

	env["ANTHROPIC_API_KEY_FILE"] = "/run/secrets/missing"
	if _, err := load(t, env, nil); err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY_FILE") {
		t.Errorf("unreadable secret file: err = %v", err)
	}
}

func TestStagingDefaults(t *testing.T) {
	env := production()
	env["APP_ENV"] = "staging"
	env["APP_PUBLIC_URL"] = "https://staging.whattheclue.com"
	env["AI_PROVIDER"] = "mock"
	delete(env, "ANTHROPIC_API_KEY")
	c, err := load(t, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.NoIndex {
		t.Error("staging must not be indexed by default")
	}
	if c.AIProvider != ProviderMock {
		t.Error("staging may use the mock provider")
	}
}

func TestTrustedProxies(t *testing.T) {
	env := production()
	env["TRUSTED_PROXIES"] = "10.0.0.0/8, 172.16.5.4"
	c, err := load(t, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.TrustedProxies) != 2 || c.TrustedProxies[0].String() != "10.0.0.0/8" || c.TrustedProxies[1].String() != "172.16.5.4/32" {
		t.Errorf("trusted proxies = %v", c.TrustedProxies)
	}
	env["TRUSTED_PROXIES"] = "not-an-ip"
	if _, err := load(t, env, nil); err == nil {
		t.Error("invalid TRUSTED_PROXIES accepted")
	}
}

func TestFallbackIsOptIn(t *testing.T) {
	env := production()
	c, err := load(t, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.FallbackEnabled {
		t.Fatal("fallback enabled without AI_FALLBACK_ENABLED=true")
	}
	env["AI_FALLBACK_ENABLED"] = "true"
	env["AI_FALLBACK_MODEL"] = "claude-sonnet-5-5"
	env["AI_FALLBACK_EFFORT"] = "low"
	c, err = load(t, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.FallbackEnabled || c.Fallback.Model != "claude-sonnet-5-5" || c.Fallback.Effort != "low" {
		t.Errorf("fallback = %v %+v", c.FallbackEnabled, c.Fallback)
	}
	if c.Fallback.MaxTokens != c.Evaluation.MaxTokens {
		t.Errorf("fallback max tokens = %d, want the evaluation limit", c.Fallback.MaxTokens)
	}
}

func TestBootstrapAdminNeedsAllThreeValues(t *testing.T) {
	env := production()
	env["ADMIN_BOOTSTRAP_USERNAME"] = "root"
	if _, err := load(t, env, nil); err == nil || !strings.Contains(err.Error(), "ADMIN_BOOTSTRAP") {
		t.Errorf("err = %v", err)
	}
}

func TestLocaleIsValidated(t *testing.T) {
	for _, ok := range []string{"en", "en-GB", "nl-NL", "zh-Hant-TW"} {
		if _, err := load(t, map[string]string{"DATABASE_URL": "postgres://u:p@h/d", "APP_LOCALE": ok}, nil); err != nil {
			t.Errorf("APP_LOCALE=%q should be accepted: %v", ok, err)
		}
	}
	for _, bad := range []string{"english", "en_GB", "<script>", "e"} {
		if _, err := load(t, map[string]string{"DATABASE_URL": "postgres://u:p@h/d", "APP_LOCALE": bad}, nil); err == nil {
			t.Errorf("APP_LOCALE=%q should be rejected", bad)
		}
	}
}
