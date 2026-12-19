package config

import "testing"

func TestLoadAuthPasswordFromEnv(t *testing.T) {
	t.Setenv("AUTH_PASSWORD", "my-secret")
	cfg := Load()
	if cfg.AuthPassword != "my-secret" {
		t.Fatalf("expected AUTH_PASSWORD=my-secret, got %q", cfg.AuthPassword)
	}
	if cfg.AuthPasswordGenerated {
		t.Fatal("expected AuthPasswordGenerated=false when AUTH_PASSWORD is set")
	}
}

func TestLoadAuthPasswordGeneratedWhenUnset(t *testing.T) {
	t.Setenv("AUTH_PASSWORD", "")
	cfg := Load()
	if len(cfg.AuthPassword) != 8 {
		t.Fatalf("expected generated 8-char password, got %q (len=%d)", cfg.AuthPassword, len(cfg.AuthPassword))
	}
	if !cfg.AuthPasswordGenerated {
		t.Fatal("expected AuthPasswordGenerated=true when AUTH_PASSWORD is empty")
	}
}

func TestWildcardAndExcludedTopics(t *testing.T) {
	t.Setenv("ALLOWED_TOPICS", "*")
	cfg := Load()

	if !cfg.HasWildcardTopics() {
		t.Fatal("expected HasWildcardTopics=true for *")
	}
	if !cfg.IsTopicAllowed("vgca_ads_logs") || !cfg.IsTopicAllowed("cdc.htkt.voicall") {
		t.Fatal("expected regular topics to be allowed")
	}
	if cfg.IsTopicAllowed("__consumer_offsets") || cfg.IsTopicAllowed("_schemas") || cfg.IsTopicAllowed("_cdc.connect.offsets") {
		t.Fatal("expected underscore-prefixed internal topics to be excluded by default")
	}
	if cfg.IsTopicAllowed("connect-offsets") || cfg.IsTopicAllowed("connect-status") {
		t.Fatal("expected connect-* topics to be excluded by default")
	}
}

func TestPrefixWildcardAndCustomExcludes(t *testing.T) {
	t.Setenv("ALLOWED_TOPICS", "va.nginx.*,vgca_*")
	t.Setenv("EXCLUDED_TOPICS", "va.nginx.gmon-unknown")
	cfg := Load()

	if !cfg.IsTopicAllowed("va.nginx.tsa") || !cfg.IsTopicAllowed("vgca_ads_logs") {
		t.Fatal("expected matching wildcard topics to be allowed")
	}
	if cfg.IsTopicAllowed("va.nginx.gmon-unknown") {
		t.Fatal("expected explicitly excluded topic to be rejected")
	}
	if cfg.IsTopicAllowed("cdc.ctsbmtt.hosos") {
		t.Fatal("expected non-matching topic to be rejected")
	}
}

func TestSSODoesNotGenerateAPassword(t *testing.T) {
	t.Setenv("AUTH_PASSWORD", "")
	t.Setenv("OIDC_ISSUER", "https://sso.example.com/realms/acme")
	t.Setenv("OIDC_ALLOWED_ROLES", "viewer, admin")
	t.Setenv("PUBLIC_URL", "https://logs.example.com/")
	if got := Load().OIDC.Name; got != "SSO" {
		t.Fatalf("unexpected default SSO name %q", got)
	}
	t.Setenv("OIDC_NAME", "ACME SSO")
	cfg := Load()
	if cfg.AuthPassword != "" || cfg.AuthPasswordGenerated {
		t.Fatalf("expected no password with SSO, got %q", cfg.AuthPassword)
	}
	if !cfg.OIDC.Enabled() || len(cfg.OIDC.AllowedRoles) != 2 || cfg.OIDC.PublicURL != "https://logs.example.com" || cfg.OIDC.Name != "ACME SSO" {
		t.Fatalf("unexpected SSO settings: %+v", cfg.OIDC)
	}
}
