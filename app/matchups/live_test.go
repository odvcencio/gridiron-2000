package matchups

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestScoresLiveBroadcastsOnlyWhenVersionMoves(t *testing.T) {
	var version atomic.Int64
	version.Store(1)
	updates := newScoresLive(version.Load, func() string { return "fp" })
	if updates.observe(true) {
		t.Fatal("first observation is a baseline, not a broadcast")
	}
	if updates.observe(true) {
		t.Fatal("unchanged version broadcast")
	}
	version.Store(2)
	if !updates.observe(true) {
		t.Fatal("moved version did not broadcast")
	}
}

func TestScoresLiveHubUsesBoundedSameOriginPolicy(t *testing.T) {
	var version atomic.Int64
	version.Store(7)
	updates := newScoresLive(version.Load, func() string { return "fp" })
	if updates.hub.MaxClients != 64 || !updates.hub.RequireOrigin {
		t.Fatalf("hub connection policy = clients %d, require origin %v", updates.hub.MaxClients, updates.hub.RequireOrigin)
	}
	if updates.hub.MaxMessagesPerSecond != 2 || updates.hub.MaxMessageBurst != 4 {
		t.Fatalf("hub inbound policy = rate %d, burst %d", updates.hub.MaxMessagesPerSecond, updates.hub.MaxMessageBurst)
	}
	path, err := url.Parse(updates.bindingPath())
	if err != nil {
		t.Fatal(err)
	}
	if path.Path != ScoresLiveHubPath || path.Query().Get(scoresLiveSinceKey) != "7" {
		t.Fatalf("binding path = %q", path.String())
	}
}

func TestScoresLiveHandlerRejectsMutationAndUnauthorizedBeforeUpgrade(t *testing.T) {
	var version atomic.Int64
	version.Store(1)
	updates := newScoresLive(version.Load, func() string { return "fp" })
	handler := updates.handler(func(*http.Request) bool { return true })
	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, ScoresLiveHubPath, nil))
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST = %d allow=%q", post.Code, post.Header().Get("Allow"))
	}

	unauthorized := updates.handler(func(*http.Request) bool { return false })
	response := httptest.NewRecorder()
	unauthorized.ServeHTTP(response, httptest.NewRequest(http.MethodGet, ScoresLiveHubPath, nil))
	if response.Code != http.StatusUnauthorized || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unauthorized = %d cache=%q", response.Code, response.Header().Get("Cache-Control"))
	}
}

func TestScoresLiveHubPushesChangesAndRepairsAStaleReconnect(t *testing.T) {
	var version atomic.Int64
	version.Store(1)
	updates := newScoresLive(version.Load, func() string { return "fp-" + strconv.FormatInt(version.Load(), 10) })
	updates.observe(false)
	server := httptest.NewServer(updates.handler(func(*http.Request) bool { return true }))
	defer server.Close()
	// seenVersions tracks every scores:changed payload version this test
	// observes, in receipt order, so it can assert none of them regress
	// (round-2 review of commit 917cf4f, finding 5): a client that has
	// already rendered version N must never be told to render something
	// older.
	var seenVersions []int64
	assertNonDecreasing := func(version int64) {
		t.Helper()
		if len(seenVersions) > 0 && version < seenVersions[len(seenVersions)-1] {
			t.Fatalf("payload version regressed: %v then %d", seenVersions, version)
		}
		seenVersions = append(seenVersions, version)
	}

	first := dialScoresLive(t, server.URL, "1")
	readScoresEvent(t, first, "__welcome")
	version.Store(2)
	if !updates.observe(true) {
		t.Fatal("moved version was not observed")
	}
	if got := readScoresEvent(t, first, scoresLiveEvent); got.Version != 2 || got.Fingerprint != "fp-2" {
		t.Fatalf("change payload = %+v", got)
	} else {
		assertNonDecreasing(got.Version)
	}
	_ = first.Close()
	version.Store(3)
	reconnected := dialScoresLive(t, server.URL, "2") // stale since: one repair frame
	defer reconnected.Close()
	readScoresEvent(t, reconnected, "__welcome")
	if got := readScoresEvent(t, reconnected, scoresLiveEvent); got.Version != 3 {
		t.Fatalf("repair payload = %+v", got)
	} else {
		assertNonDecreasing(got.Version)
	}
	current := dialScoresLive(t, server.URL, "3") // current since: no repair frame
	defer current.Close()
	readScoresEvent(t, current, "__welcome")
	if err := current.SetReadDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := current.ReadMessage(); err == nil {
		t.Fatal("a current reconnect must receive no repair frame")
	}
	if len(seenVersions) != 2 || seenVersions[0] != 2 || seenVersions[1] != 3 {
		t.Fatalf("seenVersions = %v, want [2 3]", seenVersions)
	}
}

func TestScoresLiveBindingsAreDeclared(t *testing.T) {
	for path, want := range map[string][]string{
		"page.gsx":                  {`data-gosx-live-on="scores:changed roster:changed"`, `data-gosx-revalidate-src="/api/league/matchups-version"`},
		"page.server.go":            {"EnableBootstrap()", "BindHub(ScoresLiveHubName, RosterLiveBindingPath("},
		"../page.gsx":               {`data-gosx-live-on="scores:changed roster:changed"`},
		"../page.server.go":         {"EnableBootstrap()", "matchupspage.ScoresLiveHubName", "matchupspage.RosterLiveBindingPath("},
		"../team/page.gsx":          {`data-gosx-region-on="scores:changed roster:changed"`},
		"../team/page.server.go":    {"matchupspage.ScoresLiveHubName", "matchupspage.RosterLiveBindingPath("},
		"../players/page.gsx":       {`data-gosx-region-on="roster:changed"`},
		"../players/page.server.go": {"matchupspage.ScoresLiveHubName", "matchupspage.RosterLiveBindingPath("},
	} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range want {
			if !strings.Contains(string(source), needle) {
				t.Errorf("%s lacks %q", path, needle)
			}
		}
	}
}

func TestRosterLivePushAndReconnectRepair(t *testing.T) {
	var rosterVersion atomic.Int64
	rosterVersion.Store(4)
	updates := newScoresLive(func() int64 { return 1 }, nil)
	updates.rosterVersion = rosterVersion.Load
	server := httptest.NewServer(updates.handler(func(*http.Request) bool { return true }))
	defer server.Close()

	pool := dialScoresLive(t, server.URL, "1", "4")
	defer pool.Close()
	readScoresEvent(t, pool, "__welcome")
	rosterVersion.Store(5)
	updates.BroadcastRoster(5)
	if got := readScoresEvent(t, pool, rosterLiveEvent); got.Version != 5 {
		t.Fatalf("roster change version = %d, want 5", got.Version)
	}

	team := dialScoresLive(t, server.URL, "1", "4")
	defer team.Close()
	readScoresEvent(t, team, "__welcome")
	if got := readScoresEvent(t, team, rosterLiveEvent); got.Version != 5 {
		t.Fatalf("reconnect repair version = %d, want 5", got.Version)
	}
}

func dialScoresLive(t *testing.T, serverURL, since string, rosterSince ...string) *websocket.Conn {
	t.Helper()
	query := url.Values{scoresLiveSinceKey: {since}}
	if len(rosterSince) > 0 {
		query.Set(rosterLiveSinceKey, rosterSince[0])
	}
	target := "ws" + strings.TrimPrefix(serverURL, "http") + ScoresLiveHubPath + "?" + query.Encode()
	header := http.Header{"Origin": []string{serverURL}}
	connection, response, err := websocket.DefaultDialer.Dial(target, header)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		t.Fatalf("dial scores hub (status %d): %v", status, err)
	}
	return connection
}

func readScoresEvent(t *testing.T, connection *websocket.Conn, wantEvent string) scoresLivePayload {
	t.Helper()
	if err := connection.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for attempts := 0; attempts < 4; attempts++ {
		var message struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := connection.ReadJSON(&message); err != nil {
			t.Fatalf("read %s event: %v", wantEvent, err)
		}
		if message.Event != wantEvent {
			continue
		}
		if wantEvent == "__welcome" {
			return scoresLivePayload{}
		}
		var payload scoresLivePayload
		if err := json.Unmarshal(message.Data, &payload); err != nil {
			t.Fatalf("decode %s payload: %v", wantEvent, err)
		}
		return payload
	}
	t.Fatalf("did not receive %s event", wantEvent)
	return scoresLivePayload{}
}
