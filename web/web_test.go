package web

import (
	"bytes"
	"strings"
	"testing"
)

// The brand assets are referenced from both pages and from /favicon.ico, so a
// missing or mislabelled file would silently break the tab icon.
func TestBrandAssetsEmbedded(t *testing.T) {
	for _, name := range []string{
		"favicon.svg", "favicon.ico", "apple-touch-icon.png", "icon-192.png", "icon-512.png",
		"xelo-mark.svg", "xelo-logo-dark.svg", "xelo-logo-light.svg", "site.webmanifest",
	} {
		data, err := AssetsFS.ReadFile("assets/brand/" + name)
		if err != nil || len(data) == 0 {
			t.Fatalf("assets/brand/%s missing or empty: %v", name, err)
		}
		switch {
		case strings.HasSuffix(name, ".ico"):
			if !bytes.HasPrefix(data, []byte{0, 0, 1, 0}) {
				t.Fatalf("%s is not an ICO file", name)
			}
		case strings.HasSuffix(name, ".png"):
			if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
				t.Fatalf("%s is not a PNG file", name)
			}
		case strings.HasSuffix(name, ".svg"):
			if !bytes.Contains(data, []byte("<svg")) {
				t.Fatalf("%s is not an SVG file", name)
			}
		}
	}
}

func TestPagesLinkTheFavicon(t *testing.T) {
	for name, page := range map[string][]byte{"index.html": IndexHTML, "login.html": LoginHTML} {
		for _, want := range []string{`/assets/brand/favicon.svg`, `/favicon.ico`, `apple-touch-icon`} {
			if !bytes.Contains(page, []byte(want)) {
				t.Fatalf("%s does not reference %s", name, want)
			}
		}
	}
}

func TestLoginPageMethods(t *testing.T) {
	for _, tc := range []struct {
		password, sso bool
		want          string
	}{
		{true, false, `<body data-auth="password">`},
		{false, true, `<body data-auth="sso">`},
		{true, true, `<body data-auth="password sso">`},
	} {
		if !bytes.Contains(LoginPage(tc.password, tc.sso), []byte(tc.want)) {
			t.Errorf("LoginPage(%v, %v) lacks %s", tc.password, tc.sso, tc.want)
		}
	}
}
