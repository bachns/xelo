package config

import (
	"os"
	"path"
	"strconv"
	"strings"

	"xelo/internal/auth"
)

const DefaultExcludedTopics = "_*,connect-*"

type Config struct {
	ListenAddr            string
	Brokers               []string
	AllowedTopics         []string
	ExcludedTopics        []string
	DefaultTopic          string
	DefaultRate           int
	DemoMode              bool
	DemoRate              int // demo records per second per topic (load testing)
	AuthPassword          string
	AuthPasswordGenerated bool
	OIDC                  auth.OIDCConfig // Keycloak single sign-on
}

func Load() Config {
	brokersRaw := getEnv("REDPANDA_BROKERS", "192.0.2.44:9092,192.0.2.45:9092,192.0.2.46:9092")
	topicsRaw := getEnv("ALLOWED_TOPICS", "vgca_ads_logs,va.nginx.ocsp,va.nginx.tsa,va.nginx.gmon,va.nginx.crt,va.nginx.crl,service_status")
	defaultTopic := getEnv("DEFAULT_TOPIC", "vgca_ads_logs")

	excludedRaw := DefaultExcludedTopics
	if v, ok := os.LookupEnv("EXCLUDED_TOPICS"); ok {
		excludedRaw = strings.TrimSpace(v)
	}

	allowed := splitCSV(topicsRaw)
	if len(allowed) == 0 {
		allowed = []string{defaultTopic}
	}

	// Ensure defaultTopic is present when ALLOWED_TOPICS is a static list.
	if !hasWildcard(allowed) {
		found := false
		for _, t := range allowed {
			if t == defaultTopic {
				found = true
				break
			}
		}
		if !found && defaultTopic != "" {
			allowed = append([]string{defaultTopic}, allowed...)
		}
	}

	authPassword := strings.TrimSpace(os.Getenv("AUTH_PASSWORD"))
	oidcCfg := auth.OIDCConfig{
		Name:         getEnv("OIDC_NAME", "SSO"),
		Issuer:       getEnv("OIDC_ISSUER", ""),
		ClientID:     getEnv("OIDC_CLIENT_ID", ""),
		ClientSecret: getEnv("OIDC_CLIENT_SECRET", ""),
		AllowedRoles: splitCSV(os.Getenv("OIDC_ALLOWED_ROLES")),
		PublicURL:    strings.TrimRight(getEnv("PUBLIC_URL", ""), "/"),
	}

	// With SSO, the password is an opt-in fallback: never make one up.
	generated := false
	if authPassword == "" && !oidcCfg.Enabled() {
		authPassword = auth.GeneratePassword(8)
		generated = true
	}

	return Config{
		ListenAddr:            getEnv("LISTEN_ADDR", ":8080"),
		Brokers:               splitCSV(brokersRaw),
		AllowedTopics:         allowed,
		ExcludedTopics:        splitCSV(excludedRaw),
		DefaultTopic:          defaultTopic,
		DefaultRate:           getEnvInt("DEFAULT_RATE", 60),
		DemoMode:              getEnvBool("DEMO_MODE", false),
		DemoRate:              getEnvInt("DEMO_RATE", 25),
		AuthPassword:          authPassword,
		AuthPasswordGenerated: generated,
		OIDC:                  oidcCfg,
	}
}

func (c Config) HasWildcardTopics() bool {
	return hasWildcard(c.AllowedTopics)
}

func (c Config) IsTopicAllowed(topic string) bool {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return false
	}
	for _, ex := range c.ExcludedTopics {
		if matchPattern(ex, topic) {
			return false
		}
	}
	for _, pat := range c.AllowedTopics {
		if matchPattern(pat, topic) {
			return true
		}
	}
	return false
}

func hasWildcard(patterns []string) bool {
	for _, p := range patterns {
		if strings.ContainsAny(p, "*?[") {
			return true
		}
	}
	return false
}

func matchPattern(pattern, name string) bool {
	if pattern == "*" {
		return true
	}
	if !strings.ContainsAny(pattern, "*?[") {
		return pattern == name
	}
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if v := strings.TrimSpace(strings.ToLower(os.Getenv(key))); v != "" {
		return v == "1" || v == "true" || v == "yes"
	}
	return fallback
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}
