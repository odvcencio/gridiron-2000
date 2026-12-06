package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx"
	"m31labs.dev/gosx/action"
	"m31labs.dev/gosx/auth"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
	"m31labs.dev/gosx/session"
)

func TestRequireLeagueSessionPreservesGETTarget(t *testing.T) {
	recording := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/draft?week=1", nil)
	requireLeagueSessionWithDemoMode(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("anonymous request reached the protected handler")
	}), func() bool { return false }).ServeHTTP(recording, request)

	if recording.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recording.Code, http.StatusSeeOther)
	}
	location, err := url.Parse(recording.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if location.Path != "/login" {
		t.Fatalf("redirect path = %q, want /login", location.Path)
	}
	if got := location.Query().Get("next"); got != "/draft?week=1" {
		t.Errorf("next = %q, want /draft?week=1", got)
	}
}

func TestFileRouteAuthMiddlewareOnlyRunsAfterAFileRouteMatches(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"page.html",
		"guide/page.html",
		"login/page.html",
		"privacy/page.html",
		"terms/page.html",
		"draft/page.html",
		"draft/practice/page.html",
		"wire/page.html",
		"join/page.html",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte("<main>"+name+"</main>"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	modules := route.NewFileModuleRegistry()
	if err := modules.Register(route.FileModuleFor("draft/page.html", route.FileModuleOptions{
		Actions: route.FileActions{
			"save": func(ctx *action.Context) error {
				return ctx.Success("saved", nil)
			},
		},
	})); err != nil {
		t.Fatalf("register action module: %v", err)
	}

	requireMiddleware := func(next http.Handler) http.Handler {
		return requireLeagueSessionWithDemoMode(next, func() bool { return false })
	}
	redirectMiddleware := func(next http.Handler) http.Handler {
		return redirectSeatedFromJoinWithViewer(next, func(*http.Request) bool { return false })
	}

	router := route.NewRouter()
	router.SetLayout(func(ctx *route.RouteContext, body gosx.Node) gosx.Node {
		ctx.SetLanguage("en")
		return server.HTMLDocument(ctx.Document("Test", body))
	})
	if err := router.AddDir(root, route.FileRoutesOptions{
		Modules: modules,
		Middleware: []route.Middleware{
			requireMiddleware,
			redirectMiddleware,
		},
	}); err != nil {
		t.Fatalf("AddDir: %v", err)
	}

	handler, err := router.BuildChecked()
	if err != nil {
		t.Fatalf("BuildChecked: %v", err)
	}

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantNext   string
	}{
		{name: "protected draft page", method: http.MethodGet, target: "/draft?week=1", wantStatus: http.StatusSeeOther, wantNext: "/draft?week=1"},
		// practice draft (internal/league/practice.go): the practice room is
		// a member route like the real room, so an anonymous visitor bounces
		// through sign-in with the practice path preserved as next.
		{name: "protected practice page", method: http.MethodGet, target: "/draft/practice", wantStatus: http.StatusSeeOther, wantNext: "/draft/practice"},
		{name: "protected wire page", method: http.MethodGet, target: "/wire?category=injury", wantStatus: http.StatusSeeOther, wantNext: "/wire?category=injury"},
		{name: "protected action", method: http.MethodPost, target: "/draft/__actions/save", wantStatus: http.StatusSeeOther},
		{name: "unknown get", method: http.MethodGet, target: "/does-not-exist?x=1", wantStatus: http.StatusNotFound},
		{name: "unknown head", method: http.MethodHead, target: "/does-not-exist?x=1", wantStatus: http.StatusNotFound},
		{name: "public root", method: http.MethodGet, target: "/", wantStatus: http.StatusOK},
		{name: "public guide", method: http.MethodGet, target: "/guide", wantStatus: http.StatusOK},
		{name: "public login", method: http.MethodGet, target: "/login", wantStatus: http.StatusOK},
		{name: "public privacy", method: http.MethodGet, target: "/privacy", wantStatus: http.StatusOK},
		{name: "public terms", method: http.MethodGet, target: "/terms", wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recording := httptest.NewRecorder()
			request := httptest.NewRequest(tt.method, tt.target, nil)
			handler.ServeHTTP(recording, request)
			if recording.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; location=%q body=%q", recording.Code, tt.wantStatus, recording.Header().Get("Location"), recording.Body.String())
			}
			if tt.wantStatus == http.StatusSeeOther {
				location, err := url.Parse(recording.Header().Get("Location"))
				if err != nil {
					t.Fatalf("parse redirect: %v", err)
				}
				if location.Path != "/login" {
					t.Fatalf("redirect path = %q, want /login", location.Path)
				}
				if tt.wantNext != "" {
					if got := location.Query().Get("next"); got != tt.wantNext {
						t.Errorf("next = %q, want %q", got, tt.wantNext)
					}
				}
			} else if location := recording.Header().Get("Location"); location != "" {
				t.Errorf("unexpected redirect location %q", location)
			}
		})
	}
}

func TestRedirectSeatedFromJoinOnlyRedirectsGET(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := redirectSeatedFromJoinWithViewer(next, func(*http.Request) bool { return true })

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/join", nil))
	if get.Code != http.StatusSeeOther || get.Header().Get("Location") != "/team" {
		t.Fatalf("GET /join = %d location=%q, want 303 /team", get.Code, get.Header().Get("Location"))
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/join", nil))
	if post.Code != http.StatusNoContent {
		t.Fatalf("POST /join = %d, want 204", post.Code)
	}
}

func TestRequireLeagueSessionPreservesHeadAndDropsNonGetTargets(t *testing.T) {
	tests := []struct {
		name   string
		method string
		target string
		want   string
	}{
		{name: "head wire query", method: http.MethodHead, target: "/wire?category=injury", want: "/wire?category=injury"},
		{name: "get trailing slash", method: http.MethodGet, target: "/draft/", want: "/draft/"},
		{name: "post draft", method: http.MethodPost, target: "/draft", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recording := httptest.NewRecorder()
			request := httptest.NewRequest(tt.method, tt.target, nil)
			requireLeagueSessionWithDemoMode(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Fatal("anonymous request reached the protected handler")
			}), func() bool { return false }).ServeHTTP(recording, request)

			if recording.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d", recording.Code, http.StatusSeeOther)
			}
			location, err := url.Parse(recording.Header().Get("Location"))
			if err != nil {
				t.Fatalf("parse redirect: %v", err)
			}
			if got := location.Query().Get("next"); got != tt.want {
				t.Errorf("next = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequireLeagueSessionKeepsPublicRoutesOpen(t *testing.T) {
	called := false
	handler := requireLeagueSessionWithDemoMode(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.URL.Path != "/" {
			t.Errorf("path = %q, want /", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}), func() bool { return false })

	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))
	if res.Code != http.StatusNoContent || !called {
		t.Fatalf("public route status=%d called=%v, want 204/true", res.Code, called)
	}
}

// TestRequireLeagueSessionKeepsHelpPublicOnEveryInstance guards wave-6
// item 8: /help's gating used to differ from the demo build purely as a
// side effect of this allowlist (public on demo — demoMode() short-
// circuits — blocked on the harness, since /help was absent from open).
// /help and every /help/{topic-id} page carry no seat-scoped or
// league-private content, the same reason /guide is already public, so
// both must reach the handler on every instance, demo or not.
func TestRequireLeagueSessionKeepsHelpPublicOnEveryInstance(t *testing.T) {
	tests := []string{"/help", "/help/", "/help/concept-transition", "/help/data-state-and-freshness"}
	for _, target := range tests {
		t.Run(target, func(t *testing.T) {
			called := false
			handler := requireLeagueSessionWithDemoMode(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusNoContent)
			}), func() bool { return false })

			res := httptest.NewRecorder()
			handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, target, nil))
			if res.Code != http.StatusNoContent || !called {
				t.Fatalf("%s status=%d called=%v, want 204/true (public on the harness too)", target, res.Code, called)
			}
		})
	}
}

func TestGridironSessionOptionsRespectEnvironmentPolicy(t *testing.T) {
	tests := []struct {
		name         string
		appEnv       string
		wantSecure   bool
		wantInsecure bool
	}{
		{name: "empty APP_ENV is production HTTPS", appEnv: "", wantSecure: true, wantInsecure: false},
		{name: "local with whitespace", appEnv: " local ", wantSecure: false, wantInsecure: true},
		{name: "development case insensitive", appEnv: "DEVELOPMENT", wantSecure: false, wantInsecure: true},
		{name: "test case insensitive", appEnv: "Test", wantSecure: false, wantInsecure: true},
		{name: "production HTTPS", appEnv: " production ", wantSecure: true, wantInsecure: false},
		{name: "staging HTTPS", appEnv: "StAgInG", wantSecure: true, wantInsecure: false},
		{name: "preview HTTPS", appEnv: "preview", wantSecure: true, wantInsecure: false},
		{name: "unknown HTTPS", appEnv: "typo", wantSecure: true, wantInsecure: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			options := gridironSessionOptions(tt.appEnv)
			if options.Secure != tt.wantSecure {
				t.Errorf("Secure = %v, want %v", options.Secure, tt.wantSecure)
			}
			if options.AllowInsecure != tt.wantInsecure {
				t.Errorf("AllowInsecure = %v, want %v", options.AllowInsecure, tt.wantInsecure)
			}
			if !options.Encrypt {
				t.Error("Encrypt = false, want encrypted sessions")
			}
			if !options.HTTPOnly {
				t.Error("HTTPOnly = false, want HttpOnly session cookies")
			}
			if options.SameSite != http.SameSiteLaxMode {
				t.Errorf("SameSite = %v, want Lax", options.SameSite)
			}
			// Owner decision (setup-wizard design section 6.2): 180 days,
			// unconditionally, not just for a Tier-0-only instance.
			if want := 180 * 24 * time.Hour; options.MaxAge != want {
				t.Errorf("MaxAge = %v, want %v", options.MaxAge, want)
			}

			manager, err := session.New("gridiron-session-options-test-secret", options)
			if err != nil {
				t.Fatalf("session.New: %v", err)
			}
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
			manager.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				session.Current(r).Set("probe", "value")
			})).ServeHTTP(response, request)
			cookies := response.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
			}
			cookie := cookies[0]
			if cookie.Secure != tt.wantSecure {
				t.Errorf("serialized Secure = %v, want %v (%q)", cookie.Secure, tt.wantSecure, cookie.String())
			}
			if !cookie.HttpOnly {
				t.Error("serialized HttpOnly = false, want true")
			}
			if cookie.SameSite != http.SameSiteLaxMode {
				t.Errorf("serialized SameSite = %v, want Lax", cookie.SameSite)
			}
		})
	}
}

type googleOAuthFixture struct {
	provider   *httptest.Server
	sessions   *session.Manager
	manager    *auth.Manager
	start      http.Handler
	callback   http.Handler
	membership *fakeGoogleMembership
}

type fakeGoogleMembership struct {
	allowed      bool
	member       league.Member
	emailAllowed []string
	ensureCalls  []string
	// pendingCoManager (Decision 3, J5 F11) makes HasPendingCoManagerInvite
	// report true for every email — completeSignIn (main.go) reads this to
	// decide whether to route a freshly signed-in identity to /login's own
	// confirm step instead of wherever the sign-in flow was headed.
	pendingCoManager bool
	pendingCalls     []string
}

func (f *fakeGoogleMembership) EmailAllowed(email string) bool {
	f.emailAllowed = append(f.emailAllowed, email)
	return f.allowed
}

func (f *fakeGoogleMembership) CanonicalUser(user auth.User) auth.User {
	return user
}

func (f *fakeGoogleMembership) HasPendingCoManagerInvite(email string) bool {
	f.pendingCalls = append(f.pendingCalls, email)
	return f.pendingCoManager
}

func (f *fakeGoogleMembership) EnsureMember(email, name string) (league.Member, error) {
	f.ensureCalls = append(f.ensureCalls, email+"/"+name)
	member := f.member
	member.Email = email
	member.Name = name
	return member, nil
}

func newGoogleOAuthFixture(t *testing.T, email string) googleOAuthFixture {
	return newGoogleOAuthFixtureWithMembership(t, email, &fakeGoogleMembership{
		allowed: true,
	})
}

func newGoogleOAuthFixtureWithMembership(t *testing.T, email string, membership *fakeGoogleMembership) googleOAuthFixture {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"test-access-token","token_type":"Bearer"}`)
		case "/userinfo":
			if got := r.Header.Get("Authorization"); got != "Bearer test-access-token" {
				http.Error(w, "missing bearer token", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"sub":"test-user","email":"`+email+`","email_verified":true,"name":"Test Manager"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)

	sessionOptions := gridironSessionOptions("test")
	sessionOptions.CookieName = "google_wrapper_session"
	sessions, err := session.New("google-wrapper-test-session-secret", sessionOptions)
	if err != nil {
		t.Fatalf("session.New: %v", err)
	}
	manager := auth.New(sessions, auth.Options{LoginPath: "/login"})
	flow := manager.OAuth(auth.OAuthOptions{
		HTTPClient: provider.Client(),
		Providers: []auth.OAuthProvider{{
			Name:         "google",
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			AuthorizeURL: provider.URL + "/authorize",
			TokenURL:     provider.URL + "/token",
			RedirectURL:  "http://localhost/auth/google/callback",
			UserInfoURL:  provider.URL + "/userinfo",
		}},
	})
	return googleOAuthFixture{
		provider:   provider,
		sessions:   sessions,
		manager:    manager,
		start:      sessions.Middleware(googleStartHandler(flow, true)),
		callback:   sessions.Middleware(manager.Middleware(googleCallbackHandlerWithMembership(flow, manager, true, membership))),
		membership: membership,
	}
}

func oauthSessionCookie(t *testing.T, res *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range res.Result().Cookies() {
		if cookie.Name == "google_wrapper_session" {
			return cookie
		}
	}
	t.Fatalf("response did not persist the OAuth session cookie: %v", res.Result().Cookies())
	return nil
}

func startGoogleOAuth(t *testing.T, handler http.Handler, next string) (*httptest.ResponseRecorder, string, *http.Cookie) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/auth/google/start?next="+url.QueryEscape(next), nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	if res.Code != http.StatusTemporaryRedirect {
		t.Fatalf("OAuth start status = %d, want 307; body=%s", res.Code, res.Body.String())
	}
	location, err := url.Parse(res.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse authorize location: %v", err)
	}
	state := location.Query().Get("state")
	if state == "" {
		t.Fatalf("authorize location has no state: %q", location.String())
	}
	return res, state, oauthSessionCookie(t, res)
}

func callbackGoogleOAuth(t *testing.T, handler http.Handler, state string, cookie *http.Cookie, queryNext string) *httptest.ResponseRecorder {
	t.Helper()
	callbackURL := "/auth/google/callback?code=test-code&state=" + url.QueryEscape(state)
	if queryNext != "" {
		callbackURL += "&next=" + url.QueryEscape(queryNext)
	}
	request := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	request.AddCookie(cookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, request)
	return res
}

func TestGoogleOAuthWrappersPersistAndRecheckSafeTargets(t *testing.T) {
	dataFile := filepath.Join(t.TempDir(), "oauth-fixture-state.db")
	t.Setenv("DATA_FILE", dataFile)
	fixture := newGoogleOAuthFixture(t, "wrapper-manager@example.com")

	_, hostileState, hostileCookie := startGoogleOAuth(t, fixture.start, "https://evil.example/steal")
	hostileRes := callbackGoogleOAuth(t, fixture.callback, hostileState, hostileCookie, "")
	if got := hostileRes.Header().Get("Location"); got != "/" {
		t.Fatalf("hostile direct next callback location = %q, want /", got)
	}

	accepted := "/" + strings.Repeat("a", 1023)
	if len(accepted) != 1024 {
		t.Fatalf("accepted target length = %d, want 1024", len(accepted))
	}
	_, acceptedState, acceptedCookie := startGoogleOAuth(t, fixture.start, accepted)
	if len(acceptedCookie.String()) >= session.MaxCookieSize {
		t.Fatalf("accepted target produced a serialized session cookie of %d bytes, want below %d", len(acceptedCookie.String()), session.MaxCookieSize)
	}
	acceptedRes := callbackGoogleOAuth(t, fixture.callback, acceptedState, acceptedCookie, "https://evil.example/")
	if got := acceptedRes.Header().Get("Location"); got != accepted {
		t.Fatalf("exact-boundary callback location length=%d, want exact accepted target length=%d", len(got), len(accepted))
	}

	oversized := "/" + strings.Repeat("a", 1024)
	if len(oversized) != 1025 {
		t.Fatalf("oversized target length = %d, want 1025", len(oversized))
	}
	startRes, oversizedState, oversizedCookie := startGoogleOAuth(t, fixture.start, oversized)
	if len(oversizedCookie.String()) >= session.MaxCookieSize {
		t.Fatalf("oversized target produced a serialized session cookie of %d bytes, want below %d", len(oversizedCookie.String()), session.MaxCookieSize)
	}
	startLocation, _ := url.Parse(startRes.Header().Get("Location"))
	if startLocation.Query().Get("next") != "" {
		t.Fatalf("OAuth provider location leaked a raw next value: %q", startLocation.Query().Get("next"))
	}
	rootRes := callbackGoogleOAuth(t, fixture.callback, oversizedState, oversizedCookie, "https://evil.example/")
	if got := rootRes.Header().Get("Location"); got != "/" {
		t.Fatalf("oversized direct next callback location = %q, want /", got)
	}

	_, validState, validCookie := startGoogleOAuth(t, fixture.start, "/draft?week=1")
	validRes := callbackGoogleOAuth(t, fixture.callback, validState, validCookie, "https://evil.example/")
	if got := validRes.Header().Get("Location"); got != "/draft?week=1" {
		t.Fatalf("callback query override location = %q, want stored /draft?week=1", got)
	}
	if len(fixture.membership.emailAllowed) == 0 || fixture.membership.emailAllowed[0] != "wrapper-manager@example.com" {
		t.Fatalf("membership EmailAllowed calls = %v, want wrapper-manager@example.com", fixture.membership.emailAllowed)
	}
	// Decision 3 (J5 F11): completeSignIn no longer binds a co-manager
	// invite itself — it only checks whether one is pending
	// (HasPendingCoManagerInvite) and always calls EnsureMember; binding
	// happens only through the invitee's own explicit Join
	// (ConfirmCoManagerJoin, internal/league/service.go).
	if len(fixture.membership.pendingCalls) == 0 || len(fixture.membership.ensureCalls) == 0 {
		t.Fatalf("membership calls = pending-check %v ensure %v, want both a pending-invite check and EnsureMember", fixture.membership.pendingCalls, fixture.membership.ensureCalls)
	}
	if _, err := os.Stat(dataFile); !os.IsNotExist(err) {
		t.Fatalf("OAuth fixture touched default league store %q: stat error = %v", dataFile, err)
	}

	// Wave-6 item 4: an invalid-state callback failure must not drop the
	// deep-link next the earlier, successful start step stored — the
	// visitor is bounced to /login, not silently sent to "/".
	_, _, invalidCookie := startGoogleOAuth(t, fixture.start, "/draft/")
	invalidRes := callbackGoogleOAuth(t, fixture.callback, "wrong-state", invalidCookie, "")
	if got := invalidRes.Header().Get("Location"); got != "/login?error=oauth&next=%2Fdraft%2F" {
		t.Fatalf("invalid state location = %q, want /login?error=oauth&next=%%2Fdraft%%2F", got)
	}
}

// TestGoogleCallbackFailurePathsPreserveNext covers wave-6 item 4: both
// callback failure branches (unconfigured, and an OAuth error such as an
// expired or replayed state) previously dropped the deep-link next
// entirely, forcing a visitor who retries sign-in from /login back to the
// site root instead of the page they originally asked for.
func TestGoogleCallbackFailurePathsPreserveNext(t *testing.T) {
	t.Run("unconfigured", func(t *testing.T) {
		handler := googleCallbackHandlerWithMembership(nil, nil, false, nil)
		request := httptest.NewRequest(http.MethodGet, "/auth/google/callback?next="+url.QueryEscape("/draft?week=1"), nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
		}
		if got := recorder.Header().Get("Location"); got != "/login?setup=google&next=%2Fdraft%3Fweek%3D1" {
			t.Fatalf("unconfigured callback location = %q, want next preserved", got)
		}
	})

	t.Run("unconfigured hostile next degrades safely", func(t *testing.T) {
		handler := googleCallbackHandlerWithMembership(nil, nil, false, nil)
		request := httptest.NewRequest(http.MethodGet, "/auth/google/callback?next="+url.QueryEscape("https://evil.example/steal"), nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if got := recorder.Header().Get("Location"); got != "/login?setup=google&next=%2F" {
			t.Fatalf("unconfigured hostile-next callback location = %q, want /login?setup=google&next=%%2F", got)
		}
	})

	t.Run("expired or stale state still bounces with next", func(t *testing.T) {
		dataFile := filepath.Join(t.TempDir(), "oauth-expired-state.db")
		t.Setenv("DATA_FILE", dataFile)
		fixture := newGoogleOAuthFixture(t, "expired-state-manager@example.com")
		_, state, cookie := startGoogleOAuth(t, fixture.start, "/matchups")
		// Simulate an expired/garbled code exchange (missing code triggers
		// auth.ErrOAuthCodeMissing) with the CORRECT state, so consumeState
		// itself succeeds and deletes the session entry exactly as a real
		// expired-state failure would, and Callback still fails downstream.
		request := httptest.NewRequest(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state), nil)
		request.AddCookie(cookie)
		res := httptest.NewRecorder()
		fixture.callback.ServeHTTP(res, request)
		if got := res.Header().Get("Location"); got != "/login?error=oauth&next=%2Fmatchups" {
			t.Fatalf("stale-code callback location = %q, want /login?error=oauth&next=%%2Fmatchups", got)
		}
	})
}

// TestGoogleStartHandlerUnconfiguredPreservesNext covers the unconfigured
// branch of googleStartHandler: the sign-in control is disabled on /login
// while Google OAuth is unset up, but the route itself stays reachable (a
// direct GET, an old bookmark, or a stale link), and a visitor who arrived
// there with a deep-link next (e.g. /login?next=%2Fdraft%3Fweek%3D1) must
// not lose that destination on the bounce back to /login. next is
// sanitized with the same navigation.SafeReturnPath the configured branch
// and LoginData already apply, so a hostile value degrades to "/" rather
// than round-tripping into an open redirect.
func TestGoogleStartHandlerUnconfiguredPreservesNext(t *testing.T) {
	handler := googleStartHandler(nil, false)
	tests := []struct {
		name string
		next string
		want string
	}{
		{name: "valid deep link", next: "/draft?week=1", want: "/login?setup=google&next=%2Fdraft%3Fweek%3D1"},
		{name: "absent", next: "", want: "/login?setup=google&next=%2F"},
		{name: "hostile absolute target", next: "https://evil.example/steal", want: "/login?setup=google&next=%2F"},
		{name: "protocol-relative target", next: "//evil.example/steal", want: "/login?setup=google&next=%2F"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := "/auth/google/start"
			if tt.next != "" {
				target += "?next=" + url.QueryEscape(tt.next)
			}
			request := httptest.NewRequest(http.MethodGet, target, nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
			}
			if got := recorder.Header().Get("Location"); got != tt.want {
				t.Fatalf("Location = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGoogleCallbackWrapperRejectsDeniedInvite(t *testing.T) {
	membership := &fakeGoogleMembership{}
	fixture := newGoogleOAuthFixtureWithMembership(t, "outsider@example.com", membership)
	_, state, cookie := startGoogleOAuth(t, fixture.start, "/draft/")
	res := callbackGoogleOAuth(t, fixture.callback, state, cookie, "")
	if got := res.Header().Get("Location"); got != "/login?error=invite" {
		t.Fatalf("denied invite location = %q, want /login?error=invite", got)
	}
	deniedCookie := oauthSessionCookie(t, res)
	protected := fixture.sessions.Middleware(fixture.manager.Require(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("denied invite session reached the protected handler")
	})))
	probe := httptest.NewRecorder()
	probeRequest := httptest.NewRequest(http.MethodGet, "/draft/", nil)
	probeRequest.AddCookie(deniedCookie)
	protected.ServeHTTP(probe, probeRequest)
	if probe.Code != http.StatusSeeOther {
		t.Fatalf("denied invite session probe status = %d, want %d", probe.Code, http.StatusSeeOther)
	}
	probeLocation, err := url.Parse(probe.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse denied invite session probe redirect: %v", err)
	}
	if probeLocation.Path != "/login" {
		t.Fatalf("denied invite session probe path = %q, want /login", probeLocation.Path)
	}
	if got := probeLocation.Query().Get("next"); got != "/draft/" {
		t.Fatalf("denied invite session probe next = %q, want /draft/", got)
	}
	if len(membership.emailAllowed) != 1 || membership.emailAllowed[0] != "outsider@example.com" {
		t.Fatalf("membership EmailAllowed calls = %v, want outsider@example.com", membership.emailAllowed)
	}
	if len(membership.pendingCalls) != 0 || len(membership.ensureCalls) != 0 {
		t.Fatalf("denied invite membership calls = pending-check %v ensure %v, want no membership writes", membership.pendingCalls, membership.ensureCalls)
	}
}
func TestGoogleOAuthWrappersRejectAuthenticationTargets(t *testing.T) {
	dataFile := filepath.Join(t.TempDir(), "oauth-auth-target.db")
	t.Setenv("DATA_FILE", dataFile)
	fixture := newGoogleOAuthFixture(t, "auth-target-manager@example.com")

	tests := []struct {
		name string
		next string
	}{
		{name: "login page", next: "/login"},
		{name: "login trailing slash", next: "/login/"},
		{name: "oauth start", next: "/auth/google/start"},
		{name: "oauth callback", next: "/auth/google/callback?code=stale"},
		{name: "login traversal", next: "/draft/../login"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, state, cookie := startGoogleOAuth(t, fixture.start, tt.next)
			res := callbackGoogleOAuth(t, fixture.callback, state, cookie, "")
			if got := res.Header().Get("Location"); got != "/" {
				t.Fatalf("auth endpoint next %q callback location = %q, want /", tt.next, got)
			}
		})
	}
}
func TestProtectedDeepLinkRoundTripsThroughGoogleOAuth(t *testing.T) {
	dataFile := filepath.Join(t.TempDir(), "oauth-deep-link.db")
	t.Setenv("DATA_FILE", dataFile)
	target := "/draft?week=1"

	gate := requireLeagueSessionWithDemoMode(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("anonymous request reached the protected handler")
	}), func() bool { return false })
	gateRes := httptest.NewRecorder()
	gate.ServeHTTP(gateRes, httptest.NewRequest(http.MethodGet, target, nil))
	if gateRes.Code != http.StatusSeeOther {
		t.Fatalf("protected deep-link status = %d, want %d", gateRes.Code, http.StatusSeeOther)
	}
	loginLocation, err := url.Parse(gateRes.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse login redirect: %v", err)
	}
	if got := loginLocation.Query().Get("next"); got != target {
		t.Fatalf("login redirect next = %q, want %q", got, target)
	}

	fixture := newGoogleOAuthFixture(t, "deep-link-manager@example.com")
	_, state, cookie := startGoogleOAuth(t, fixture.start, loginLocation.Query().Get("next"))
	callbackRes := callbackGoogleOAuth(t, fixture.callback, state, cookie, "")
	if got := callbackRes.Header().Get("Location"); got != target {
		t.Fatalf("deep-link callback location = %q, want %q", got, target)
	}
}

func TestNativeDocumentShellPreservesLanguageHeartbeatAndCSPNonce(t *testing.T) {
	router := route.NewRouter()
	router.SetLayout(func(ctx *route.RouteContext, body gosx.Node) gosx.Node {
		ctx.SetLanguage("en")
		ctx.BodyAttrs(
			gosx.Attr("data-gosx-heartbeat", "/api/league/version"),
			gosx.Attr("data-gosx-heartbeat-interval", "4s"),
		)
		return server.HTMLDocument(ctx.Document("Shell test", body))
	})
	router.Add(route.Route{
		Pattern: "/",
		Handler: func(*route.RouteContext) gosx.Node {
			return gosx.El("main", gosx.Text("shell ok"))
		},
	})
	rootHandler, err := router.BuildChecked()
	if err != nil {
		t.Fatalf("BuildChecked: %v", err)
	}

	app := server.New()
	app.EnableNavigation()
	app.EnableSecurityPolicy(gridironSecurityPolicy())
	app.Mount("/", rootHandler)
	handler := app.Build()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if !strings.Contains(body, `<html `) || !strings.Contains(body, `lang="en"`) {
		t.Fatalf("native shell omitted explicit language: %s", body)
	}
	// One viewport tag, not two: this test's own router.SetLayout above
	// (a purpose-built minimal shell, testing only language/heartbeat/CSP
	// nonce plumbing) never calls ctx.AddHead the way BuildApp's real
	// layout (app_build.go) does — the app's own second
	// <meta name="viewport" content="...viewport-fit=cover">, which
	// TestViewportFitCoverIsTheLastViewportMeta
	// (wave7b_mobile_foundation_contract_test.go) pins through the real
	// app, is not present here at all. Both counts are correct for what
	// each test actually renders; if a future GoSX release lets an app
	// set viewport-fit on the framework's own single tag instead of
	// layering a second one on top, BuildApp's own AddHead call goes
	// away and this native-shell count stays exactly what it is today.
	if got := strings.Count(body, `<meta name="viewport"`); got != 1 {
		t.Fatalf("native shell emitted %d viewport tags, want exactly one", got)
	}
	if got := strings.Count(body, `data-gosx-navigation="true"`); got != 1 {
		t.Fatalf("native shell emitted %d navigation runtimes, want exactly one", got)
	}
	for _, want := range []string{
		`data-gosx-heartbeat="/api/league/version"`,
		`data-gosx-heartbeat-interval="4s"`,
		`<main>shell ok</main>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("native shell omitted %q: %s", want, body)
		}
	}

	csp := response.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"script-src 'self' 'nonce-",
		"'strict-dynamic'",
		"'wasm-unsafe-eval'",
		"form-action 'self' https://accounts.google.com",
		"style-src 'self' 'unsafe-inline'",
		"font-src 'self'",
		"img-src 'self' data: https://a.espncdn.com",
		"frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP omitted %q: %s", want, csp)
		}
	}
	nonceStart := strings.Index(csp, "'nonce-")
	if nonceStart < 0 {
		t.Fatal("CSP did not issue a nonce")
	}
	nonceStart += len("'nonce-")
	nonceEnd := strings.IndexByte(csp[nonceStart:], '\'')
	if nonceEnd < 0 {
		t.Fatalf("CSP nonce source was not closed: %s", csp)
	}
	nonce := csp[nonceStart : nonceStart+nonceEnd]
	if nonce == "" || !strings.Contains(body, `nonce="`+nonce+`"`) {
		t.Fatalf("document scripts did not carry the CSP nonce %q: %s", nonce, body)
	}
}

// TestGoogleCallbackRoutesPendingCoManagerToLoginConfirmStep is Decision 3
// (J5 F11): a co-manager invite used to bind silently at sign-in
// (BindCoManagerOnSignIn), so the pending-invite confirm state on
// /login could never render — the bind had already happened by the
// time any page loaded. completeSignIn now only checks whether a
// co-manager invite is pending; when one is, it sends this identity to
// /login (where the pending state renders a real "Join" confirm step)
// instead of the sign-in flow's own original destination, and it never
// calls anything that would bind the seat.
func TestGoogleCallbackRoutesPendingCoManagerToLoginConfirmStep(t *testing.T) {
	dataFile := filepath.Join(t.TempDir(), "oauth-fixture-pending-co.db")
	t.Setenv("DATA_FILE", dataFile)
	membership := &fakeGoogleMembership{allowed: true, pendingCoManager: true}
	fixture := newGoogleOAuthFixtureWithMembership(t, "invitee@example.com", membership)

	_, state, cookie := startGoogleOAuth(t, fixture.start, "/draft?week=1")
	res := callbackGoogleOAuth(t, fixture.callback, state, cookie, "")
	if got := res.Header().Get("Location"); got != "/login" {
		t.Fatalf("pending co-manager callback location = %q, want /login (not the sign-in flow's own /draft?week=1 target)", got)
	}
	if len(membership.pendingCalls) == 0 || membership.pendingCalls[0] != "invitee@example.com" {
		t.Fatalf("membership.pendingCalls = %v, want a HasPendingCoManagerInvite check for invitee@example.com", membership.pendingCalls)
	}
	if len(membership.ensureCalls) == 0 {
		t.Fatal("EnsureMember was never called for the pending co-manager identity")
	}
}

// TestGoogleCallbackWithoutPendingInviteKeepsOriginalTarget is the
// companion negative case: an identity with no pending co-manager
// invite reaches its own original sign-in destination unchanged, exactly
// as before this fix.
func TestGoogleCallbackWithoutPendingInviteKeepsOriginalTarget(t *testing.T) {
	dataFile := filepath.Join(t.TempDir(), "oauth-fixture-no-pending-co.db")
	t.Setenv("DATA_FILE", dataFile)
	membership := &fakeGoogleMembership{allowed: true, pendingCoManager: false}
	fixture := newGoogleOAuthFixtureWithMembership(t, "ordinary@example.com", membership)

	_, state, cookie := startGoogleOAuth(t, fixture.start, "/draft?week=1")
	res := callbackGoogleOAuth(t, fixture.callback, state, cookie, "")
	if got := res.Header().Get("Location"); got != "/draft?week=1" {
		t.Fatalf("ordinary sign-in callback location = %q, want the original /draft?week=1 target", got)
	}
}
