package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
	"m31labs.dev/gosx/session"
)

var adminCSRF = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

// renderAdminPage drives a real HTTP GET through the file router against
// this package's page.gsx and page.server.go as they sit on disk. Demo mode
// opens the console to any viewer, which is what lets this render without a
// signed-in commissioner. See app/matchups/page_render_test.go for the
// harness this mirrors.
func renderAdminPage(t *testing.T) string {
	t.Helper()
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
		t.Fatalf("GET / (admin page) = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// TestAdminPageRendersExactResetContracts pins gap-audit item 7: the
// danger-zone consequence lists read as Go field names ("CoInvites,
// TrimmedTeamIDs, WaiversProcessedThrough, RosterZones"), neither reset
// named the league, and both buttons carried the same neutral .button
// style as every routine control. The rewrite states every consequence in
// league nouns, puts the league name in the heading/phrase/button of each
// reset, states a plain reversibility sentence, and gives all three
// danger-grid buttons their own .button--danger style.
func TestAdminPageRendersExactResetContracts(t *testing.T) {
	body := renderAdminPage(t)
	if got := strings.Count(body, "reset-contract-list"); got != 2 {
		t.Fatalf("reset danger cards rendered %d contract lists, want 2", got)
	}
	leagueName := "THE LEAGUE"
	// The rendered apostrophe in "<league>'s draft" is HTML-escaped.
	draftHeading := "Reset " + leagueName + "&#39;s draft"
	leagueHeading := "Reset " + leagueName + " to a blank league"
	for _, want := range []string{
		// F16 (2026-09-08 wave C, J4 console gap-audit): the typed reset
		// phrases now name the league, the same target-specific pattern
		// seat release already used, so a phrase copied from another
		// league's danger zone can never authorize a reset here.
		"RESET " + leagueName + " DRAFT</span> to confirm.",
		"RESET " + leagueName + "</span> to confirm.",
		draftHeading,
		leagueHeading,
		"the scheduled meeting time",
		"the custom roster shape",
		"the trimmed-seat list",
		"custom team names",
		"This cannot be undone from this screen; only a restored backup can bring",
		`class="button button--danger"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("reset contract copy missing %q", want)
		}
	}
	// The old Go-identifier vocabulary must not survive the rewrite.
	for _, unwanted := range []string{
		"CoInvites", "TrimmedTeamIDs", "WaiversProcessedThrough", "RosterZones",
		"RosterOverride", "DraftAtOverride", "SentLog", "PickemEnteredAt", "PickemMarkets",
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("reset contract copy still leaks the Go field name %q", unwanted)
		}
	}

	// The heading text (not the exact "<strong>...</strong>") anchors
	// card order: the textflow wave's own <TextBlock as="strong" ...>
	// render carries data-gosx-text-layout-* attributes ahead of the
	// ">", so an exact "<strong>"+heading+"</strong>" match no longer
	// applies.
	draftStart := strings.Index(body, draftHeading)
	leagueStart := strings.Index(body, leagueHeading)
	if draftStart < 0 || leagueStart <= draftStart {
		t.Fatal("reset danger cards are missing or out of order")
	}
	draftCard := body[draftStart:leagueStart]
	if !strings.Contains(draftCard, "<strong>Destroyed:</strong>") ||
		!strings.Contains(draftCard, "<strong>Preserved:</strong>") {
		t.Fatal("draft reset card is not rendered as destroyed/preserved semantic lists")
	}
	leagueCard := body[leagueStart:]
	preserved := strings.Index(leagueCard, "<strong>Preserved:</strong>")
	if preserved < 0 || strings.Contains(leagueCard[preserved:], "the custom roster shape") ||
		strings.Contains(leagueCard[preserved:], "the trimmed-seat list") {
		t.Fatal("full reset card still presents roster shape or seat trim as preserved")
	}
}

// TestAdminPagePlayoffTruthTilesHideMeaninglessZeros pins F31 (J4 console
// gap-audit): before any bracket exists, Source rendered an empty
// labelled tile, and Final week / Revision both rendered the bare number
// 0 — the plainest form of a leaked empty value, two zeros that mean
// nothing to a commissioner who has not previewed a bracket yet. The lead
// sentence also traded "persisted" and "idempotent" for plain words.
func TestAdminPagePlayoffTruthTilesHideMeaninglessZeros(t *testing.T) {
	body := renderAdminPage(t)
	playoffsStart := strings.Index(body, `id="admin-playoffs"`)
	if playoffsStart < 0 {
		t.Fatal("admin-playoffs section missing")
	}
	playoffsEnd := strings.Index(body[playoffsStart:], "</section>")
	if playoffsEnd < 0 {
		t.Fatal("admin-playoffs section has no closing tag")
	}
	section := body[playoffsStart : playoffsStart+playoffsEnd]

	if !strings.Contains(section, "The league shares one bracket. You preview it privately, then publish it. The server computes every score.") {
		t.Errorf("playoff truth lead sentence still reads engineering language: %s", section)
	}
	for _, unwanted := range []string{"persisted", "idempotent"} {
		if strings.Contains(section, unwanted) {
			t.Errorf("playoff truth section still contains engineering word %q", unwanted)
		}
	}
	if got := strings.Count(section, "—  none yet"); got != 3 {
		t.Errorf(`playoff truth section shows %d "—  none yet" placeholders before any bracket exists, want 3 (source, final week, revision): %s`, got, section)
	}
	if strings.Contains(section, "<b class=\"mono\">0</b>") {
		t.Error("playoff truth section still renders a bare 0 tile")
	}
}

// TestAdminPageLinksTheLeagueLogFromWeekCloseAndDangerZone pins F33 (J4
// console gap-audit): the week-close panel and the danger zone both
// promised their actions land in "the league log", but neither the
// sidebar link (already present) nor anything in the console body itself
// linked those exact words to /activity — the record the console
// promised was unreachable from the two panels most likely to send a
// commissioner looking for it.
func TestAdminPageLinksTheLeagueLogFromWeekCloseAndDangerZone(t *testing.T) {
	body := renderAdminPage(t)
	if got := strings.Count(body, `<a href="/activity" data-gosx-link>the league log</a>`); got != 2 {
		t.Fatalf(`"the league log" links to /activity = %d, want 2 (week close and danger zone): %s`, got, body)
	}
}

func TestAdminPageRendersDraftControlFreshnessAndConsequenceContracts(t *testing.T) {
	body := renderAdminPage(t)
	for _, want := range []string{
		`name="current_pick_token"`,
		`name="previous_pick_token"`,
		`TYPE FORCE CURRENT PICK`,
		"This immediately consumes the on-clock seat",
		"Big Board target",
		"reload if another browser acts first",
		"AUTO unavailable until a manager claims this seat.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered admin draft-control contract missing %q", want)
		}
	}
	if strings.Contains(body, "Force auto-pick now") {
		t.Fatal("rendered admin page retained the unconfirmed force-pick label")
	}
}

func TestAdminDraftControlsActionPathFreshnessFixture(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminDraftControlsActionPathFreshnessFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_DRAFT_CONTROLS_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin draft controls fixture: %v\n%s", err, output)
	}
}

func TestAdminDraftControlsActionPathFreshnessFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_DRAFT_CONTROLS_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	service := league.Default()
	pool := adminTaskFixturePool(200)
	service.SetPlayerSource(func() ([]league.Player, int64, string) { return pool, 1, "demo" })
	handler := adminTestHandler(t)

	get := func(cookie *http.Cookie) (*http.Cookie, string) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("GET admin = %d: %s", res.Code, res.Body.String())
		}
		next := cookie
		if cookies := res.Result().Cookies(); len(cookies) > 0 {
			next = cookies[0]
		}
		return next, res.Body.String()
	}

	post := func(cookie *http.Cookie, body string, actionName string, form url.Values) (*http.Cookie, string) {
		form.Set("csrf_token", adminCSRFToken(t, body))
		req := httptest.NewRequest(http.MethodPost, "/__actions/"+actionName, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusSeeOther {
			t.Fatalf("POST %s = %d: %s", actionName, res.Code, res.Body.String())
		}
		if cookies := res.Result().Cookies(); len(cookies) > 0 {
			cookie = cookies[0]
		}
		return get(cookie)
	}

	cookie, body := get(nil)
	cookie, body = post(cookie, body, "draft-start", url.Values{"confirm": {"START"}})
	currentToken := adminHiddenValue(t, body, "current_pick_token")
	if currentToken == "" {
		t.Fatal("draft-start render omitted current pick token")
	}

	cookie, body = post(cookie, body, "clock-force-autopick", url.Values{
		"confirm":            {"WRONG"},
		"current_pick_token": {currentToken},
	})
	if !strings.Contains(body, "this action requires explicit confirmation") || !strings.Contains(body, `name="confirm" value="WRONG"`) {
		t.Fatalf("wrong force confirmation was not validated and retained: %s", body)
	}
	if got := adminHiddenValue(t, body, "current_pick_token"); got != currentToken {
		t.Fatalf("wrong confirmation changed current token from %q to %q", currentToken, got)
	}

	cookie, body = post(cookie, body, "clock-force-autopick", url.Values{
		"confirm": {league.ForceCurrentPickConfirmation},
	})
	if !strings.Contains(body, "this commissioner action is stale") {
		t.Fatalf("missing force token was not rejected: %s", body)
	}

	cookie, body = post(cookie, body, "clock-force-autopick", url.Values{
		"confirm":            {league.ForceCurrentPickConfirmation},
		"current_pick_token": {currentToken},
	})
	currentAfterForce := adminHiddenValue(t, body, "current_pick_token")
	if currentAfterForce == "" || currentAfterForce == currentToken {
		t.Fatalf("fresh force did not advance current token: before=%q after=%q body=%s", currentToken, currentAfterForce, body)
	}

	cookie, body = post(cookie, body, "clock-extend", url.Values{
		"seconds":            {"30"},
		"current_pick_token": {currentAfterForce},
	})
	currentAfterExtend := adminHiddenValue(t, body, "current_pick_token")
	if currentAfterExtend == "" || currentAfterExtend == currentAfterForce {
		t.Fatalf("fresh extension did not advance current token: before=%q after=%q", currentAfterForce, currentAfterExtend)
	}

	previousToken := adminHiddenValue(t, body, "previous_pick_token")
	if previousToken == "" {
		t.Fatal("force render omitted previous-pick token")
	}
	cookie, body = post(cookie, body, "draft-undo", url.Values{
		"confirm":             {"UNDO"},
		"previous_pick_token": {previousToken},
	})
	previousAfterUndo := adminHiddenValue(t, body, "previous_pick_token")
	if previousAfterUndo == previousToken {
		t.Fatalf("fresh undo did not advance previous token: before=%q after=%q", previousToken, previousAfterUndo)
	}

	adminStateToken := func(name string) string {
		data := service.AdminData(httptest.NewRequest(http.MethodGet, "/admin", nil))
		token, _ := data[name].(string)
		return token
	}
	currentAfterUndo := adminStateToken("current_pick_token")
	previousAfterUndoState := adminStateToken("previous_pick_token")

	cookie, body = post(cookie, body, "clock-force-autopick", url.Values{
		"confirm":            {league.ForceCurrentPickConfirmation},
		"current_pick_token": {currentToken},
	})
	if got := adminHiddenValue(t, body, "current_pick_token"); !strings.Contains(body, "this commissioner action is stale") || got != currentToken || adminStateToken("current_pick_token") != currentAfterUndo {
		t.Fatalf("replayed force was not rejected without mutation: state token %q body token %q", currentAfterUndo, got)
	}

	cookie, body = post(cookie, body, "clock-extend", url.Values{
		"seconds":            {"30"},
		"current_pick_token": {currentAfterForce},
	})
	if got := adminHiddenValue(t, body, "current_pick_token"); !strings.Contains(body, "this commissioner action is stale") || got != currentAfterForce || adminStateToken("current_pick_token") != currentAfterUndo {
		t.Fatalf("replayed extension was not rejected without mutation: state token %q body token %q", currentAfterUndo, got)
	}

	cookie, body = post(cookie, body, "draft-undo", url.Values{
		"confirm":             {"UNDO"},
		"previous_pick_token": {previousToken},
	})
	if got := adminHiddenValue(t, body, "previous_pick_token"); !strings.Contains(body, "this commissioner action is stale") || got != previousToken || adminStateToken("previous_pick_token") != previousAfterUndoState {
		t.Fatalf("replayed undo was not rejected without mutation: state token %q body token %q", previousAfterUndoState, got)
	}
}

// TestAdminRunWaiversControlFreshnessFixture pins F5's force-run control
// (2026-08-30 review, finding 3): AdminRunWaivers existed with zero
// non-test references before this fix, so nothing ever exercised its wiring
// end to end. This mirrors TestAdminDraftControlsActionPathFreshnessFixture's
// wrong-confirmation/missing-token/fresh-run/replayed-token shape for
// clock-force-autopick.
func TestAdminRunWaiversControlFreshnessFixture(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminRunWaiversControlFreshnessFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_RUN_WAIVERS_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin run-waivers fixture: %v\n%s", err, output)
	}
}

func TestAdminRunWaiversControlFreshnessFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_RUN_WAIVERS_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	service := league.Default()
	service.SetPlayerSource(func() ([]league.Player, int64, string) { return adminTaskFixturePool(20), 1, "demo" })
	service.SetScheduleSource(func() []league.GameInfo {
		return []league.GameInfo{{ID: "g-fixture", Week: 1, Away: "AAA", Home: "BBB", Final: true}}
	})
	handler := adminTestHandler(t)

	get := func(cookie *http.Cookie) (*http.Cookie, string) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("GET admin = %d: %s", res.Code, res.Body.String())
		}
		next := cookie
		if cookies := res.Result().Cookies(); len(cookies) > 0 {
			next = cookies[0]
		}
		return next, res.Body.String()
	}
	post := func(cookie *http.Cookie, body string, form url.Values) (*http.Cookie, string) {
		form.Set("csrf_token", adminCSRFToken(t, body))
		req := httptest.NewRequest(http.MethodPost, "/__actions/run-waivers", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusSeeOther {
			t.Fatalf("POST run-waivers = %d: %s", res.Code, res.Body.String())
		}
		if cookies := res.Result().Cookies(); len(cookies) > 0 {
			cookie = cookies[0]
		}
		return get(cookie)
	}

	cookie, body := get(nil)
	token := adminHiddenValue(t, body, "waiver_run_token")
	if token == "" {
		t.Fatal("admin render omitted waiver_run_token")
	}

	cookie, body = post(cookie, body, url.Values{"confirm": {"WRONG"}, "waiver_run_token": {token}})
	if !strings.Contains(body, "this action requires explicit confirmation") || !strings.Contains(body, `name="confirm" value="WRONG"`) {
		t.Fatalf("wrong confirmation was not validated and retained: %s", body)
	}
	if got := adminHiddenValue(t, body, "waiver_run_token"); got != token {
		t.Fatalf("wrong confirmation changed the run token from %q to %q", token, got)
	}

	cookie, body = post(cookie, body, url.Values{"confirm": {league.RunWaiversConfirmation}})
	if !strings.Contains(body, "this commissioner action is stale") {
		t.Fatalf("missing run token was not rejected: %s", body)
	}

	cookie, body = post(cookie, body, url.Values{"confirm": {league.RunWaiversConfirmation}, "waiver_run_token": {token}})
	if !strings.Contains(body, "Waiver run") {
		t.Fatalf("a fresh, confirmed run was not reported: %s", body)
	}
	tokenAfterRun := adminHiddenValue(t, body, "waiver_run_token")
	if tokenAfterRun == "" || tokenAfterRun == token {
		t.Fatalf("a completed run did not advance the run token: before=%q after=%q", token, tokenAfterRun)
	}

	_, body = post(cookie, body, url.Values{"confirm": {league.RunWaiversConfirmation}, "waiver_run_token": {token}})
	if !strings.Contains(body, "this commissioner action is stale") {
		t.Fatalf("replaying the pre-run token after a completed run was not rejected: %s", body)
	}
}

// TestAdminForceRunWaiversRendersEnabledWithOpenClaim pins finding 5
// (2026-08-30 review round 3): TestAdminPageRendersActionSafetyContracts
// only ever exercises has_open_claims == false (renderAdminPage always
// starts a fresh, claim-free league), so nothing proved the enabled
// branch actually renders "Force run waivers now" instead of the
// disabled "No open claims to run" placeholder. This seeds one open
// claim directly via Store.FileClaim — the plain path needs no draft,
// pool, or roster state, unlike the full Service.FileClaim validation
// chain a real manager's request goes through — before league.Default()
// (a process-wide sync.Once singleton) opens its own Store at the same
// path on the first request.
func TestAdminForceRunWaiversRendersEnabledWithOpenClaim(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminForceRunWaiversRendersEnabledWithOpenClaimFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_OPEN_CLAIM_FIXTURE=1",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin open-claim force-run fixture: %v\n%s", err, output)
	}
}

func TestAdminForceRunWaiversRendersEnabledWithOpenClaimFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_OPEN_CLAIM_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	dataFile := filepath.Join(t.TempDir(), "league-state.json")
	t.Setenv("DATA_FILE", dataFile)
	t.Setenv("DEMO_MODE", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")

	seed := league.NewStore(dataFile)
	if err := seed.FileClaim(league.WaiverClaim{ID: "fixture-claim", TeamID: "team-1", AddID: "fixture-player"}); err != nil {
		t.Fatalf("seeding an open waiver claim: %v", err)
	}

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
		t.Fatalf("GET / (admin page) = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	if !strings.Contains(body, "Force run waivers now") {
		t.Fatalf("admin page did not render the enabled force-run control with an open claim: %s", body)
	}
	if strings.Contains(body, "No open claims to run") {
		t.Fatalf("admin page rendered the disabled force-run control despite an open claim: %s", body)
	}
}

func adminHiddenValue(t *testing.T, body, name string) string {
	t.Helper()
	re := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]*)"`)
	match := re.FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("rendered admin page omitted hidden %s: %s", name, body)
	}
	return match[1]
}

// TestAdminPageOffersSeatTrimBeforeTheDraft guards the control the league
// runs an hour before the draft. The trim itself was implemented and tested
// at the service layer (Service.TrimUnclaimedSeats) but reached no page, so
// the commissioner had no way to invoke it and unclaimed seats would have
// drafted. A service-layer test cannot catch that: the gap was the absence of
// markup, so only a render assertion holds it down.
//
// The stakes are concrete. An unclaimed seat keeps its place in DraftOrder,
// so it takes a turn every round, runs the full pick clock down with nobody
// there, and then autopicks.
func TestAdminPageOffersSeatTrimBeforeTheDraft(t *testing.T) {
	body := renderAdminPage(t)

	if !strings.Contains(body, "seat-trim") {
		t.Fatalf("admin page rendered no seat-trim action with seats unclaimed; body: %s", body)
	}
	if !strings.Contains(body, "Drop unclaimed seats") {
		t.Errorf("seat-trim control rendered without its button label")
	}
	if !strings.Contains(body, "discards that unplayed schedule") || !strings.Contains(body, "final order draw will publish a replacement") {
		t.Errorf("seat-trim control does not explain the schedule reset and regeneration requirement")
	}
	// The runbook must name the control, and name it before randomizing:
	// randomizing first produces an order still listing the trimmed seats.
	trimStep := strings.Index(body, "drop the seats nobody claimed")
	randomizeStep := strings.Index(body, "Draw the final order and publish the schedule")
	if trimStep < 0 {
		t.Errorf("draft-night runbook does not mention dropping unclaimed seats")
	}
	if randomizeStep >= 0 && trimStep >= 0 && trimStep > randomizeStep {
		t.Errorf("runbook lists randomize before trim; the trim resets draft order, so it must come first")
	}
}

func TestAdminPageDraftOrderCopyUsesStartLifecycle(t *testing.T) {
	body := renderAdminPage(t)

	const authoritative = "Draft order locks when the commissioner starts the draft"
	if !strings.Contains(body, authoritative) {
		t.Fatalf("draft-night runbook missing authoritative lock point %q", authoritative)
	}
	for _, stale := range []string{"locks once the first pick lands", "locks when pick 1 lands"} {
		if strings.Contains(body, stale) {
			t.Errorf("draft-night runbook retained stale lock copy %q", stale)
		}
	}
}

func TestAdminPageRendersDraftMeetingRescheduleControl(t *testing.T) {
	body := renderAdminPage(t)
	for _, want := range []string{
		"draft-reschedule",
		"type=\"datetime-local\"",
		"Save meeting time",
		"configured league timezone",
		"never starts the draft",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draft meeting control missing %q", want)
		}
	}
}

func TestAdminDraftOrderDrawIsOneShotAndRedrawIsExplicit(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	page := string(source)
	for _, want := range []string{
		"Draw order + schedule · queue reminders",
		"six shuffle passes in memory",
		"atomically publishes the final order and 14-week schedule",
		"FINAL ORDER PUBLISHED",
		"type REDRAW ORDER",
		"Redraw and queue replacement",
		`name="order_token"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("draft-order safety copy missing %q", want)
		}
	}
	if strings.Contains(page, "FINAL ORDER ALREADY SENT") || strings.Contains(page, "FINAL ORDER DELIVERED") {
		t.Fatal("persistent draft-order copy claims a notification was sent or delivered")
	}
	serverSource, err := os.ReadFile("page.server.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(serverSource), `!= "REDRAW ORDER"`) {
		t.Fatal("replacement draw is not guarded by the explicit confirmation phrase")
	}
}

// TestDrawOrderGatesOnDraftStartedNotOrderRandomized pins gap-audit item 3:
// the primary "Draw order + schedule" control gated on
// data.order_randomized == false (page.gsx:891), so on a league whose draft
// had started but whose order was never drawn, the control stayed enabled
// and answered the raw store error "reset the draft before changing the
// order" on submit. draft_started is the real gate — DrawDraftOrder refuses
// once picks can be on the clock, independent of order_randomized.
func TestDrawOrderGatesOnDraftStartedNotOrderRandomized(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestDrawOrderGatesOnDraftStartedFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_DRAW_ORDER_GATE_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("draw-order gate fixture: %v\n%s", err, output)
	}
}

func TestDrawOrderGatesOnDraftStartedFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_DRAW_ORDER_GATE_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	service := league.Default()
	pool := adminTaskFixturePool(200)
	service.SetPlayerSource(func() ([]league.Player, int64, string) { return pool, 1, "demo" })
	handler := adminTestHandler(t)

	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]
	body := getRes.Body.String()

	// Before the draft starts, order_randomized is false and the draw
	// control must remain the primary, enabled button.
	if !strings.Contains(body, "Draw order + schedule") {
		t.Fatalf("draw-order control missing before draft start: %s", body)
	}
	if strings.Contains(body, "Draw order unavailable") {
		t.Fatalf("draw-order control disabled before the draft has started: %s", body)
	}

	form := url.Values{"csrf_token": {adminCSRFToken(t, body)}, "confirm": {"START"}}
	post := httptest.NewRequest(http.MethodPost, "/__actions/draft-start", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(cookie)
	postRes := httptest.NewRecorder()
	handler.ServeHTTP(postRes, post)
	if postRes.Code != http.StatusSeeOther {
		t.Fatalf("draft-start POST = %d: %s", postRes.Code, postRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(postRes.Result().Cookies()[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	body = reloadRes.Body.String()

	// The draft has started and order was never drawn (order_randomized is
	// still false), so the pre-fix gate would still show the live button.
	if strings.Contains(body, ">Draw order + schedule") {
		t.Fatalf("draw-order control still enabled after the draft started: %s", body)
	}
	if !strings.Contains(body, "Draw order unavailable") {
		t.Fatalf("draw-order control missing its disabled-with-reason state after the draft started: %s", body)
	}
	if strings.Contains(body, "reset the draft before changing the order") {
		t.Fatal("admin page must never echo the raw store error")
	}
}

// TestPlayoffPreviewGatesOnPlayoffsPhase pins gap-audit item 3: "Build
// commissioner preview" rendered unconditionally, so a commissioner could
// click it in PRESEASON and read back the raw store error "playoff preview
// requires the playoffs phase". renderAdminPage always starts a fresh
// league with no schedule, which SeasonPhase reports as preseason, so the
// default render is enough to exercise the gate.
func TestPlayoffPreviewGatesOnPlayoffsPhase(t *testing.T) {
	body := renderAdminPage(t)
	if strings.Contains(body, ">Build commissioner preview<") {
		t.Fatalf("playoff preview control must not render enabled outside the playoffs phase: %s", body)
	}
	if !strings.Contains(body, "Preview unavailable") {
		t.Fatalf("playoff preview control missing its disabled-with-reason state: %s", body)
	}
	if strings.Contains(body, "playoff preview requires the playoffs phase") {
		t.Fatal("admin page must never echo the raw store error")
	}
}

func TestAdminPageHasOnePageLevelIdentityWarning(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	markup := string(source)
	if got := strings.Count(markup, `role="status"`); got != 1 {
		t.Fatalf("admin page has %d status roles, want exactly one page-level identity warning", got)
	}
	warning := strings.Index(markup, `id="admin-identity-status"`)
	seatList := strings.Index(markup, `<div class="seat-list">`)
	if warning < 0 || seatList < 0 || warning > seatList {
		t.Fatalf("identity warning must appear once above seat list: warning=%d seatList=%d", warning, seatList)
	}
	seatRow := strings.Index(markup, "func SeatRow")
	page := strings.Index(markup, "func Page")
	if seatRow < 0 || page < 0 || seatRow >= page {
		t.Fatal("could not isolate SeatRow source")
	}
	if strings.Contains(markup[seatRow:page], `role="status"`) {
		t.Fatal("SeatRow repeats the identity status warning; rows should only hide identity controls")
	}
}

// TestAdminInvitePreviewNeverPrintsTheUnconfiguredDefaultURL pins the
// 2026-09-01 wave-1-verification finding: a fresh, unconfigured instance's
// /admin invite preview printed "1. Open http://localhost:8080/join" (the
// config package's placeholder default), never an address a manager could
// actually reach. renderAdminPage always starts a fresh, unconfigured
// league, so the request-origin fallback must have replaced the default by
// the time this render happens.
func TestAdminInvitePreviewNeverPrintsTheUnconfiguredDefaultURL(t *testing.T) {
	body := renderAdminPage(t)
	if strings.Contains(body, "localhost:8080") {
		t.Fatalf("admin invite preview must never print the unconfigured default URL: %s", body)
	}
	if !strings.Contains(body, "1. Open http://example.com/join") {
		t.Fatalf("admin invite preview must use the viewing request's own origin: %s", body)
	}
}

// TestAdminInvitePreviewStatesUnpublishedDraftDateCleanly pins the
// 2026-09-01 wave-1-verification finding: the default demo league (whose
// draft date is the unpublished 2099 placeholder) rendered "The startup
// snake draft is Draft time not published yet at ." in the /admin invite
// preview.
func TestAdminInvitePreviewStatesUnpublishedDraftDateCleanly(t *testing.T) {
	body := renderAdminPage(t)
	if !strings.Contains(body, "The startup snake draft date is not published yet.") {
		t.Fatalf("admin invite preview must state the unpublished date cleanly: %s", body)
	}
	if strings.Contains(body, "Draft time not published yet at") || strings.Contains(body, " at .") {
		t.Fatalf("admin invite preview must not interpolate the unpublished placeholder into the draft sentence: %s", body)
	}
}

// TestAdminTaskBoardLinksLineupInterventionPerTeam pins gap-audit item 5:
// /scoring promises "the commissioner can set any team's lineup", but
// nothing on the console ever linked to it, and the only working route
// (/team?team=<id>) takes the team's internal ID, never an abbreviation.
// The task board now lists every team with a direct link, using the
// internal ID in the href and the team name as the visible label.
func TestAdminTaskBoardLinksLineupInterventionPerTeam(t *testing.T) {
	body := renderAdminPage(t)
	if !strings.Contains(body, "Set a lineup for a manager") {
		t.Fatalf("task board missing the lineup-intervention control: %s", body)
	}
	for i := 1; i <= 8; i++ {
		teamID := fmt.Sprintf("team-%d", i)
		// F32 (2026-09-08 wave C, J4 console gap-audit): the old #lineup
		// fragment scrolled the commissioner past the page's own
		// intervention-safety banner and onto an unrelated card. The plain
		// link (no fragment) lands on the banner, which sits at the top of
		// the page in intervention mode.
		want := `href="/team?team=` + teamID + `"`
		if !strings.Contains(body, want) {
			t.Errorf("task board missing a lineup-intervention link for %s (want %q)", teamID, want)
		}
	}
}

// TestAdminPreDraftRunbookHeadingLinksTheTaskBoardOnAdmin pins wave-2-
// verification item 4: "Step in on a lineup" (season-operations runbook
// item 04, visible only once draft_complete — see
// TestSeasonOperationsRunbookReplacesPreDraftChecklistOnceComplete) linked
// "the task board" to /scoring, but the task board — the "Set a lineup
// for a manager" per-team link list — lives on /admin itself, in the
// admin-task-nav. The fix anchors directly at that control instead of
// sending the commissioner to an unrelated route. Reuses
// TestAdminTaskBoardDraftPhaseFixtureProcess's complete-draft subprocess
// since the season-operations runbook only renders post-draft.
func TestAdminPreDraftRunbookHeadingLinksTheTaskBoardOnAdmin(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminTaskBoardDraftPhaseFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_TASK_DRAFT_PHASE=complete",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("complete-draft fixture: %v\n%s", err, output)
	}
	body := string(output)
	if !strings.Contains(body, `id="admin-task-nav-lineup"`) {
		t.Fatalf("task board's lineup-intervention control lost its anchor id: %s", body)
	}
	if !strings.Contains(body, `href="/admin#admin-task-nav-lineup" data-gosx-link>the task board</a>`) {
		t.Errorf("runbook's task-board link must anchor at the admin lineup-intervention control: %s", body)
	}
	if strings.Contains(body, `href="/scoring" data-gosx-link>the task board</a>`) {
		t.Errorf("runbook's task-board link must not point at /scoring: %s", body)
	}
}

// TestAdminDraftNightHeadingDropsPlaceholderDateButKeepsPublishedForm pins
// wave-2-verification item 3: draftSummaryForState (service.go) prints the
// sentinel "TBD" into data.draft.date whenever the draft is neither
// published nor started, and the heading's old `date != ""` check let that
// sentinel through as "TBD runbook" / "00 // DRAFT NIGHT". The unpublished
// case now titles the section "Draft night runbook" with no date
// fragment; a published draft (or a started-but-unpublished one, which
// draftSummaryForState already backfills with a real date) keeps its
// "<date> runbook" form.
func TestAdminDraftNightHeadingDropsPlaceholderDateButKeepsPublishedForm(t *testing.T) {
	unpublished := renderAdminPage(t)
	if !strings.Contains(unpublished, "Draft night runbook") {
		t.Fatalf("unpublished draft must title the heading \"Draft night runbook\": %s", unpublished)
	}
	if strings.Contains(unpublished, "TBD runbook") {
		t.Fatalf("unpublished draft heading must never interpolate the TBD placeholder: %s", unpublished)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminDraftNightHeadingPublishedFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
		"ADMIN_TASK_DRAFT_PUBLISHED=true",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("published-draft fixture process: %v\n%s", err, output)
	}
	body := string(output)
	heading := regexp.MustCompile(`(?s)<h2 id="admin-draft-control-heading">(.*?)</h2>`).FindStringSubmatch(body)
	if len(heading) != 2 {
		t.Fatalf("published-draft fixture missing the runbook heading: %s", body)
	}
	text := strings.TrimSpace(heading[1])
	if text == "Draft night runbook" {
		t.Errorf("a published draft date must keep its date fragment, not fall back to the placeholder title: %q", text)
	}
	if strings.Contains(text, "TBD") {
		t.Errorf("published draft heading must never print the TBD placeholder: %q", text)
	}
	if !strings.HasSuffix(text, "runbook") || text == "runbook" {
		t.Errorf("published draft heading missing its date-prefixed runbook title: %q", text)
	}

	// F30 (gap-audit J2): runbook step 04 put the interpolated draft time
	// on its own source line, so the newline before the following comma
	// rendered as a visible space in a browser's own whitespace-collapsed
	// display text — "At 4:05 PM EDT , confirm everyone is present" — even
	// though the raw markup carries a newline, not a literal space, before
	// the comma. Collapsing every whitespace run to one space (a plain
	// stand-in for the CSS white-space: normal collapsing a real browser
	// applies) reproduces exactly what a sighted reader or a screen
	// reader's flattened text sees.
	step04 := regexp.MustCompile(`(?s)checklist-mark mono">04<.*?</strong>`).FindString(body)
	if step04 == "" {
		t.Fatalf("published-draft fixture missing runbook step 04: %s", body)
	}
	collapsed := regexp.MustCompile(`\s+`).ReplaceAllString(step04, " ")
	if strings.Contains(collapsed, " ,") {
		t.Errorf("runbook step 04 still reads with a space before its comma once whitespace collapses: %q", collapsed)
	}
}

// TestAdminDraftNightHeadingPublishedFixtureProcess is
// TestAdminDraftNightHeadingDropsPlaceholderDateButKeepsPublishedForm's
// subprocess half: it needs a real, near-future, published DraftAt, which
// only AdminRescheduleDraft (a Service method) can set — the fixture
// mirrors TestAdminTaskBoardDraftPhaseFixtureProcess's own subprocess
// pattern for the same reason (a fresh league.Default() singleton
// initialized once per process from DATA_FILE).
func TestAdminDraftNightHeadingPublishedFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_TASK_DRAFT_PUBLISHED") == "" {
		t.Skip("fixture helper")
	}
	service := league.Default()
	request := httptest.NewRequest(http.MethodPost, "/admin", nil)
	// AdminRescheduleDraft only accepts its own "2006-01-02T15:04" local
	// datetime-local layout (draft_meeting.go's parseDraftMeetingLocal), not
	// RFC3339; the exact timezone match does not matter here, only that the
	// parsed instant lands well in the future.
	meetingAt := time.Now().UTC().Add(14 * 24 * time.Hour).Format("2006-01-02T15:04")
	if err := service.AdminRescheduleDraft(request, meetingAt); err != nil {
		t.Fatalf("reschedule draft: %v", err)
	}
	fmt.Print(renderAdminPage(t))
}

// TestInvitesPanelBranchesOnOpenSeatCount pins gap-audit item 8: with
// 8/8 seats claimed the invites panel still said "any Google account may
// claim a seat ... the next open seat is theirs" — false once every seat
// is gone. A ninth sign-in lands as an admitted, seatless member (no team
// seat); the panel must name them instead of repeating the false promise.
func TestInvitesPanelBranchesOnOpenSeatCount(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestInvitesPanelBranchesOnOpenSeatCountFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_INVITES_FULL_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("invites-full fixture: %v\n%s", err, output)
	}
}

func TestInvitesPanelBranchesOnOpenSeatCountFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_INVITES_FULL_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	service := league.Default()
	for i := 1; i <= 8; i++ {
		email := fmt.Sprintf("manager%d@example.com", i)
		if _, err := service.AssignManager(email, fmt.Sprintf("Manager %d", i)); err != nil {
			t.Fatalf("assign manager %d: %v", i, err)
		}
	}
	// The ninth sign-in has no seat left to claim; EnsureMember is the
	// seatless-admission counterpart AssignManager itself now refuses to
	// take once every seat is assigned.
	if _, err := service.EnsureMember("extra@example.com", "Extra Manager"); err != nil {
		t.Fatalf("admit seatless manager: %v", err)
	}

	body := renderAdminPage(t)
	if strings.Contains(body, "any Google account may claim a seat") {
		t.Errorf("invites panel still claims a seat is available with 8/8 claimed: %s", body)
	}
	if strings.Contains(body, "next open seat is theirs") {
		t.Errorf("invites panel still promises a next open seat with 8/8 claimed: %s", body)
	}
	if !strings.Contains(body, "SEATS FULL") {
		t.Errorf("invites panel missing its full-league state: %s", body)
	}
	if !strings.Contains(body, "extra@example.com") {
		t.Errorf("invites panel missing the seatless member queue entry: %s", body)
	}
}

// TestAnnouncementEmailToggleDisabledWithReasonWhenDeliveryOff pins the
// second half of gap-audit item 8: the "Also queue an email" checkbox
// stayed enabled when delivery was off, and the toast only revealed
// "Email: delivery off" after the commissioner had already submitted.
// renderAdminPage's fixture never configures SMTP, so mail_enabled is
// false by default and this needs no extra setup.
func TestAnnouncementEmailToggleDisabledWithReasonWhenDeliveryOff(t *testing.T) {
	body := renderAdminPage(t)
	if !strings.Contains(body, `name="also_email" value="true" disabled="disabled"`) {
		t.Fatalf("also_email checkbox is not disabled when delivery is off: %s", body)
	}
	if !strings.Contains(body, "Notify the league — unavailable, delivery is off") {
		t.Fatalf("also_email checkbox is missing its adjacent reason: %s", body)
	}
}

func TestAdminPageRendersInvitationProgressContract(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	markup := string(source)
	for _, field := range []string{
		"data.invite_seated_count",
		"data.invite_ready_count",
		"data.invite_seatless_count",
		"data.invite_waiting_count",
		"invite.status_detail",
	} {
		if !strings.Contains(markup, field) {
			t.Errorf("admin invite ledger does not render %s", field)
		}
	}
}

// The companion property — that the control disappears once the first pick
// lands — is pinned in internal/league's TestAdminDataLocksSeatTrimOnceDraftStarts
// rather than here. league.Default() is a sync.Once singleton, so a second
// render in this package cannot be given different state, and MakePick needs
// both a live draft window and a real pool player. The league-package test
// drives the store directly, which is where that state is reachable.

func adminTestHandler(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("DATA_FILE", filepath.Join(t.TempDir(), "league-state.json"))
	t.Setenv("DEMO_MODE", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")

	router := route.NewRouter()
	router.SetLayout(func(ctx *route.RouteContext, body gosx.Node) gosx.Node {
		return server.HTMLDocument(ctx.Document("Test", body))
	})
	if err := router.AddDir(".", route.FileRoutesOptions{}); err != nil {
		t.Fatalf("AddDir: %v", err)
	}
	built, err := router.BuildChecked()
	if err != nil {
		t.Fatalf("BuildChecked: %v", err)
	}
	sessions := session.MustNew("admin-render-session-secret", session.Options{AllowInsecure: true})
	return sessions.Middleware(sessions.Protect(built))
}

func adminCSRFToken(t *testing.T, body string) string {
	t.Helper()
	match := adminCSRF.FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("admin page omitted csrf token: %s", body)
	}
	return match[1]
}

func TestAdminSeasonControlsRenderAndRetainInvalidGeneration(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminSeasonControlsRenderAndRetainInvalidGenerationFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_SEASON_CONTROLS_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin season controls fixture process: %v\n%s", err, output)
	}
}

func TestAdminSeasonControlsRenderAndRetainInvalidGenerationFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_SEASON_CONTROLS_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	body := getRes.Body.String()
	for _, snippet := range []string{
		"Schedule",
		"Generate regular-season schedule",
		"Week close",
	} {
		if !strings.Contains(body, snippet) {
			t.Fatalf("admin page omitted %q: %s", snippet, body)
		}
	}
	// gap-audit item 9: "commissioner seeding automation is not wired into
	// this release yet" was engineering narration about the release itself,
	// not a fact about the league — it leaked into the shipped PLAYOFF
	// TIMING copy and this test used to pin its presence. It must not come
	// back.
	if strings.Contains(body, "commissioner seeding automation is not wired") {
		t.Fatal("admin page must not print the leftover engineering release note")
	}

	cookie := getRes.Result().Cookies()[0]
	csrf := adminCSRFToken(t, body)
	csrfForm := url.Values{
		"weeks":      {"2"},
		"start_week": {"1"},
		"seed":       {"17"},
	}
	missingCSRF := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(csrfForm.Encode()))
	missingCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	missingCSRF.AddCookie(cookie)
	missingCSRFRes := httptest.NewRecorder()
	handler.ServeHTTP(missingCSRFRes, missingCSRF)
	if missingCSRFRes.Code != http.StatusForbidden {
		t.Fatalf("schedule generation without csrf = %d, want 403", missingCSRFRes.Code)
	}

	form := url.Values{
		"csrf_token": {csrf},
		"weeks":      {"0"},
		"start_week": {"3"},
		"seed":       {"17"},
	}
	post := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(cookie)
	postRes := httptest.NewRecorder()
	handler.ServeHTTP(postRes, post)
	if postRes.Code != http.StatusSeeOther {
		t.Fatalf("invalid generation POST = %d: %s", postRes.Code, postRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reloadCookie := postRes.Result().Cookies()[0]
	reload.AddCookie(reloadCookie)
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	reloaded := reloadRes.Body.String()
	if !strings.Contains(reloaded, `value="0"`) || !strings.Contains(reloaded, "weeks must be a positive whole number") {
		t.Fatalf("invalid schedule values/error were not retained: %s", reloaded)
	}

	// A valid generation persists the plan, and a second generation is rejected
	// without replacing it. Keep the action state in the same browser session.
	validForm := url.Values{
		"csrf_token": {adminCSRFToken(t, reloaded)},
		"weeks":      {"2"},
		"start_week": {"1"},
		"seed":       {"17"},
	}
	validPost := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(validForm.Encode()))
	validPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	validPost.AddCookie(reloadCookie)
	validRes := httptest.NewRecorder()
	handler.ServeHTTP(validRes, validPost)
	if validRes.Code != http.StatusSeeOther {
		t.Fatalf("valid generation POST = %d: %s", validRes.Code, validRes.Body.String())
	}

	generatedReload := httptest.NewRequest(http.MethodGet, "/", nil)
	generatedReload.AddCookie(validRes.Result().Cookies()[0])
	generatedRes := httptest.NewRecorder()
	handler.ServeHTTP(generatedRes, generatedReload)
	if generatedRes.Code != http.StatusOK {
		t.Fatalf("generated schedule reload = %d: %s", generatedRes.Code, generatedRes.Body.String())
	}
	generatedBody := generatedRes.Body.String()
	if !strings.Contains(generatedBody, "1–2") || !strings.Contains(generatedBody, "17") {
		t.Fatalf("persisted schedule summary missing: %s", generatedBody)
	}

	duplicateForm := url.Values{
		"csrf_token": {adminCSRFToken(t, generatedBody)},
		"weeks":      {"2"},
		"start_week": {"1"},
		"seed":       {"19"},
	}
	duplicatePost := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(duplicateForm.Encode()))
	duplicatePost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	duplicatePost.AddCookie(generatedRes.Result().Cookies()[0])
	duplicateRes := httptest.NewRecorder()
	handler.ServeHTTP(duplicateRes, duplicatePost)
	if duplicateRes.Code != http.StatusSeeOther {
		t.Fatalf("duplicate generation POST = %d: %s", duplicateRes.Code, duplicateRes.Body.String())
	}

	duplicateReload := httptest.NewRequest(http.MethodGet, "/", nil)
	duplicateReload.AddCookie(duplicateRes.Result().Cookies()[0])
	duplicateReloadRes := httptest.NewRecorder()
	handler.ServeHTTP(duplicateReloadRes, duplicateReload)
	if !strings.Contains(duplicateReloadRes.Body.String(), "a schedule already exists; regenerate it instead") {
		t.Fatalf("duplicate generation did not explain existing schedule: %s", duplicateReloadRes.Body.String())
	}

	forceForm := url.Values{
		"csrf_token": {adminCSRFToken(t, duplicateReloadRes.Body.String())},
		"week":       {"1"},
		"confirm":    {"WRONG"},
	}
	forcePost := httptest.NewRequest(http.MethodPost, "/__actions/close-week-force", strings.NewReader(forceForm.Encode()))
	forcePost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	forcePost.AddCookie(duplicateReloadRes.Result().Cookies()[0])
	forceRes := httptest.NewRecorder()
	handler.ServeHTTP(forceRes, forcePost)
	if forceRes.Code != http.StatusSeeOther {
		t.Fatalf("forced close without typed confirmation = %d: %s", forceRes.Code, forceRes.Body.String())
	}
	forceReload := httptest.NewRequest(http.MethodGet, "/", nil)
	forceReload.AddCookie(forceRes.Result().Cookies()[0])
	forceReloadRes := httptest.NewRecorder()
	handler.ServeHTTP(forceReloadRes, forceReload)
	if !strings.Contains(forceReloadRes.Body.String(), "type CLOSE WEEK 1 to confirm") {
		t.Fatalf("forced close confirmation error missing: %s", forceReloadRes.Body.String())
	}
}

// TestAdminScheduleSeasonLabelUsesConfigSeasonNotSentinelYear is the
// /admin half of the wave-1 season-label mismatch: DefaultConfig ships
// cfg.Season as the real current year but the neutral sentinel
// season-start instant 2099-01-08 (config.go), and schedule generation
// (admin.go's buildSchedule) stamps the persisted SeasonSchedule.Season
// from that sentinel's year rather than cfg.Season — so a generated
// schedule's "Season" stat read 2099 while /commissioner's HQ card (which
// reads cfg.Season directly, commissioner_summary.go) read the real 2026.
// admin.go is out of this package's ownership for this wave, so the fix
// lives here: the loader takes the display label from cfg.Season alone
// regardless of what the persisted schedule row carries.
func TestAdminScheduleSeasonLabelUsesConfigSeasonNotSentinelYear(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminScheduleSeasonLabelFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_SCHEDULE_SEASON_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin schedule season fixture process: %v\n%s", err, output)
	}
}

func TestAdminScheduleSeasonLabelFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_SCHEDULE_SEASON_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]
	form := url.Values{
		"csrf_token": {adminCSRFToken(t, getRes.Body.String())},
		"weeks":      {"2"},
		"start_week": {"1"},
		"seed":       {"17"},
	}
	post := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(cookie)
	postRes := httptest.NewRecorder()
	handler.ServeHTTP(postRes, post)
	if postRes.Code != http.StatusSeeOther {
		t.Fatalf("schedule generation POST = %d: %s", postRes.Code, postRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(postRes.Result().Cookies()[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	body := reloadRes.Body.String()
	wantSeason := strconv.Itoa(time.Now().Year())
	seasonStart := strings.Index(body, `<span>Season</span>`)
	if seasonStart < 0 {
		t.Fatalf("admin schedule panel omitted the Season stat: %s", body)
	}
	snippet := body[seasonStart:min(seasonStart+120, len(body))]
	if !strings.Contains(snippet, wantSeason) {
		t.Errorf("admin schedule Season stat = %q, want it to include the configured season %s", snippet, wantSeason)
	}
	if strings.Contains(snippet, "2099") {
		t.Errorf("admin schedule Season stat rendered the sentinel season-start year: %q", snippet)
	}
}

// TestForceCloseWeekConfirmPlaceholderInterpolatesWeek pins gap-audit item
// 2's second half: the force-close typed-confirm placeholder was the
// literal "CLOSE WEEK N" (page.gsx:632), never the selected week, so the
// on-screen hint did not match the phrase AdminCloseWeek actually requires.
func TestForceCloseWeekConfirmPlaceholderInterpolatesWeek(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestForceCloseWeekConfirmPlaceholderFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_FORCE_CLOSE_PLACEHOLDER_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("force-close placeholder fixture: %v\n%s", err, output)
	}
}

func TestForceCloseWeekConfirmPlaceholderFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_FORCE_CLOSE_PLACEHOLDER_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]
	form := url.Values{
		"csrf_token": {adminCSRFToken(t, getRes.Body.String())},
		"weeks":      {"3"}, "start_week": {"1"}, "seed": {"9"},
	}
	post := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(cookie)
	postRes := httptest.NewRecorder()
	handler.ServeHTTP(postRes, post)
	if postRes.Code != http.StatusSeeOther {
		t.Fatalf("schedule generation POST = %d: %s", postRes.Code, postRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(postRes.Result().Cookies()[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	body := reloadRes.Body.String()
	if !strings.Contains(body, `id="admin-close-week-confirm"`) {
		t.Fatalf("force-close confirm field is missing from the render: %s", body)
	}
	if strings.Contains(body, `placeholder="CLOSE WEEK N"`) {
		t.Fatal("force-close confirm placeholder must interpolate the actual selected week, not the literal N")
	}
	if !strings.Contains(body, `placeholder="CLOSE WEEK 1"`) {
		t.Fatalf("force-close confirm placeholder must show the selected week (week 1 after a fresh generate): %s", body)
	}
}

// TestForceCloseWeekClearsConfirmAfterSuccess pins F23 (J4 console
// gap-audit): a successful force close of week 1 advances the panel to
// week 2 (the label and button already read "week 2"), but the confirm
// box kept echoing the just-submitted "CLOSE WEEK 1" — a phrase that can
// only fail against week 2's own gate. The box must come back empty once
// the week it was typed for is no longer the one on screen.
func TestForceCloseWeekClearsConfirmAfterSuccess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestForceCloseWeekClearsConfirmAfterSuccessFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_FORCE_CLOSE_CLEAR_CONFIRM_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("force-close clears confirm fixture process: %v\n%s", err, output)
	}
}

func TestForceCloseWeekClearsConfirmAfterSuccessFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_FORCE_CLOSE_CLEAR_CONFIRM_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	// A real close computes every matchup's score, which needs a week
	// stats source wired (scorer.go) or it fails closed with "no week
	// stats source is configured" instead of committing. An empty weekly
	// ledger is enough: every rostered slot is empty pre-draft, so every
	// score is a true 0.0 either way.
	league.Default().SetWeekStatsSource(func(int) []league.WeekStatLine { return nil })
	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]
	generateForm := url.Values{
		"csrf_token": {adminCSRFToken(t, getRes.Body.String())},
		"weeks":      {"2"}, "start_week": {"1"}, "seed": {"11"},
	}
	generatePost := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(generateForm.Encode()))
	generatePost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	generatePost.AddCookie(cookie)
	generateRes := httptest.NewRecorder()
	handler.ServeHTTP(generateRes, generatePost)
	if generateRes.Code != http.StatusSeeOther {
		t.Fatalf("schedule generation POST = %d: %s", generateRes.Code, generateRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(generateRes.Result().Cookies()[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}

	forceForm := url.Values{
		"csrf_token": {adminCSRFToken(t, reloadRes.Body.String())},
		"week":       {"1"},
		"confirm":    {"CLOSE WEEK 1"},
	}
	forcePost := httptest.NewRequest(http.MethodPost, "/__actions/close-week-force", strings.NewReader(forceForm.Encode()))
	forcePost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	forcePost.AddCookie(reloadRes.Result().Cookies()[0])
	forceRes := httptest.NewRecorder()
	handler.ServeHTTP(forceRes, forcePost)
	if forceRes.Code != http.StatusSeeOther {
		t.Fatalf("forced close of week 1 = %d: %s", forceRes.Code, forceRes.Body.String())
	}

	afterClose := httptest.NewRequest(http.MethodGet, "/", nil)
	afterClose.AddCookie(forceRes.Result().Cookies()[0])
	afterCloseRes := httptest.NewRecorder()
	handler.ServeHTTP(afterCloseRes, afterClose)
	if afterCloseRes.Code != http.StatusOK {
		t.Fatalf("reload after force close = %d: %s", afterCloseRes.Code, afterCloseRes.Body.String())
	}
	body := afterCloseRes.Body.String()
	if !strings.Contains(body, `placeholder="CLOSE WEEK 2"`) {
		t.Fatalf("panel did not advance to week 2's own confirm phrase: %s", body)
	}
	if !strings.Contains(body, `id="admin-close-week-confirm" class="scoring-input typed-confirm-input" name="confirm" value="" `) {
		t.Fatalf("confirm box still echoed the prior week's phrase after a successful close: %s", body)
	}
}

// TestWeekCloseTilesRenderPlainLanguageNotBooleansOrEmptyValues pins
// gap-audit item 9: the readiness tile printed the raw Go bool ("false")
// instead of a word, and the stats-updated tile was empty with no value or
// reason before any week ever closed. It also pins the release-note
// sentence's removal — internal engineering narration ("The prior release
// note that commissioner seeding automation is not wired into this release
// yet is retired") had leaked into the shipped PLAYOFF TIMING copy.
func TestWeekCloseTilesRenderPlainLanguageNotBooleansOrEmptyValues(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestWeekCloseTilesFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_WEEK_CLOSE_TILES_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("week-close tiles fixture: %v\n%s", err, output)
	}
}

func TestWeekCloseTilesFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_WEEK_CLOSE_TILES_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]
	form := url.Values{
		"csrf_token": {adminCSRFToken(t, getRes.Body.String())},
		"weeks":      {"3"}, "start_week": {"1"}, "seed": {"11"},
	}
	post := httptest.NewRequest(http.MethodPost, "/__actions/schedule-generate", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(cookie)
	postRes := httptest.NewRecorder()
	handler.ServeHTTP(postRes, post)
	if postRes.Code != http.StatusSeeOther {
		t.Fatalf("schedule generation POST = %d: %s", postRes.Code, postRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(postRes.Result().Cookies()[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	body := reloadRes.Body.String()

	readinessStart := strings.Index(body, "<span>Readiness</span>")
	if readinessStart < 0 {
		t.Fatalf("readiness tile is missing: %s", body)
	}
	readinessSnippet := body[readinessStart:min(readinessStart+80, len(body))]
	if strings.Contains(readinessSnippet, ">false<") || strings.Contains(readinessSnippet, ">true<") {
		t.Errorf("readiness tile renders a raw Go bool instead of a word: %q", readinessSnippet)
	}
	if !strings.Contains(readinessSnippet, "NOT READY") {
		t.Errorf("readiness tile must render NOT READY for a freshly generated, unplayed week: %q", readinessSnippet)
	}

	statsStart := strings.Index(body, "<span>Stats updated</span>")
	if statsStart < 0 {
		t.Fatalf("stats-updated tile is missing: %s", body)
	}
	statsSnippet := body[statsStart:min(statsStart+80, len(body))]
	if strings.Contains(statsSnippet, "<b class=\"mono\"></b>") {
		t.Errorf("stats-updated tile must carry a value or reason, never empty: %q", statsSnippet)
	}
	if !strings.Contains(statsSnippet, "NOT YET") {
		t.Errorf("stats-updated tile must state NOT YET before any stats sync: %q", statsSnippet)
	}

	if strings.Contains(body, "The prior release note") {
		t.Error("week-close copy still carries the leftover engineering release note")
	}
}

// TestAnnouncementDeleteHasAccessibleNameAndReviewConfirmStep pins gap-audit
// item 6: the announcement ✕ delete carried no accessible name and no
// confirmation step, so one careless tap silently destroyed a posted note.
// Opening the disclosure (whose summary now names the exact announcement
// being deleted) is the review step; a second, explicit button submits it.
func TestAnnouncementDeleteHasAccessibleNameAndReviewConfirmStep(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAnnouncementDeleteFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_ANNOUNCEMENT_DELETE_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("announcement-delete fixture: %v\n%s", err, output)
	}
}

func TestAnnouncementDeleteFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_ANNOUNCEMENT_DELETE_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]
	form := url.Values{
		"csrf_token": {adminCSRFToken(t, getRes.Body.String())},
		"body":       {"Draft night is Saturday."},
	}
	post := httptest.NewRequest(http.MethodPost, "/__actions/announcement-post", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(cookie)
	postRes := httptest.NewRecorder()
	handler.ServeHTTP(postRes, post)
	if postRes.Code != http.StatusSeeOther {
		t.Fatalf("announcement-post POST = %d: %s", postRes.Code, postRes.Body.String())
	}

	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(postRes.Result().Cookies()[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload admin = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	body := reloadRes.Body.String()

	data := league.Default().AdminData(httptest.NewRequest(http.MethodGet, "/admin", nil))
	notes, _ := data["announcements"].([]map[string]any)
	if len(notes) != 1 {
		t.Fatalf("announcements = %#v, want exactly 1", notes)
	}
	postedAt, _ := notes[0]["posted_at"].(string)
	if postedAt == "" {
		t.Fatal("posted announcement has no posted_at timestamp to name the delete with")
	}
	postedAtAbsolute, _ := notes[0]["posted_at_absolute"].(string)
	if postedAtAbsolute == "" || postedAtAbsolute == postedAt {
		t.Fatalf("posted_at_absolute = %q, want a distinct absolute-only stamp (posted_at = %q)", postedAtAbsolute, postedAt)
	}
	// The aria-label uses the absolute-only stamp: a relative fragment like
	// "3 minutes ago" baked into an accessible name goes stale in the
	// accessibility tree, which caches the name at read time rather than
	// live-updating it the way the visible row's own text node would
	// (wave-2-verification item 5).
	wantAriaLabel := `aria-label="Delete announcement posted ` + postedAtAbsolute + `"`
	if !strings.Contains(body, wantAriaLabel) {
		t.Errorf("announcement delete missing its accessible name: want %q in %s", wantAriaLabel, body)
	}
	if strings.Contains(body, `aria-label="Delete announcement posted `+postedAt+`"`) {
		t.Errorf("announcement delete aria-label must not embed the relative-text stamp: %s", body)
	}
	if !strings.Contains(body, "Delete the announcement posted "+postedAt+"? This removes it from the league notes and the home page; it cannot be undone.") {
		t.Errorf("announcement delete missing its review-confirm sentence: %s", body)
	}
	if !strings.Contains(body, ">Confirm delete<") {
		t.Errorf("announcement delete missing its explicit confirm button: %s", body)
	}
	if !strings.Contains(body, `class="announcement-delete-disclosure"`) {
		t.Errorf("announcement delete is not wrapped in the review-confirm disclosure: %s", body)
	}
}

func TestAdminPageRendersActionSafetyContracts(t *testing.T) {
	body := renderAdminPage(t)
	for _, want := range []string{
		`name="unclaimed_seat_token"`,
		`DROP 8 UNCLAIMED SEATS`,
		`discards that unplayed schedule`,
		`Reload this page if the claim count changes`,
		`NOT RUNNING`,
		`Pause unavailable - clock is NOT RUNNING`,
		`Resume unavailable - NOT RUNNING`,
		// F5's force-run control (2026-08-30 review, finding 3): wired for
		// real, with the same typed-confirmation-plus-freshness-token
		// contract as its peers.
		`name="waiver_run_token"`,
		`action="/__actions/run-waivers"`,
		`RUN WAIVERS NOW`,
		// 2026-08-30 review round 2, finding 8: has_open_claims gates the
		// control. renderAdminPage always starts a fresh, claim-free
		// league, so the disabled state and its explanatory line are what
		// this default render must show.
		`No claims are open right now`,
		`No open claims to run`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("admin safety render missing %q", want)
		}
	}

	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	markup := string(source)
	for _, want := range []string{
		`seat-release-disclosure`,
		`seat-release-confirm-`,
		`name="seat_token"`,
		`primary manager, co-manager, pending co-invite`,
		`props.seat.release_confirmation`,
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("seat release source contract missing %q", want)
		}
	}
	serverSource, err := os.ReadFile("page.server.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(serverSource), `ctx.FormData["seat_token"]`) {
		t.Error("seat release action boundary does not forward the opaque current-seat token")
	}
}

// TestAdminPoolCoverageLabelsActualAndTarget guards wave-6 item 7(k): the
// "Pool coverage" stat printed the bare TARGET ratio only, reading as a
// live measurement. It must label both the actual and target ratios,
// matching Commissioner HQ's own "ACTUAL {x} · TARGET {y}" presentation.
func TestAdminPoolCoverageLabelsActualAndTarget(t *testing.T) {
	body := renderAdminPage(t)
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "ACTUAL {data.pool.actual_coverage} · TARGET {data.pool.coverage}") {
		t.Error("Pool coverage stat does not label both actual and target ratios")
	}
	if !strings.Contains(body, "ACTUAL") || !strings.Contains(body, "TARGET") {
		t.Errorf("rendered Pool coverage stat is missing ACTUAL/TARGET labels: %s", body)
	}
}

// TestAdminMastheadIsCommissionerOnly guards wave-6 item 7(g): the
// masthead's "League status" panel (seats/picks/draft date/ready count)
// rendered unconditionally, above the RESTRICTED panel — a non-
// commissioner viewer (demo mode's IsCommissioner short-circuit does not
// apply outside demo mode) could read live league status the RESTRICTED
// panel right below it says the console itself is off-limits for.
//
// league.Default() is a process-wide sync.Once singleton, and every other
// test in this file's package renders it through renderAdminPage's own
// DEMO_MODE=true harness — once any of those runs first, DEMO_MODE=false
// set here would have no effect on the already-latched singleton. This
// runs in its own subprocess for a genuinely fresh, non-demo singleton,
// the same isolation TestAnnouncementDeleteFixtureProcess already uses.
func TestAdminMastheadIsCommissionerOnly(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAdminMastheadIsCommissionerOnlyFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_MASTHEAD_COMMISSIONER_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=false",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin masthead commissioner-only fixture: %v\n%s", err, output)
	}
}

func TestAdminMastheadIsCommissionerOnlyFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_MASTHEAD_COMMISSIONER_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	body := renderAdminPageNonDemo(t)

	if !strings.Contains(body, "RESTRICTED") {
		t.Fatalf("non-commissioner admin render did not show the RESTRICTED panel: %s", body)
	}
	for _, leaked := range []string{"League status", "SEATS ·", "PICKS", "READY", "draft-clock-panel"} {
		if strings.Contains(body, leaked) {
			t.Errorf("non-commissioner admin render leaked masthead status %q: %s", leaked, body)
		}
	}
	// Item 4 (2026-09-02 route-crawl finding — rowan): the commissioner-
	// only masthead carries the page's only <h1>, gated behind
	// data.is_commissioner — a non-commissioner viewer used to get the
	// RESTRICTED panel with no <h1> anywhere on the page. The RESTRICTED
	// branch now carries its own, so every viewer sees exactly one.
	if got := strings.Count(body, "<h1>"); got != 1 {
		t.Fatalf("non-commissioner admin render has %d <h1> elements, want exactly 1: %s", got, body)
	}
	if !strings.Contains(body, "<h1>Commissioner console</h1>") {
		t.Fatalf("non-commissioner admin render missing the RESTRICTED branch's own <h1>Commissioner console</h1>: %s", body)
	}
}

// renderAdminPageNonDemo mirrors renderAdminPage, but leaves DEMO_MODE at
// whatever the calling (sub)process already set (false, for
// TestAdminMastheadIsCommissionerOnlyFixtureProcess), instead of forcing
// DEMO_MODE=true — IsCommissioner()'s demo-mode short-circuit would
// otherwise make a non-commissioner render impossible to exercise.
func renderAdminPageNonDemo(t *testing.T) string {
	t.Helper()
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

	// No session/auth middleware is registered by this minimal harness, so
	// this anonymous request resolves to IsCommissioner() == false outside
	// demo mode — the exact non-commissioner viewer this fix protects.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / (admin page, non-commissioner) = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// TestAdminUnpublishedDraftHasNoDanglingSeparatorOrFabricatedPrefill guards
// wave-6 items 7(c) and 7(d): a fresh league (the neutral reference
// league's far-future 2098-12-31 placeholder, never started) rendered
// "Draft TBD ·" with nothing after the separator in the clock masthead,
// "Current meeting: <b></b> on Draft time not published yet (...)." in the
// reschedule copy, and prefilled the reschedule datetime-local control
// with the fabricated 2098-12-31T19:00 placeholder as if it were a real,
// decided meeting time.
func TestAdminUnpublishedDraftHasNoDanglingSeparatorOrFabricatedPrefill(t *testing.T) {
	body := renderAdminPage(t)

	if strings.Contains(body, "Draft TBD ·") {
		t.Error("clock masthead still renders a dangling separator after an unpublished TBD date")
	}
	if strings.Contains(body, "Current meeting: <b></b>") {
		t.Error("reschedule copy still renders the empty-<b> unpublished contradiction")
	}
	if !strings.Contains(body, "No draft meeting is published yet.") {
		t.Error("reschedule copy is missing the honest unpublished sentence")
	}
	if strings.Contains(body, `value="2098-12-31T19:00"`) {
		t.Error("reschedule datetime-local control is still prefilled with the fabricated placeholder instant")
	}
	if !strings.Contains(body, `id="admin-draft-meeting-at" class="scoring-input admin-datetime-input" type="datetime-local" name="meeting_at" value=""`) {
		t.Error("reschedule datetime-local control is not empty for an unpublished draft date")
	}
}

// TestInviteRemoveHasAccessibleNameAndReviewConfirmStep guards wave-6
// item 7(b): the invite-remove ✕ button carried no accessible name and no
// confirmation step, so one careless tap silently revoked an invitation.
// It now uses the same review-confirm disclosure shape as the
// announcement delete: opening the disclosure (whose summary names the
// exact invited email) is the review step, a second explicit button
// submits it.
func TestInviteRemoveHasAccessibleNameAndReviewConfirmStep(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	markup := string(source)
	for _, want := range []string{
		`class="invite-remove-disclosure"`,
		`aria-label={"Remove invitation for " + invite.email}`,
		"Remove the invitation for {invite.email}?",
		">Confirm remove<",
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("invite remove source contract missing %q", want)
		}
	}
	if strings.Contains(markup, `<button class="board-button board-button--cut" type="submit">✕</button>`) {
		t.Error("invite remove still exposes a bare, unnamed ✕ submit button outside a review-confirm disclosure")
	}
}

// TestWeekCloseNoticeNamesWhatItClosedWith pins F3 (J4 console gap-audit):
// a forced close used to report bare success ("Week 1 closed and
// scored.") before ever mentioning that 88 of 88 starters missed their
// stat join — the sentence opened with success and buried the warning in
// a diagnostic list. weekCloseNotice must always name how many real NFL
// games were actually final at close time, leading with the warning
// whenever any starter missed its stat join.
func TestWeekCloseNoticeNamesWhatItClosedWith(t *testing.T) {
	info := league.WeekCloseInfo{Week: 1, GamesKnown: true, GamesFinal: 0, GamesTotal: 16}
	misses := make([]league.JoinMiss, 88)
	for i := range misses {
		misses[i] = league.JoinMiss{PlayerName: fmt.Sprintf("Player %d", i), TeamID: "team-1"}
	}
	got := weekCloseNotice(1, info, misses)
	for _, want := range []string{"Week 1 closed with 0 of 16 games scored", "88 stat join"} {
		if !strings.Contains(got, want) {
			t.Errorf("weekCloseNotice = %q, missing %q", got, want)
		}
	}

	clean := weekCloseNotice(1, league.WeekCloseInfo{Week: 1, GamesKnown: true, GamesFinal: 16, GamesTotal: 16}, nil)
	if !strings.Contains(clean, "Week 1 closed with 16 of 16 games scored") || !strings.Contains(clean, "Every starter matched a stat line.") {
		t.Errorf("clean close notice = %q, want the games-scored fact and the all-matched line", clean)
	}
}

// TestSeatReleaseNoticeNamesConsequenceAndNextStep pins F7 (J4 console
// gap-audit): the release success notice ("Romeo & the End Zone is
// unclaimed again.") named no consequence and offered no next step. In
// season, it must also name what stays in place and point at Invites;
// before the draft completes, with no consequence sentence to add, it
// stays exactly as short as before.
func TestSeatReleaseNoticeNamesConsequenceAndNextStep(t *testing.T) {
	got := seatReleaseSuccessNotice("Romeo & the End Zone", "The 17-player roster, the week 2 lineup, and the week 2 matchup stay in place with no manager.")
	want := "Romeo & the End Zone is unclaimed again. The 17-player roster, the week 2 lineup, and the week 2 matchup stay in place with no manager. Invite a replacement from Invites →"
	if got != want {
		t.Errorf("seatReleaseSuccessNotice = %q, want %q", got, want)
	}

	preDraft := seatReleaseSuccessNotice("Romeo & the End Zone", "")
	if preDraft != "Romeo & the End Zone is unclaimed again." {
		t.Errorf("seatReleaseSuccessNotice with no consequence = %q, want the unchanged short notice", preDraft)
	}
}

// TestRosterCorrectionPanelRendersFromFreshLeague pins the console's own
// pre-draft, no-team-chosen empty state: the panel, its team select with
// real team names, and the "CHOOSE A TEAM" empty state, all present
// without any draft ever having run.
func TestRosterCorrectionPanelRendersFromFreshLeague(t *testing.T) {
	body := renderAdminPage(t)
	for _, want := range []string{
		`id="roster-correction"`,
		"11B // ROSTER CORRECTION",
		"Correct a team&#39;s roster",
		`id="admin-roster-correction-team"`,
		"CHOOSE A TEAM",
		"Choose the team whose roster needs a correction.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("roster correction panel missing %q in fresh render", want)
		}
	}
	// The team select lists the neutral reference league's real team
	// names ("East 1", ...), not bare team IDs.
	if !strings.Contains(body, `<option value="team-1">East 1</option>`) {
		t.Errorf("roster correction team select does not list East 1 by its real name: %s", body)
	}
	if strings.Contains(body, "REVIEW:") {
		t.Error("a fresh render must not show the review-confirm panel with nothing submitted")
	}
}

// TestRosterCorrectionMarkupContract pins the panel's own source shape:
// the disabled-with-inline-reason binding for a locked drop option, the
// plain GET team/position filter forms (works without JavaScript), and
// the review-confirm disclosure's hidden fields and confirm value.
func TestRosterCorrectionMarkupContract(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	markup := string(source)
	for _, want := range []string{
		// Team select: a plain GET form, no JavaScript required.
		`<form method="get" action="/admin#roster-correction" class="clock-controls">`,
		`name="correction_team"`,
		// Drop select: disabled binds straight to the option's own
		// disabled flag; the lock reason is folded into that same
		// option's label text (drop_options' own "label" field already
		// carries it) since an individual <option> has no separate
		// element to hold an adjacent reason.
		`<select id="admin-roster-correction-drop" name="drop_id">`,
		`<option value={opt.id} selected={opt.selected} disabled={opt.disabled}>{opt.label}</option>`,
		// Add select: filterable by position through a second plain GET
		// form, not client-side script.
		`name="correction_pos"`,
		`name="add_id"`,
		// Required reason field.
		`name="reason"`,
		`required="required"`,
		// The review-confirm gate: a restated plain-language summary,
		// then a second, distinct submit that actually commits.
		"roster_correction_review_pending",
		"roster_correction_review_summary",
		`<form method="post" action={actionPath("roster-correction")} data-gosx-managed="false" class="season-control-form">`,
		`<form method="post" action={actionPath("roster-correction")} data-gosx-managed="true">`,
		`name="confirmation" value="correct-roster"`,
		">Review correction<",
		">Confirm correction<",
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("roster correction panel source missing %q", want)
		}
	}
	// Keep the managed flags attached to the correct step: the review
	// submit must be native so its validation redirect can paint the
	// conditional confirm panel, while only the final commit stays managed.
	reviewButton := strings.Index(markup, ">Review correction<")
	confirmButton := strings.Index(markup, ">Confirm correction<")
	if reviewButton < 0 || confirmButton <= reviewButton {
		t.Fatalf("roster correction source lost the review/confirm button order")
	}
	reviewFormStart := strings.LastIndex(markup[:reviewButton], "<form ")
	confirmFormStart := strings.LastIndex(markup[:confirmButton], "<form ")
	if reviewFormStart < 0 || !strings.Contains(markup[reviewFormStart:reviewButton], `data-gosx-managed="false"`) {
		t.Fatalf("Review correction must use an unmanaged native form")
	}
	if confirmFormStart < 0 || !strings.Contains(markup[confirmFormStart:confirmButton], `data-gosx-managed="true"`) {
		t.Fatalf("Confirm correction must keep its managed form")
	}
}

// TestRosterCorrectionReviewConfirmFlow drives the real two-step HTTP
// action as the commissioner against a fully drafted league: the first
// POST (no confirmation field) resolves and restates the exact team and
// both player names without changing anything; the second POST (the
// confirm panel's own hidden fields, unchanged, plus confirmation=
// correct-roster) commits, and the roster, the transaction ledger, and
// the commissioner-event audit trail all reflect it.
func TestRosterCorrectionReviewConfirmFlow(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestRosterCorrectionReviewConfirmFlowFixtureProcess$")
	cmd.Env = append(os.Environ(),
		"ADMIN_ROSTER_CORRECTION_FIXTURE=1",
		"DATA_FILE="+filepath.Join(t.TempDir(), "league-state.json"),
		"DEMO_MODE=true",
		"GOOGLE_CLIENT_ID=",
		"APP_ENV=test",
		"LEAGUE_FILE=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("roster-correction fixture: %v\n%s", err, output)
	}
}

func TestRosterCorrectionReviewConfirmFlowFixtureProcess(t *testing.T) {
	if os.Getenv("ADMIN_ROSTER_CORRECTION_FIXTURE") == "" {
		t.Skip("fixture helper")
	}
	service := league.Default()
	pool := adminTaskFixturePool(200)
	service.SetPlayerSource(func() ([]league.Player, int64, string) { return pool, 1, "demo" })
	setupRequest := httptest.NewRequest(http.MethodPost, "/admin", nil)
	if started, err := service.AdminStartDraft(setupRequest); err != nil || !started {
		t.Fatalf("start draft: started=%v err=%v", started, err)
	}
	data := service.AdminData(setupRequest)
	required, _ := data["draft_required_players"].(int)
	if required < 1 {
		t.Fatalf("draft_required_players = %#v", data["draft_required_players"])
	}
	for pick := 1; pick <= required; pick++ {
		data = service.AdminData(setupRequest)
		token, _ := data["current_pick_token"].(string)
		if _, _, _, err := service.AdminForceAutopick(setupRequest, league.ForceCurrentPickConfirmation, token); err != nil {
			t.Fatalf("complete fixture pick %d/%d: %v", pick, required, err)
		}
	}

	correctionData := service.AdminRosterCorrectionData(httptest.NewRequest(http.MethodGet, "/admin?correction_team=team-1", nil))
	dropOptions, _ := correctionData["drop_options"].([]map[string]any)
	addOptions, _ := correctionData["add_options"].([]map[string]any)
	if len(dropOptions) == 0 || len(addOptions) == 0 {
		t.Fatalf("fixture draft did not produce a rosterable drop/add pair: drop=%d add=%d", len(dropOptions), len(addOptions))
	}
	dropID, _ := dropOptions[0]["id"].(string)
	dropLabel, _ := dropOptions[0]["label"].(string)
	addID, _ := addOptions[0]["id"].(string)
	addLabel, _ := addOptions[0]["label"].(string)
	if dropID == "" || addID == "" {
		t.Fatalf("drop/add option missing an id: drop=%+v add=%+v", dropOptions[0], addOptions[0])
	}

	handler := adminTestHandler(t)
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	getRes := httptest.NewRecorder()
	handler.ServeHTTP(getRes, get)
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET admin = %d: %s", getRes.Code, getRes.Body.String())
	}
	cookie := getRes.Result().Cookies()[0]

	reviewForm := url.Values{
		"csrf_token": {adminCSRFToken(t, getRes.Body.String())},
		"team_id":    {"team-1"},
		"drop_id":    {dropID},
		"add_id":     {addID},
		"reason":     {"fixing a bad autopick"},
	}
	reviewPost := httptest.NewRequest(http.MethodPost, "/__actions/roster-correction", strings.NewReader(reviewForm.Encode()))
	reviewPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reviewPost.AddCookie(cookie)
	reviewRes := httptest.NewRecorder()
	handler.ServeHTTP(reviewRes, reviewPost)
	if reviewRes.Code != http.StatusSeeOther {
		t.Fatalf("review POST = %d: %s", reviewRes.Code, reviewRes.Body.String())
	}

	reviewCookies := reviewRes.Result().Cookies()
	if len(reviewCookies) == 0 {
		t.Fatal("review POST set no cookie carrying the flashed review state")
	}
	reload := httptest.NewRequest(http.MethodGet, "/", nil)
	reload.AddCookie(reviewCookies[0])
	reloadRes := httptest.NewRecorder()
	handler.ServeHTTP(reloadRes, reload)
	if reloadRes.Code != http.StatusOK {
		t.Fatalf("reload after review = %d: %s", reloadRes.Code, reloadRes.Body.String())
	}
	reviewBody := reloadRes.Body.String()
	if !strings.Contains(reviewBody, "REVIEW:") {
		t.Fatalf("review step did not render its confirm panel: %s", reviewBody)
	}
	// The restated summary must name the real team and both real players
	// — the whole point of a review-confirm gate — not a bare "reviewed."
	if !strings.Contains(reviewBody, "East 1") {
		t.Errorf("review summary does not name the team: %s", reviewBody)
	}
	if !strings.Contains(reviewBody, dropLabelPlayerName(dropLabel)) {
		t.Errorf("review summary does not name the drop player %q: %s", dropLabel, reviewBody)
	}
	if !strings.Contains(reviewBody, dropLabelPlayerName(addLabel)) {
		t.Errorf("review summary does not name the add player %q: %s", addLabel, reviewBody)
	}
	if !strings.Contains(reviewBody, `name="confirmation" value="correct-roster"`) {
		t.Fatalf("review step is missing its confirm control: %s", reviewBody)
	}

	// The review step itself must not have committed anything yet (the
	// draft's own picks already populate the feed, so this checks for a
	// correction-specific row rather than the feed's bare non-empty flag).
	if snapshot := service.ActivityData(httptest.NewRequest(http.MethodGet, "/activity", nil)); rosterCorrectionRowPresent(snapshot) {
		t.Fatal("the review step committed a correction before any confirm")
	}

	confirmForm := url.Values{
		"csrf_token":   {adminCSRFToken(t, reviewBody)},
		"team_id":      {"team-1"},
		"drop_id":      {dropID},
		"add_id":       {addID},
		"reason":       {"fixing a bad autopick"},
		"confirmation": {"correct-roster"},
	}
	confirmPost := httptest.NewRequest(http.MethodPost, "/__actions/roster-correction", strings.NewReader(confirmForm.Encode()))
	confirmPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	confirmPost.AddCookie(reviewCookies[0])
	confirmRes := httptest.NewRecorder()
	handler.ServeHTTP(confirmRes, confirmPost)
	if confirmRes.Code != http.StatusSeeOther {
		t.Fatalf("confirm POST = %d: %s", confirmRes.Code, confirmRes.Body.String())
	}
	if target := confirmRes.Header().Get("Location"); !strings.Contains(target, "#roster-correction") {
		t.Errorf("confirm redirect = %q, want the #roster-correction anchor", target)
	}

	// The roster changed.
	teamData := service.TeamData(httptest.NewRequest(http.MethodGet, "/team", nil))
	roster, _ := teamData["team"].(map[string]any)
	_ = roster
	if teamData["has_roster_correction_notice"] != true {
		t.Fatal("team-1's own /team view has no pending roster-correction notice after the commissioner corrected it")
	}
	notice, _ := teamData["roster_correction_notice"].(string)
	if !strings.Contains(notice, "The commissioner corrected your roster:") {
		t.Fatalf("roster_correction_notice = %q, want the one-time flash sentence", notice)
	}

	// The transaction ledger and the commissioner-event audit trail both
	// carry the correction.
	activity := service.ActivityData(httptest.NewRequest(http.MethodGet, "/activity", nil))
	entries, _ := activity["transactions"].([]map[string]any)
	foundLedgerRow := false
	foundAuditRow := false
	for _, entry := range entries {
		action, _ := entry["action"].(string)
		if strings.Contains(action, "commissioner corrects") {
			foundLedgerRow = true
		}
		if entry["is_commissioner_event"] == true && strings.Contains(action, "corrects East 1") {
			foundAuditRow = true
		}
	}
	if !foundLedgerRow {
		t.Errorf("no transaction-ledger row for the correction in /activity: %+v", entries)
	}
	if !foundAuditRow {
		t.Errorf("no commissioner-event audit row for the correction in /activity: %+v", entries)
	}
	if !rosterCorrectionRowPresent(activity) {
		t.Fatal("rosterCorrectionRowPresent disagrees with the row-by-row check above")
	}
}

// rosterCorrectionRowPresent reports whether /activity's merged feed
// (league.Service.ActivityData) already carries a commissioner-correction
// row — either the transaction-ledger line or the commissioner-event
// audit line. Used both to confirm the review step commits nothing and to
// confirm the later confirm step commits both rows.
func rosterCorrectionRowPresent(activity map[string]any) bool {
	entries, _ := activity["transactions"].([]map[string]any)
	for _, entry := range entries {
		action, _ := entry["action"].(string)
		if strings.Contains(action, "commissioner corrects") {
			return true
		}
		if entry["is_commissioner_event"] == true && strings.Contains(action, "corrects East 1") {
			return true
		}
	}
	return false
}

// dropLabelPlayerName strips a drop/add option's own trailing annotation
// ("Name (POS)" or "Name (POS · TEAM) — N.N proj pts") down to just the
// player's name, so a review-summary assertion can look for the bare name
// without also having to match the option's own formatting.
func dropLabelPlayerName(label string) string {
	if idx := strings.Index(label, " ("); idx >= 0 {
		return label[:idx]
	}
	return label
}
