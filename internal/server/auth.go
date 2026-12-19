package server

import (
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/auth"
	"github.com/mostlygeek/llama-swap/internal/chain"
	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/logmon"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

// globalAuthPathSkips lists routes that bypass auth entirely, even when
// apiKeys or auth.username/password is configured: they return no
// sensitive data, and gating them risks crashlooping health-probed
// deployments (load balancers, k8s liveness/readiness probes).
var globalAuthPathSkips = []string{"/health", "/wol-health"}

// globalAuthPublicHubReads lists read-only Discover endpoints that bypass
// auth. They proxy only public HuggingFace data (repo listings, file lists,
// model cards), so anonymous visitors can browse and compare models without
// credentials. Everything that touches this machine (downloads, deletes,
// hardware details) stays gated, as do the settings endpoints.
var globalAuthPublicHubReads = []string{
	"/api/hub/popular",
	"/api/hub/search",
	"/api/hub/repo/",
	"/api/hub/detail/",
}

// isPublicHubRead reports whether r is an anonymous-safe Discover read: a
// GET (or HEAD) of a public hub listing. Mutating hub calls (POST download,
// cancel, clear, delete) and operational reads (downloads, hardware) are not
// listed and stay gated.
func isPublicHubRead(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	for _, path := range globalAuthPublicHubReads {
		if strings.HasSuffix(path, "/") {
			if strings.HasPrefix(r.URL.Path, path) {
				return true
			}
		} else if r.URL.Path == path {
			return true
		}
	}
	return false
}

// CreateGlobalAuthMiddleware returns middleware that gates every request
// llama-swap serves (the UI, /metrics, and inference/API routes alike)
// when either apiKeys or auth.username/password is configured. /health and
// /wol-health are always exempt (see globalAuthPathSkips), as are the
// read-only Discover endpoints (see globalAuthPublicHubReads), regardless of
// configuration. Health probes return no sensitive data and are relied on by
// monitoring/load balancers; Discover reads proxy only public HuggingFace
// data. A request to any other route is
// admitted if it presents *either* a valid API key (Authorization: Bearer,
// Authorization: Basic password field, or x-api-key, unchanged from
// before) *or* valid HTTP Basic Auth username/password. When neither
// apiKeys nor auth is configured it is a pass-through (today's
// default-allow behavior). On success the auth headers are stripped so
// they never leak to upstream.
func CreateGlobalAuthMiddleware(cfg config.Config) chain.Middleware {
	keys := cfg.RequiredAPIKeys
	username := cfg.Auth.Username
	password := cfg.Auth.Password
	authEnabled := username != "" || password != ""

	return func(next http.Handler) http.Handler {
		if len(keys) == 0 && !authEnabled {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, path := range globalAuthPathSkips {
				if r.URL.Path == path {
					next.ServeHTTP(w, r)
					return
				}
			}
			if isPublicHubRead(r) {
				next.ServeHTTP(w, r)
				return
			}

			provided := extractAPIKey(r)
			for _, entry := range keys {
				if provided != "" && provided == entry.Key {
					if isCrossSiteBasicAuth(r) {
						swaputil.SendResponse(w, r, http.StatusForbidden, "forbidden: cross-site request with browser credentials")
						return
					}
					r.Header.Del("Authorization")
					r.Header.Del("x-api-key")
					next.ServeHTTP(w, r)
					return
				}
			}

			if authEnabled {
				if u, p, ok := r.BasicAuth(); ok &&
					subtle.ConstantTimeCompare([]byte(u), []byte(username)) == 1 &&
					subtle.ConstantTimeCompare([]byte(p), []byte(password)) == 1 {
					if isCrossSiteBasicAuth(r) {
						swaputil.SendResponse(w, r, http.StatusForbidden, "forbidden: cross-site request with browser credentials")
						return
					}
					r.Header.Del("Authorization")
					r.Header.Del("x-api-key")
					next.ServeHTTP(w, r)
					return
				}
			}

			w.Header().Set("WWW-Authenticate", `Basic realm="llama-swap"`)
			swaputil.SendResponse(w, r, http.StatusUnauthorized, "unauthorized: invalid or missing credentials")
		})
	}
}

// extractAPIKey pulls a candidate API key from the request, preferring Basic,
// then Bearer, then x-api-key.
func extractAPIKey(r *http.Request) string {
	var bearerKey, basicKey string
	if auth := r.Header.Get("Authorization"); auth != "" {
		if strings.HasPrefix(auth, "Bearer ") {
			bearerKey = strings.TrimPrefix(auth, "Bearer ")
		} else if strings.HasPrefix(auth, "Basic ") {
			encoded := strings.TrimPrefix(auth, "Basic ")
			if decoded, err := base64.StdEncoding.DecodeString(encoded); err == nil {
				if parts := strings.SplitN(string(decoded), ":", 2); len(parts) == 2 {
					basicKey = parts[1] // password field is the API key
				}
			}
		}
	}

	switch {
	case basicKey != "":
		return basicKey
	case bearerKey != "":
		return bearerKey
	default:
		return r.Header.Get("x-api-key")
	}
}

// CreateAuthMiddleware returns middleware that runs the auth hooks in order.
// The first hook to allow the request lets it through, carrying that hook's
// Identity, grants included. A request no hook allows gets a 401, and a hook error a 500.
//
// Each hook gets its own Identity, so what a hook that didn't allow the
// request recorded, grants included, never reaches the handlers.
//
// After a hook allows a request with a Basic credential, the cross-site
// check below still applies: the browser may have attached that credential
// to a request another site started.
//
// Then every grant hook runs and adds the grants of what matched, before the
// Identity is sealed. Grant hooks never let in a request the chain refused.
func CreateAuthMiddleware(hooks []auth.Hook, grantHooks []auth.GrantHook, logger *logmon.Monitor) chain.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r, credentials := uiSessionAuthRequests(r)
			for _, h := range hooks {
				id := &auth.Identity{}
				d, err := h.Auth(credentials, id)
				if err != nil {
					logger.Errorf("auth.%s failed on %s %s: %v", h.Name(), r.Method, r.URL.Path, err)
					swaputil.SendResponse(w, r, http.StatusInternalServerError, "internal error: auth check failed")
					return
				}
				if d != auth.Allow {
					logger.Debugf("auth.%s: %s %s %s", h.Name(), d, r.Method, r.URL.Path)
					continue
				}
				logger.Debugf("auth.%s: allow %s %s (credential: %s, subject: %q, grants: %s)", h.Name(), r.Method, r.URL.Path, id.Credential(), id.Subject(), id.Grants())
				if id.Credential() == auth.CredentialBasic && isCrossSiteBasicAuth(r) {
					swaputil.SendResponse(w, r, http.StatusForbidden, "forbidden: cross-site request with browser credentials")
					return
				}
				for _, p := range grantHooks {
					bag, err := p.Grants(r, id)
					if err != nil {
						logger.Errorf("%s failed on %s %s: %v", p.Name(), r.Method, r.URL.Path, err)
						swaputil.SendResponse(w, r, http.StatusInternalServerError, "internal error: grant check failed")
						return
					}
					if bag != nil {
						logger.Debugf("%s: match %s %s (adds: %s)", p.Name(), r.Method, r.URL.Path, bag)
						id.Grants().Merge(bag)
					}
				}
				r = r.WithContext(auth.NewContext(r.Context(), id))
				auth.StripUngrantedHeaderFlags(r)
				next.ServeHTTP(w, r)
				return
			}

			logger.Infof("unauthorized: %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)
			challenge := `Basic realm="llama-swap"`
			if r.Header.Get(uiRequestHeader) == "1" || r.URL.Path == uiSessionPath ||
				r.Header.Get("Sec-Fetch-Mode") != "" ||
				(r.Header.Get("Origin") != "" && swaputil.IsWebSocketUpgrade(r)) {
				challenge = `Bearer realm="llama-swap"`
			}
			w.Header().Set("WWW-Authenticate", challenge)
			swaputil.SendResponse(w, r, http.StatusUnauthorized, "unauthorized: invalid or missing API key")
		})
	}
}

// isCrossSiteBasicAuth reports a request that carries Basic credentials and
// that another site started (GHSA-g4gp-qf3f-4x4w). After a user logs in through
// the browser's Basic-auth prompt, the browser attaches those credentials to
// every request to this host, including image loads and form posts started by
// any other web page. CORS keeps that page from reading responses, but the
// request still runs (unload, pause, a generation).
//
// Bearer and x-api-key credentials cannot be attached by another page without
// a CORS preflight, so they are not affected, nor are non-browser clients,
// which send neither Sec-Fetch-Site nor Origin.
func isCrossSiteBasicAuth(r *http.Request) bool {
	scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "basic") {
		return false
	}

	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "cross-site", "same-site":
		// A link from another site to the UI is fine; it only renders pages.
		if r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Mode") == "navigate" &&
			(r.URL.Path == "/ui" || strings.HasPrefix(r.URL.Path, "/ui/")) {
			return false
		}
		return true
	}

	// Browsers without Fetch Metadata: compare Origin with Host on requests
	// that change state.
	origin := r.Header.Get("Origin")
	if origin == "" || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	u, err := url.Parse(origin)
	return err != nil || !strings.EqualFold(u.Host, r.Host)
}

// CreateRequestContextMiddleware returns middleware that extracts model and
// auth info from the request into the context. Requests where no model can be
// identified are rejected with a 404, and bodies over the size cap with a 413.
//
// JSON and multipart bodies without a Content-Length are first read here, so
// this is where their size cap is usually hit.
func CreateRequestContextMiddleware(cfg config.Config) chain.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = markInflightStart(r)
			data, err := swaputil.FetchContext(r, cfg)
			if err != nil {
				if bodyErr := bodyTooLargeFrom(err); bodyErr != nil {
					swaputil.SendResponse(w, r, bodyErr.status, bodyErr.message)
					return
				}
				swaputil.SendError(w, r, swaputil.ErrNoModelInContext)
				return
			}
			_ = data
			next.ServeHTTP(w, r)
		})
	}
}
