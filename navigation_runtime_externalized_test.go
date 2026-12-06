package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var navigationScriptTagPattern = regexp.MustCompile(`<script data-gosx-navigation="true"[^>]*\bsrc="(/gosx/assets/runtime/navigation(?:-managed)?\.[0-9a-f]+\.js)"[^>]*></script>`)
var browserScriptTagPattern = regexp.MustCompile(`<script\b[^>]*\bsrc="(/gridiron-browser/[0-9a-f]+\.js)"[^>]*\bnonce="[^"]+"[^>]*></script>`)

func TestNavigationRuntimeIsExternalizedAndImmutable(t *testing.T) {
	handler := buildHarnessApp(t, false)

	loginRequest := httptest.NewRequest(http.MethodGet, "/login", nil)
	loginRecorder := httptest.NewRecorder()
	handler.ServeHTTP(loginRecorder, loginRequest)
	if loginRecorder.Code != http.StatusOK {
		t.Fatalf("GET /login = %d, want 200", loginRecorder.Code)
	}
	body := loginRecorder.Body.String()

	match := navigationScriptTagPattern.FindStringSubmatch(body)
	if match == nil {
		t.Fatal("GET /login: no externalized, nonced navigation <script src> tag found")
	}
	scriptHref := match[1]

	// The runtime's own JS text (a distinctive identifier from
	// client/runtime/host/navigation.ts's minified output) must not also
	// be inlined anywhere in the document — that would mean both the old
	// and new mechanisms fired.
	if strings.Contains(body, "gosxHost") || strings.Contains(body, "submitManagedActionForm") {
		t.Error("GET /login still inlines the navigation runtime's own JS text alongside the externalized <script src> tag")
	}

	// data-gosx-navigation-state proves RouteContext.NavigationEnabled()
	// still reports true (see route.go's newRouteContext and
	// documentNavigationAttrValues): every soft-navigation, managed-form,
	// and revalidation behavior in the app depends on this attribute
	// being present, and it comes from the router's own navigationHead
	// field being non-nil, not from App.EnableNavigation directly.
	if !strings.Contains(body, `data-gosx-navigation-state="idle"`) {
		t.Error(`GET /login: no data-gosx-navigation-state="idle" on <html> -- NavigationEnabled() looks false`)
	}

	scriptRequest := httptest.NewRequest(http.MethodGet, scriptHref, nil)
	scriptRecorder := httptest.NewRecorder()
	handler.ServeHTTP(scriptRecorder, scriptRequest)
	if scriptRecorder.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", scriptHref, scriptRecorder.Code)
	}
	if got := scriptRecorder.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("GET %s Cache-Control = %q, want the immutable policy", scriptHref, got)
	}
	if got := scriptRecorder.Header().Get("Content-Type"); got != "application/javascript; charset=utf-8" {
		t.Errorf("GET %s Content-Type = %q, want text/javascript", scriptHref, got)
	}
	runtimeBody := scriptRecorder.Body.String()
	if len(runtimeBody) < 50000 {
		t.Errorf("GET %s body is %d bytes, want the full ~88KB navigation runtime", scriptHref, len(runtimeBody))
	}
	if !strings.Contains(runtimeBody, "__gosx") {
		t.Errorf("GET %s body does not look like the navigation runtime (no \"__gosx\")", scriptHref)
	}
	compressed := httptest.NewRequest(http.MethodGet, scriptHref, nil)
	compressed.Header.Set("Accept-Encoding", "br, gzip")
	compressedResponse := httptest.NewRecorder()
	handler.ServeHTTP(compressedResponse, compressed)
	if got := compressedResponse.Header().Get("Content-Encoding"); got != "br" {
		t.Errorf("navigation content encoding = %q, want br", got)
	}

	appScript := browserScriptTagPattern.FindStringSubmatch(body)
	if appScript == nil {
		t.Fatal("GET /login: no deferred, nonced browser helpers")
	}
	appScriptResponse := httptest.NewRecorder()
	handler.ServeHTTP(appScriptResponse, httptest.NewRequest(http.MethodGet, appScript[1], nil))
	if appScriptResponse.Code != http.StatusOK || !strings.Contains(appScriptResponse.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("browser script response = %d, cache-control %q", appScriptResponse.Code, appScriptResponse.Header().Get("Cache-Control"))
	}
	if strings.Contains(body, "finishRefresh()") || !strings.Contains(appScriptResponse.Body.String(), "finishRefresh()") {
		t.Error("scroll helper should live in the cached asset")
	}
}
