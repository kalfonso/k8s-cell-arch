// Package config loads router settings from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime setting for the router.
type Config struct {
	ListenAddr  string // public proxy listener, e.g. ":8080"
	AdminAddr   string // admin/metrics listener, e.g. ":9090"
	DatabaseURL string // PostgreSQL DSN for the tenant registry

	// BaseDomain is the suffix used to derive the tenant from the Host header:
	// "<tenant>.<BaseDomain>" -> tenant.
	BaseDomain string

	// TenantHeader is the request header that may carry the tenant ID.
	// It is only honoured when TrustTenantHeader is true (e.g. behind an
	// authenticating gateway). It is always overwritten on the upstream request.
	TenantHeader      string
	TrustTenantHeader bool

	RefreshInterval time.Duration // fallback full reload of the registry
	ProxyTimeout    time.Duration // upstream response-header timeout

	HealthPath         string
	HealthInterval     time.Duration
	HealthTimeout      time.Duration
	UnhealthyThreshold int // consecutive failures before a cell is marked down
	HealthyThreshold   int // consecutive successes before a cell is marked up

	LogLevel string
}

// Load reads configuration from the environment, applying defaults.
func Load() (Config, error) {
	var errs []string
	c := Config{
		ListenAddr:         env("LISTEN_ADDR", ":8080"),
		AdminAddr:          env("ADMIN_ADDR", ":9090"),
		DatabaseURL:        env("DATABASE_URL", ""),
		BaseDomain:         strings.ToLower(strings.Trim(env("BASE_DOMAIN", "app.localhost"), ".")),
		TenantHeader:       env("TENANT_HEADER", "X-Tenant-ID"),
		TrustTenantHeader:  boolEnv("TRUST_TENANT_HEADER", false, &errs),
		RefreshInterval:    durEnv("REFRESH_INTERVAL", 30*time.Second, &errs),
		ProxyTimeout:       durEnv("PROXY_TIMEOUT", 30*time.Second, &errs),
		HealthPath:         env("HEALTH_PATH", "/__cell/healthz"),
		HealthInterval:     durEnv("HEALTH_INTERVAL", 5*time.Second, &errs),
		HealthTimeout:      durEnv("HEALTH_TIMEOUT", 2*time.Second, &errs),
		UnhealthyThreshold: intEnv("UNHEALTHY_THRESHOLD", 2, &errs),
		HealthyThreshold:   intEnv("HEALTHY_THRESHOLD", 1, &errs),
		LogLevel:           env("LOG_LEVEL", "info"),
	}
	if c.DatabaseURL == "" {
		errs = append(errs, "DATABASE_URL is required")
	}
	if c.BaseDomain == "" {
		errs = append(errs, "BASE_DOMAIN must not be empty")
	}
	if c.UnhealthyThreshold < 1 || c.HealthyThreshold < 1 {
		errs = append(errs, "health thresholds must be >= 1")
	}
	if len(errs) > 0 {
		return c, fmt.Errorf("invalid config: %s", strings.Join(errs, "; "))
	}
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func boolEnv(key string, def bool, errs *[]string) bool {
	v := env(key, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		*errs = append(*errs, fmt.Sprintf("%s: %v", key, err))
		return def
	}
	return b
}

func intEnv(key string, def int, errs *[]string) int {
	v := env(key, "")
	if v == "" {
		return def
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		*errs = append(*errs, fmt.Sprintf("%s: %v", key, err))
		return def
	}
	return i
}

func durEnv(key string, def time.Duration, errs *[]string) time.Duration {
	v := env(key, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		*errs = append(*errs, fmt.Sprintf("%s: invalid duration %q", key, v))
		return def
	}
	return d
}
