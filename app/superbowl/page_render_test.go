package superbowl

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

func TestSuperBowlPageRendersGridAndCombinedAllocations(t *testing.T) {
	t.Setenv("DATA_FILE", filepath.Join(t.TempDir(), "league-state.json"))
	t.Setenv("DEMO_MODE", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")

	router := route.NewRouter()
	router.SetLayout(func(ctx *route.RouteContext, body gosx.Node) gosx.Node {
		ctx.SetLanguage("en")
		return server.HTMLDocument(ctx.Document("Test", body))
	})
	if err := router.AddDir(".", route.FileRoutesOptions{}); err != nil {
		t.Fatalf("AddDir: %v", err)
	}
	handler, err := router.BuildChecked()
	if err != nil {
		t.Fatalf("BuildChecked: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET / (superbowl page) = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Super Bowl Knockout",
		"Knockout Grid",
		"Combined Standings",
		"Pick&#39;em Weeks (20%)",
		"Pick&#39;em Wins (5%)",
		"Fantasy Reg (25%)",
		"Fantasy Playoffs (25%)",
		"Playoff Blitz (25%)",
		`class="sb-cell"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in rendered /superbowl page, got: %s", want, body)
		}
	}
	_ = league.SuperBowlStatusPreview
}
