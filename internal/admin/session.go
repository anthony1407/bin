package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"bin/internal/auth"
	"bin/internal/server"
	"bin/internal/storage"
)

const sessionCookie = "bin_session"

type sessionKey struct{}

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type loginRequest struct {
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
}

// loginBody is what POST /login reads: the credentials, and the
// authenticator code of a user who turned on a second factor.
type loginBody struct {
	loginRequest
	TOTP string `json:"totp"`
}

type sessionResponse struct {
	User      string    `json:"user"`
	CSRFToken string    `json:"csrfToken"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Role is "admin" (root, LDAP, OpenID) or "user" (an access key's user,
	// limited to its buckets).
	Role string `json:"role"`
	// CanCreateBuckets says whether a user may create buckets; admins may.
	CanCreateBuckets bool `json:"canCreateBuckets"`
	// TOTP says whether a user signs in with a second factor.
	TOTP bool `json:"totp"`
}

// login checks root's credentials, or an access key and its user's console
// password, and starts a session.
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "bad_origin", "Cross-origin request refused.")
		return
	}
	ip := clientIP(r)
	if mustWait(w, h.limiter.blocked(ip), tooManySignIns) {
		return
	}
	var in loginBody
	if !readJSON(w, r, &in) {
		return
	}
	try := h.limiter.begin("")
	defer try.cancel()
	if mustWait(w, try.reserveFrom(ip, in.AccessKey), tooManySignIns) {
		return
	}
	akOK := subtle.ConstantTimeCompare([]byte(in.AccessKey), []byte(h.opts.Keys.RootAccessKey)) == 1
	if !akOK {
		h.userLogin(w, r, try, in)
		return
	}
	if mustWait(w, try.reserveAccount(h.opts.Keys.RootAccessKey, maxRootFailures), tooManyOnAccount) {
		return
	}
	skOK := subtle.ConstantTimeCompare([]byte(in.SecretKey), []byte(h.opts.Keys.RootSecretKey)) == 1
	setAuditActor(r, in.AccessKey)
	if !skOK {
		h.loginFailed(w, r, try)
		return
	}
	try.succeeded()
	sess, err := h.startSession(w, r, in.AccessKey, "")
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (h *Handler) loginFailed(w http.ResponseWriter, r *http.Request, try *signInAttempt) {
	try.failed()
	server.Annotate(r.Context(), slog.String("login", "failed"))
	writeError(w, http.StatusUnauthorized, "invalid_credentials", "Wrong access key or password.")
}

// consoleKey returns a stored access key whose user may sign in to the
// console: enabled, unexpired, not managed by bin itself.
func (h *Handler) consoleKey(ctx context.Context, accessKey string) (storage.AccessKey, bool) {
	if accessKey == "" || accessKey == h.opts.Keys.RootAccessKey {
		return storage.AccessKey{}, false
	}
	k, err := h.opts.Store.GetAccessKey(ctx, accessKey)
	if err != nil || !k.Enabled || k.Internal || (!k.Expires.IsZero() && time.Now().After(k.Expires)) {
		return storage.AccessKey{}, false
	}
	return k, true
}

// userLogin signs in an access key's user with its console password, and its
// authenticator code when the user turned on a second factor.
func (h *Handler) userLogin(w http.ResponseWriter, r *http.Request, try *signInAttempt, in loginBody) {
	password := in.SecretKey
	k, ok := h.consoleKey(r.Context(), in.AccessKey)
	if !ok || k.PasswordHash == "" {
		// An unknown key is not recorded: people paste secrets into the wrong
		// field. The wait matches a real check, so keys are not told apart.
		// Only real accounts are tracked: random names must not fill the limiter.
		auth.DummyPasswordCheck(password)
		setAuditActor(r, "(unknown)")
		h.loginFailed(w, r, try)
		return
	}
	setAuditActor(r, k.AccessKey)
	if mustWait(w, try.reserveAccount(k.AccessKey, maxLoginFailures), tooManyOnAccount) {
		return
	}
	if !auth.CheckPassword(k.PasswordHash, password) {
		h.loginFailed(w, r, try)
		return
	}
	if !h.checkSecondFactor(w, r, try, k, in.TOTP) {
		return
	}
	try.succeeded()
	sess, err := h.startSession(w, r, k.AccessKey, k.AccessKey)
	if err != nil {
		h.storageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

// startSession creates a console session for user and sets its cookie. Every
// sign-in method ends here. accessKey is set for a user's session (limited to
// that key's access) and empty for admins (root, OpenID, LDAP).
func (h *Handler) startSession(w http.ResponseWriter, r *http.Request, user, accessKey string) (sessionResponse, error) {
	token, csrf := randomToken(), randomToken()
	expires := time.Now().Add(h.opts.SessionTTL)
	if err := h.opts.Store.CreateSession(r.Context(), storage.Session{
		TokenHash: hashToken(token), CSRF: csrf, User: user, AccessKey: accessKey, Expires: expires,
		Remote: clientIP(r), UserAgent: truncate(r.UserAgent(), maxUserAgent),
	}); err != nil {
		return sessionResponse{}, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
	server.Annotate(r.Context(), slog.String("login", "ok"), slog.String("user", user))
	return h.sessionJSON(r.Context(), storage.Session{User: user, CSRF: csrf, AccessKey: accessKey, Expires: expires}), nil
}

// sessionJSON describes a session to the console, with what it may do.
func (h *Handler) sessionJSON(ctx context.Context, s storage.Session) sessionResponse {
	out := sessionResponse{User: s.User, CSRFToken: s.CSRF, ExpiresAt: s.Expires, Role: "admin", CanCreateBuckets: true}
	if s.AccessKey != "" {
		out.Role, out.CanCreateBuckets = "user", false
		if k, err := h.opts.Store.GetAccessKey(ctx, s.AccessKey); err == nil {
			out.CanCreateBuckets, out.TOTP = k.CanCreateBuckets, k.TOTPSecretEnc != ""
		}
	}
	return out
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := h.opts.Store.DeleteSession(r.Context(), hashToken(c.Value)); err != nil {
			h.storageError(w, r, err) // the session still works: do not say otherwise
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.sessionJSON(r.Context(), sessionOf(r)))
}

// requireSession rejects requests without a live session and, for requests
// that change state, without the session's CSRF token or from another origin.
func (h *Handler) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "not_signed_in", "Sign in first.")
			return
		}
		sess, err := h.opts.Store.GetSession(r.Context(), hashToken(c.Value))
		if errors.Is(err, storage.ErrNoSession) {
			writeError(w, http.StatusUnauthorized, "session_expired", "Your session has expired. Sign in again.")
			return
		} else if err != nil {
			h.storageError(w, r, err)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) {
				writeError(w, http.StatusForbidden, "bad_origin", "Cross-origin request refused.")
				return
			}
			token := r.Header.Get("X-CSRF-Token")
			if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(sess.CSRF)) != 1 {
				writeError(w, http.StatusForbidden, "bad_csrf_token", "Missing or invalid X-CSRF-Token header.")
				return
			}
		}
		ctx := context.WithValue(r.Context(), sessionKey{}, sess)
		if sess.AccessKey != "" {
			grants, ok := h.userSession(r.Context(), sess)
			if !ok {
				h.opts.Store.DeleteSession(r.Context(), sess.TokenHash)
				writeError(w, http.StatusUnauthorized, "session_expired", "Your session has ended. Sign in again.")
				return
			}
			ctx = context.WithValue(ctx, grantsCtxKey{}, grants)
		}
		server.Annotate(r.Context(), slog.String("user", sess.User))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
