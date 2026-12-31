package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/auth"
)

const maxBody = 4 << 10

// Auth checks logins and sessions; *auth.Service has it.
type Auth interface {
	Login(ctx context.Context, from netip.Addr, account, password string) (string, error)
	Account(ctx context.Context, token string) (account string, renewed bool, err error)
	Logout(ctx context.Context, token string) error
}

type accountKey struct{}

// account is the logged-in account of a request that passed requireSession.
func account(ctx context.Context) string {
	name, _ := ctx.Value(accountKey{}).(string)
	return name
}

// sessionRoutes adds /v1/session.
func (d Deps) sessionRoutes(mux *http.ServeMux) {
	mux.Handle("POST /v1/session", noStore(sameOrigin(d.login)))
	mux.Handle("GET /v1/session", noStore(d.requireSession(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"name": account(r.Context())})
	})))
	mux.Handle("DELETE /v1/session", noStore(sameOrigin(d.requireSession(d.logout))))
	mux.Handle("/v1/session", noStore(methodNotAllowed("GET, HEAD, POST, DELETE")))
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin refuses a change asked for by another site's page. Every route
// that changes something needs it.
func sameOrigin(next http.HandlerFunc) http.HandlerFunc {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "cross_origin", "Request from another origin refused")
	}))
	return protection.Handler(next).ServeHTTP
}

// requireSession answers 401 without a valid session, and otherwise puts the
// account name in the request context.
func (d Deps) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, err := "", auth.ErrNoSession
		if c, cookieErr := r.Cookie(d.cookieName()); cookieErr == nil {
			var renewed bool
			name, renewed, err = d.Auth.Account(r.Context(), c.Value)
			if renewed {
				http.SetCookie(w, d.cookie(c.Value, int(auth.SessionLifetime/time.Second)))
			}
		}
		switch {
		case errors.Is(err, auth.ErrNoSession):
			writeError(w, http.StatusUnauthorized, "unauthorized", "Log in first")
		case err != nil:
			d.internalError(w, r, "reading the session", err)
		default:
			next(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, name)))
		}
	}
}

// readJSON reads a body that is exactly one object with known fields into v.
// If it cannot, it answers, naming the expected shape, and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any, shape string) bool {
	return readJSONUpTo(w, r, v, shape, maxBody)
}

// readJSONUpTo is readJSON for the routes that take a longer body.
func readJSONUpTo(w http.ResponseWriter, r *http.Request, v any, shape string, limit int64) bool {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		// Only the end of the body may follow the object.
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			err = nil
		} else if err == nil {
			err = errors.New("trailing data")
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large")
		return false
	}
	if err != nil {
		writeInvalidBody(w, shape)
		return false
	}
	return true
}

func writeInvalidBody(w http.ResponseWriter, shape string) {
	writeError(w, http.StatusBadRequest, "invalid_body", "Body must be "+shape)
}

func (d Deps) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body, `{"name": "...", "password": "..."}`) {
		return
	}

	token, err := d.Auth.Login(r.Context(), d.clientAddr(r), body.Name, body.Password)
	// Anything else typed as a name could be a password, so it is not logged.
	known := ""
	if auth.IsAccount(body.Name) {
		known = body.Name
	}
	log := d.Logger.With("request_id", requestID(r.Context()), "account", known)

	var limited *auth.LimitError
	switch {
	case err == nil:
		log.InfoContext(r.Context(), "login succeeded")
		http.SetCookie(w, d.cookie(token, int(auth.SessionLifetime/time.Second)))
		writeJSON(w, http.StatusOK, map[string]string{"name": body.Name})
	case errors.Is(err, auth.ErrCredentials):
		log.WarnContext(r.Context(), "login failed")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Wrong name or password")
	case errors.As(err, &limited):
		log.WarnContext(r.Context(), "login refused: too many failures")
		retryAfter(w, limited.RetryAfter)
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "Too many failed logins, try again later")
	case errors.Is(err, auth.ErrBusy):
		log.WarnContext(r.Context(), "login refused: busy")
		retryAfter(w, time.Second)
		writeError(w, http.StatusServiceUnavailable, "busy", "Server is busy, try again")
	default:
		d.internalError(w, r, "logging in", err)
	}
}

func (d Deps) logout(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(d.cookieName())
	if err == nil {
		err = d.Auth.Logout(r.Context(), c.Value)
	}
	if err != nil {
		d.internalError(w, r, "logging out", err)
		return
	}
	http.SetCookie(w, d.cookie("", -1))
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) internalError(w http.ResponseWriter, r *http.Request, doing string, err error) {
	d.Logger.ErrorContext(r.Context(), doing+" failed", "request_id", requestID(r.Context()), "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
}

// The __Host- prefix makes browsers require Secure, Path=/ and no Domain, so
// no other host can set this cookie.
func (d Deps) cookieName() string {
	if d.InsecureCookie {
		return "session"
	}
	return "__Host-session"
}

// cookie is the session cookie; a negative maxAge removes it.
func (d Deps) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure is off only by the operator's setting, for plain HTTP
		Name: d.cookieName(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: !d.InsecureCookie, SameSite: http.SameSiteStrictMode,
	}
}

// clientAddr is the address the login limit counts. CF-Connecting-IP is read
// only when the server is reachable through Cloudflare alone, since anyone else
// could write it. X-Forwarded-For is never read.
func (d Deps) clientAddr(r *http.Request) netip.Addr {
	if d.TrustCFConnectingIP {
		if v := r.Header.Values("CF-Connecting-IP"); len(v) == 1 {
			if a, err := netip.ParseAddr(v[0]); err == nil {
				return a
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	a, _ := netip.ParseAddr(host) // the zero address if it is not one
	return a
}

// retryAfter sets the header in whole seconds, rounded up.
func retryAfter(w http.ResponseWriter, d time.Duration) {
	w.Header().Set("Retry-After", strconv.FormatInt(int64(max(d+time.Second-1, time.Second)/time.Second), 10))
}
