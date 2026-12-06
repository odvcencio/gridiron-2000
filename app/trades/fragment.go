package trades

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/http"
	"strings"
	"sync"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/ir"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/session"
)

const tradesCSRFPlaceholder = "__gosx_csrf_etag__"

var loadTradesPageProgram = sync.OnceValues(func() (*ir.Program, error) {
	return route.LoadFileProgramHere("page.gsx")
})

// Trade Desk convergence uses the same four-second cadence as the league
// heartbeat. Action responses publish the same signal for an immediate
// refresh; the interval remains the recovery path when a client misses it.
const tradesRegionInterval = "4s"

type tradesFragmentRenderer func(map[string]any, *http.Request) (string, error)

// TradeDeskFragmentHandler serves the full read-only Trade Desk region. The
// GET boundary includes composer/open/history/review/vote state while keeping
// the masthead and notices stable, so a refresh cannot replace the document
// or reset unrelated page state.
func TradeDeskFragmentHandler(service *league.Service) http.Handler {
	return tradesFragmentHandler(
		tradesFragmentAccess(service),
		func(request *http.Request) map[string]any {
			data := service.TradesDataReadOnly(request)
			// The 4-second polled region reads TradeDeskRegion — the same
			// page.gsx component the full page render uses — so it needs
			// the same empty_inbox_message key page.server.go's Load sets
			// (build item 3), or a refresh would silently drop the
			// accepted-trade-in-review nudge on the next poll.
			data["empty_inbox_message"] = emptyInboxMessage(tradesReviewAndOpenCounts(data))
			return data
		},
		tradesFragmentRender,
	)
}

func tradesFragmentAccess(service *league.Service) func(*http.Request) bool {
	return func(request *http.Request) bool {
		if service == nil {
			return false
		}
		if service.DemoMode() {
			return true
		}
		_, signedIn := service.CurrentUser(request)
		return signedIn
	}
}

func tradesFragmentHandler(allowed func(*http.Request) bool, load func(*http.Request) map[string]any, render tradesFragmentRenderer) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		setTradesFragmentPrivacyHeaders(writer)
		if request.Method != http.MethodGet {
			writer.Header().Set("Allow", http.MethodGet)
			http.Error(writer, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if allowed == nil || !allowed(request) {
			http.Error(writer, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		if load == nil || render == nil {
			http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		data := load(request)
		if data == nil {
			http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		rendered, err := render(data, request)
		if err != nil {
			http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		etag := tradesFragmentETagForRequest(request, rendered)
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("ETag", etag)
		if tradesETagMatches(request.Header.Get("If-None-Match"), etag) {
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		if strings.Contains(rendered, tradesCSRFPlaceholder) {
			rendered = strings.ReplaceAll(rendered, tradesCSRFPlaceholder, html.EscapeString(session.Token(request)))
		}
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(rendered))
	})
}

func setTradesFragmentPrivacyHeaders(writer http.ResponseWriter) {
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("Vary", "Cookie")
}

func tradesFragmentETag(rendered string) string {
	digest := sha256.Sum256([]byte(rendered))
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

func tradesFragmentETagForRequest(request *http.Request, rendered string) string {
	cookie := ""
	if request != nil {
		cookie = request.Header.Get("Cookie")
	}
	if cookie == "" {
		return tradesFragmentETag(rendered)
	}
	digest := sha256.Sum256([]byte(cookie + "\x00" + rendered))
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

func tradesETagMatches(header, current string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(candidate), "W/"))
		if candidate == "*" || candidate == current {
			return true
		}
	}
	return false
}

func tradesFragmentRender(data map[string]any, _ *http.Request) (string, error) {
	program, err := loadTradesPageProgram()
	if err != nil {
		return "", err
	}
	return route.RenderProgramComponent(program, "TradeDeskRegion", route.ProgramRenderEnv{
		Values: map[string]any{
			"data": data,
			"csrf": map[string]any{
				"token": tradesCSRFPlaceholder,
				"field": "csrf_token",
			},
		},
		Funcs: map[string]any{
			"actionPath": func(name string) string { return "/trades/__actions/" + name },
		},
	})
}
