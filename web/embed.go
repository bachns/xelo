package web

import (
	"bytes"
	"embed"
	"html"
	"strings"
)

//go:embed index.html
var IndexHTML []byte

//go:embed login.html
var LoginHTML []byte

//go:embed assets
var AssetsFS embed.FS

// LoginPage returns login.html with the enabled sign-in methods switched on.
// ssoName is shown on the SSO button; empty means SSO is off.
func LoginPage(password bool, ssoName string) []byte {
	var methods []string
	if password {
		methods = append(methods, "password")
	}
	if ssoName != "" {
		methods = append(methods, "sso")
	}
	page := bytes.Replace(LoginHTML, []byte(loginMethodsAttr), []byte(`data-auth="`+strings.Join(methods, " ")+`">`), 1)
	return bytes.Replace(page, []byte(ssoLabel), []byte("Sign in with "+html.EscapeString(ssoName)+"<"), 1)
}

// Placeholders as written in login.html.
const (
	loginMethodsAttr = `data-auth="password">`
	ssoLabel         = "Sign in with SSO<"
)
