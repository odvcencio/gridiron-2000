package team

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

const teamCSRFPlaceholder = "__gosx_csrf_etag__"

var loadTeamPageProgram = sync.OnceValues(func() (*ir.Program, error) {
	return route.LoadFileProgramHere("page.gsx")
})

// teamLineupFragmentInterval matches league.PollPeriod, the existing
// /api/league/version convergence cadence, so Team regions use the same
// declared freshness interval as the rest of the signed-in shell.
const teamLineupFragmentInterval = "4s"

// TeamLineupFragmentHandler serves the smallest authoritative Team region
// affected by lineup and roster-zone mutations. It deliberately loads through
// TeamDataReadOnly: a polling GET can observe persisted state, but cannot
// provision membership or mutate league state as a side effect.
func TeamLineupFragmentHandler(service *league.Service) http.Handler {
	return teamLineupFragmentHandler(
		teamFragmentAccess(service),
		func(request *http.Request) map[string]any {
			return service.TeamDataReadOnly(request)
		},
		teamLineupFragmentRender,
	)
}

func teamFragmentAccess(service *league.Service) func(*http.Request) bool {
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

type teamLineupFragmentRenderer func(map[string]any, *http.Request) (string, error)

func teamLineupFragmentHandler(
	allowed func(*http.Request) bool,
	load func(*http.Request) map[string]any,
	render teamLineupFragmentRenderer,
) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		setTeamFragmentPrivacyHeaders(writer)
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
		data := prepareTeamFragmentData(load(request), request, teamCSRFPlaceholder)
		// A seatless viewer must never receive a fragment rendered from the
		// default team fallback. The full Team page uses this same guard.
		if !boolField(data, "has_seat") {
			http.Error(writer, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		rendered, err := render(data, request)
		if err != nil {
			http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		etag := teamFragmentETagForRequest(request, rendered)
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("ETag", etag)
		if teamETagMatches(request.Header.Get("If-None-Match"), etag) {
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		if strings.Contains(rendered, teamCSRFPlaceholder) {
			rendered = strings.ReplaceAll(rendered, teamCSRFPlaceholder, html.EscapeString(session.Token(request)))
		}
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(rendered))
	})
}

func setTeamFragmentPrivacyHeaders(writer http.ResponseWriter) {
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("Vary", "Cookie")
}

func teamFragmentETag(rendered string) string {
	digest := sha256.Sum256([]byte(rendered))
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

func teamFragmentETagForRequest(request *http.Request, rendered string) string {
	cookie := ""
	if request != nil {
		cookie = request.Header.Get("Cookie")
	}
	if cookie == "" {
		return teamFragmentETag(rendered)
	}
	digest := sha256.Sum256([]byte(cookie + "\x00" + rendered))
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

func teamETagMatches(header, current string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(candidate), "W/"))
		if candidate == "*" || candidate == current {
			return true
		}
	}
	return false
}

func teamLineupFragmentRender(data map[string]any, _ *http.Request) (string, error) {
	program, err := loadTeamPageProgram()
	if err != nil {
		return "", err
	}
	return route.RenderProgramComponent(program, "TeamLineupRegion", route.ProgramRenderEnv{
		Values: map[string]any{
			"data": data,
			"csrf": map[string]any{
				"token": teamCSRFPlaceholder,
				"field": "csrf_token",
			},
		},
		Funcs: map[string]any{
			// The fragment is mounted at /team, so action paths are stable
			// even though it is rendered outside a RouteContext.
			"actionPath": func(name string) string { return "/team/__actions/" + name },
		},
	})
}
