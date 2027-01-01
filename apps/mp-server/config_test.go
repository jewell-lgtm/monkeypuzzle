package main

import (
	"encoding/base64"
	"testing"
)

func TestLoadConfig_Analytics(t *testing.T) {
	secret := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for key, value := range map[string]string{
		"PUBLIC_BASE_URL":      "https://mp.example.com",
		"DATABASE_URL":         "postgres://localhost/mp",
		"WORKOS_API_KEY":       "key",
		"WORKOS_CLIENT_ID":     "client",
		"AUTHKIT_DOMAIN":       "https://auth.example.com",
		"SESSION_SECRET":       secret,
		"TOKEN_ENCRYPTION_KEY": secret,
	} {
		t.Setenv(key, value)
	}

	for _, tc := range []struct{ name, scriptURL, websiteID string }{
		{"off by default", "", ""},
		{"configured", "https://analytics.example.com/script.js", "self-hosted-site"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ANALYTICS_SCRIPT_URL", tc.scriptURL)
			t.Setenv("ANALYTICS_WEBSITE_ID", tc.websiteID)
			cfg, err := LoadConfig()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AnalyticsScriptURL != tc.scriptURL || cfg.AnalyticsWebsiteID != tc.websiteID {
				t.Fatalf("analytics = %q, %q; want %q, %q",
					cfg.AnalyticsScriptURL, cfg.AnalyticsWebsiteID, tc.scriptURL, tc.websiteID)
			}
		})
	}
}
