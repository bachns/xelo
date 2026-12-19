package web

import (
	"bytes"
	"embed"
	"strings"
)

//go:embed index.html
var IndexHTML []byte

//go:embed login.html
var LoginHTML []byte

//go:embed assets
var AssetsFS embed.FS

// LoginPage returns login.html with the enabled sign-in methods switched on.
func LoginPage(password, sso bool) []byte {
	var methods []string
	if password {
		methods = append(methods, "password")
	}
	if sso {
		methods = append(methods, "sso")
	}
	return bytes.Replace(LoginHTML, []byte(loginMethodsAttr), []byte(`data-auth="`+strings.Join(methods, " ")+`">`), 1)
}

// loginMethodsAttr is the <body> attribute as written in login.html.
const loginMethodsAttr = `data-auth="password">`
