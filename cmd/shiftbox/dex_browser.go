package main

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/jflatten/ShiftBox/internal/app"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

var errDexBrowserAccess = errors.New("local authentication attempt is unavailable")

// dexBrowserHandler exposes only Dex's interactive routes. The native factor
// pages can persist enrollment, so admission happens before Dex handles them.
func dexBrowserHandler(issuer, target *url.URL, transport http.RoundTripper, login *app.SetupLogin) http.Handler {
	upstream := httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(target)
			proxy.Sanitize(req.Out)
			req.Out.Header.Del("Authorization")
			cookies := req.Out.Cookies()
			req.Out.Header.Del("Cookie")
			for _, c := range cookies {
				if !privateDexCookie(c.Name) {
					req.Out.AddCookie(c)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, errDexBrowserAccess) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || r.Host != issuer.Host {
			w.WriteHeader(http.StatusMisdirectedRequest)
			return
		}
		route, ok := strings.CutPrefix(r.URL.Path, issuer.Path)
		if !ok || path.Clean(route) != route || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		silent := login.SilentConnector(r)
		if silent != "" && route == "/callback" && r.Method == "GET" && r.URL.Query().Has("error") {
			// No authorization code can be accepted on this path.
			w.Header().Set("Referrer-Policy", "no-referrer")
			http.Redirect(w, r, app.ExternalLoginFallback(singleDexValue(r.URL.Query(), "error")), http.StatusSeeOther)
			return
		}
		var bind bool
		switch {
		case route == "/mfa" || route == "/mfa/totp":
			if r.Method != http.MethodGet && (r.Method != http.MethodPost || route != "/mfa/totp") {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			id := singleDexValue(r.URL.Query(), "req")
			if login.TOTP == nil || login.MFAAccess == nil || id == "" ||
				(r.Method == http.MethodPost && dexForm(r, "totp") == nil) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			// Keep reset and policy confirmation ordered with the whole native
			// request, including Dex reading or creating the enrollment.
			if login.LockLocalCredentials != nil {
				release := login.LockLocalCredentials()
				defer release()
			}
			if !login.MFAAccess(r, id, "") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		case route == "/auth/local":
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			bind = r.URL.Query().Get("client_id") == identity.LocalTOTPClientID
			if bind && (login.TOTP == nil || login.BindMFARequest == nil) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		case route == "/auth/local/login" && r.Method == http.MethodPost && login.MFAAccess != nil:
			id := singleDexValue(r.URL.Query(), "state")
			email := singleDexValue(dexForm(r, "login", "password", "remember_me"), "login")
			if id == "" || email == "" || !login.MFAAccess(r, id, email) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		case route == "/auth", strings.HasPrefix(route, "/auth/"), route == "/approval", route == "/callback",
			strings.HasPrefix(route, "/callback/"), strings.HasPrefix(route, "/static/"), strings.HasPrefix(route, "/theme/"):
		default:
			http.NotFound(w, r)
			return
		}

		// The policy binder needs the original browser cookies. They are
		// deliberately absent from the request forwarded to the private IdP.
		requestProxy := upstream
		requestProxy.ModifyResponse = func(resp *http.Response) error {
			cookies := resp.Header.Values("Set-Cookie")
			resp.Header.Del("Set-Cookie")
			for _, cookie := range cookies {
				name, _, ok := strings.Cut(cookie, "=")
				if ok && !privateDexCookie(strings.TrimSpace(name)) {
					resp.Header.Add("Set-Cookie", cookie)
				}
			}
			// Dex must start a new connector exchange. Only the upstream IdP
			// receives prompt=none, so a broker session cannot satisfy it.
			if silent != "" && (route == "/auth/"+silent || route == "/auth") && resp.StatusCode >= 300 && resp.StatusCode < 400 {
				location, err := url.Parse(resp.Header.Get("Location"))
				if err != nil {
					return errDexBrowserAccess
				}
				if location.Scheme == "https" && location.Host != issuer.Host {
					q := location.Query()
					q.Set("prompt", "none")
					location.RawQuery = q.Encode()
					resp.Header.Set("Location", location.String())
				}
			}
			if !bind || resp.StatusCode < 300 || resp.StatusCode >= 400 {
				return nil
			}
			location, err := url.Parse(resp.Header.Get("Location"))
			if err != nil || location.Host != "" || location.Scheme != "" || location.Path != issuer.Path+"/auth/local/login" {
				return errDexBrowserAccess
			}
			id := singleDexValue(location.Query(), "state")
			if id == "" || !login.BindMFARequest(r, id) {
				return errDexBrowserAccess
			}
			return nil
		}
		requestProxy.ServeHTTP(w, r)
	})
}

func privateDexCookie(name string) bool {
	lower := strings.ToLower(name)
	return name == "dex_session" || strings.HasPrefix(lower, "__secure-shiftbox-") ||
		strings.HasPrefix(lower, "__host-shiftbox-") || strings.HasPrefix(lower, "__secure-shiftbox_") ||
		strings.HasPrefix(lower, "__host-shiftbox_") || strings.HasPrefix(lower, "shiftbox_")
}

func singleDexValue(values url.Values, key string) string {
	if len(values[key]) != 1 {
		return ""
	}
	return values[key][0]
}

// dexForm keeps native form bodies intact and ensures Dex and the gate agree
// about request identity. In particular FormValue accepts body fields before
// query fields, while Dex's generated forms put their protocol state in the URL.
func dexForm(r *http.Request, fields ...string) url.Values {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/x-www-form-urlencoded" {
		return nil
	}
	const limit = 32 << 10
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil
	}
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil
	}
	query := r.URL.Query()
	for key, vs := range values {
		if !slices.Contains(fields, key) || len(vs) != 1 {
			return nil
		}
	}
	for _, key := range fields {
		if query.Has(key) {
			return nil
		}
	}
	return values
}
