package wire

import (
	"fmt"
	"gridiron-2000/internal/actionui"
	"log"
	"net/http"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	"gridiron-2000/internal/league"
	"gridiron-2000/internal/openstats"
	signalwire "gridiron-2000/internal/wire"
	"m31labs.dev/gosx"
	"m31labs.dev/gosx/action"
	"m31labs.dev/gosx/auth"
	"m31labs.dev/gosx/ir"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

// wireFilterOption is one entry in the wire page's category filter strip
// (WireFilterOptions below). Slug is the query-string value the fragment
// endpoint and the page's own Load both read; Label is the button text.
type wireFilterOption struct {
	Slug  string
	Label string
}

// WireFilterOptions is the fixed category vocabulary the wire feed accepts,
// in display order. The "All" entry's empty Slug means "no category
// filter" everywhere a category is read (Recent, the fragment endpoint).
var WireFilterOptions = []wireFilterOption{
	{"", "All"},
	{"touchdown", "Scores"},
	{"injury", "Injuries"},
	{"practice", "Practice"},
	{"inactive", "Inactive"},
	{"transaction", "Moves"},
	{"weather", "Weather"},
	{"news", "News"},
	{"market", "Market"},
	{"community", "Tips"},
}

const (
	wireCommunityAnchor   = "#community-input"
	wireReturnTargetField = action.ReturnTargetField
)

// wireVisibleSignalCount/wireVisibleFeedCount/wireVisibleSourceCount cap
// how many rows each of /wire's three list-shaped sections (the news
// feed, the RSS/syndication feed list, and the tracked Bluesky accounts)
// render open by default (item 5, wave 7b): the 2026-08-31 audit found
// the page ran 14,933px (17.7 screens) tall at 390px, almost entirely the
// uncollapsed feed. Anything past the cap still renders — inside a native
// <details data-> "Show N more" the manager opens locally, no fetch — so
// nothing is ever hidden from a no-JS reader, just deferred past a fold.
const (
	wireVisibleSignalCount = 6
	wireVisibleFeedCount   = 6
	wireVisibleSourceCount = 6
)

// WireFeedListView is WireFeedList's (page.gsx) spread source: the same
// visible-head/collapsed-tail split both Page()'s first render and
// FeedFragmentWithError's poll response build from splitSignalCards, so
// neither path can drift from the other's idea of where the fold sits.
type WireFeedListView struct {
	Visible       []WireSignalCard
	Overflow      []WireSignalCard
	HasOverflow   bool
	OverflowCount int
}

func wireFeedListView(items []WireSignalCard, n int) WireFeedListView {
	visible, overflow := splitSignalCards(items, n)
	return WireFeedListView{
		Visible:       visible,
		Overflow:      overflow,
		HasOverflow:   len(overflow) > 0,
		OverflowCount: len(overflow),
	}
}

// splitSignalCards divides items at n, returning the whole slice as
// "visible" and a nil "overflow" when there is nothing past the cap to
// collapse — so a short feed (the common case outside a busy game day)
// never renders an empty, pointless "Show 0 more" toggle.
func splitSignalCards(items []WireSignalCard, n int) (visible, overflow []WireSignalCard) {
	if len(items) <= n {
		return items, nil
	}
	return items[:n], items[n:]
}

// splitMaps is splitSignalCards' twin for the source-panel's two
// map-shaped lists (feeds, Bluesky sources) — same cap/overflow shape,
// generic over the "any" fields those maps carry rather than
// WireSignalCard's typed struct fields.
func splitMaps(items []map[string]any, n int) (visible, overflow []map[string]any) {
	if len(items) <= n {
		return items, nil
	}
	return items[:n], items[n:]
}

// wireCategory is the single allowlist boundary for the category query used
// by the page, feed fragment, and submit form. Unknown or hostile values are
// dropped rather than copied into a redirect or filter link.
func wireCategory(category string) string {
	category = strings.ToLower(strings.TrimSpace(category))
	for _, option := range WireFilterOptions {
		if option.Slug == category {
			return category
		}
	}
	return ""
}

// wireCategoryNouns names each filter category in a plain, singular noun
// for a sentence — "No <noun> stories ..." (F4, gap-audit J6) — reusing
// the same vocabulary the chip labels already carry, not a second set of
// words for the same idea.
var wireCategoryNouns = map[string]string{
	"touchdown":   "score",
	"injury":      "injury",
	"practice":    "practice",
	"inactive":    "inactive",
	"transaction": "move",
	"weather":     "weather",
	"news":        "news",
	"market":      "market",
	"community":   "community",
}

func wireCategoryNoun(category string) string {
	if noun, ok := wireCategoryNouns[category]; ok {
		return noun
	}
	return "signal"
}

// wireCategoryCounts tallies items by category across the current window —
// the same window the "All" chip already covers — so every filter chip can
// show a real count instead of a fixed vocabulary that may or may not match
// what the classifier is actually assigning today (F4 root cause).
func wireCategoryCounts(items []signalwire.Signal) map[string]int {
	counts := make(map[string]int, len(items))
	for _, item := range items {
		counts[item.Category]++
	}
	return counts
}

// wireWindowLabel names how far back the current window reaches — now
// minus the oldest item still on it — for the filtered-empty state's "No
// <category> stories in the last <window>" sentence (F4). "hour" is the
// honest floor for an empty or brand-new wire, never a divide-by-zero
// duration.
func wireWindowLabel(now time.Time, items []signalwire.Signal) string {
	oldest := now
	found := false
	for _, item := range items {
		at := item.OccurredAt
		if at.IsZero() {
			at = item.ObservedAt
		}
		if at.IsZero() {
			continue
		}
		if !found || at.Before(oldest) {
			oldest = at
			found = true
		}
	}
	if !found {
		return "hour"
	}
	d := now.Sub(oldest)
	n, unit := 1, "hour"
	switch {
	case d < time.Hour:
		if n = int(d / time.Minute); n < 1 {
			n = 1
		}
		unit = "minute"
	case d < 24*time.Hour:
		if n = int(d / time.Hour); n < 1 {
			n = 1
		}
		unit = "hour"
	default:
		if n = int(d / (24 * time.Hour)); n < 1 {
			n = 1
		}
		unit = "day"
	}
	return fmt.Sprintf("%d %s", n, league.Plural(n, unit))
}

// wireNearestFilter finds the chip closest, in display order, to category
// that actually holds an item right now — the filtered-empty state's "try
// this instead" link (F4). ok is false only when nothing but "All" has
// items, which the wire-unconfigured branch already covers on its own.
func wireNearestFilter(filters []map[string]any, category string) (label, href string, ok bool) {
	activeIndex := -1
	for i, f := range filters {
		if slug, _ := f["slug"].(string); slug == category {
			activeIndex = i
			break
		}
	}
	bestDistance := -1
	for i, f := range filters {
		slug, _ := f["slug"].(string)
		if slug == "" || slug == category {
			continue
		}
		hasItems, _ := f["has_items"].(bool)
		if !hasItems {
			continue
		}
		distance := i - activeIndex
		if distance < 0 {
			distance = -distance
		}
		if bestDistance == -1 || distance < bestDistance {
			bestDistance = distance
			label, _ = f["base_label"].(string)
			href, _ = f["href"].(string)
			ok = true
		}
	}
	return
}

// wireRedirectTarget builds the canonical same-origin return target for the
// community form. url.Values performs query escaping; the path and anchor
// are constants, so form data cannot steer a redirect outside the Wire page.
func wireRedirectTarget(category string) string {
	values := neturl.Values{}
	if category := wireCategory(category); category != "" {
		values.Set("category", category)
	}
	target := "/wire"
	if encoded := values.Encode(); encoded != "" {
		target += "?" + encoded
	}
	return target + wireCommunityAnchor
}

// wireRequestWithActionCategory restores the category from a flashed action
// view before loading a native PRG response. Only the Wire allowlist can
// affect the query; the action's other submitted values remain local form
// state.
func wireRequestWithActionCategory(request *http.Request, view action.View) *http.Request {
	if request == nil {
		return request
	}
	clone := request.Clone(request.Context())
	query := clone.URL.Query()
	if category := wireCategory(view.Value("category")); category != "" {
		query.Set("category", category)
	} else {
		query.Del("category")
	}
	clone.URL.RawQuery = query.Encode()
	return clone
}

// wireReturnTargetForData mirrors the category-normalized page state in the
// hidden GoSX return-target control. It is generated server-side so a form
// rendered after a hostile query still posts a bounded target.
func wireReturnTargetForData(data map[string]any) string {
	return wireRedirectTarget(fmt.Sprint(data["category"]))
}

// wireValidationWithRedirect keeps native POST-redirect-GET validation on the
// submitted category while leaving managed forms in place for GoSX to project
// the values and field errors into the current page.
func wireValidationWithRedirect(ctx *action.Context, redirect string, err error) error {
	validation := actionui.ValidationFields(ctx, "wire", err, sightingFieldErrors)
	if action.WantsJSON(ctx.Request) {
		return validation
	}
	if result, ok := validation.(*action.ResultError); ok {
		result.Result.Redirect = redirect
	}
	return validation
}

// wireFilterMaps renders WireFilterOptions as plain, soft-navigable links
// (gosx#215 replaced the click-to-refetch JS buttons): each link's href
// carries the category in the query string, so choosing a filter is a
// normal same-origin navigation the page's own EnableNavigation() runtime
// already soft-swaps — no bespoke fetch/classList JS is needed for this
// either. active marks the filter matching the request's own category, so
// the freshly-rendered page always shows the correct pill highlighted.
//
// counts/total (F4, gap-audit J6) are the real per-category tallies across
// the current window: half the chips used to be a dead end that returned
// zero results with no warning. Every chip now carries its own count, and
// a chip with nothing behind it (has_items false) renders disabled with a
// reason instead of a link a manager could still click into an empty page.
func wireFilterMaps(category string, counts map[string]int, total int) []map[string]any {
	out := make([]map[string]any, 0, len(WireFilterOptions))
	for _, opt := range WireFilterOptions {
		count := total
		if opt.Slug != "" {
			count = counts[opt.Slug]
		}
		hasItems := count > 0
		href := "/wire"
		if opt.Slug != "" {
			href = "/wire?category=" + neturl.QueryEscape(opt.Slug)
		}
		reason := ""
		if !hasItems {
			reason = fmt.Sprintf("No %s signals right now", wireCategoryNoun(opt.Slug))
		}
		out = append(out, map[string]any{
			"slug":       opt.Slug,
			"base_label": opt.Label,
			"label":      fmt.Sprintf("%s · %d", opt.Label, count),
			"href":       href,
			"active":     opt.Slug == category,
			"has_items":  hasItems,
			"reason":     reason,
		})
	}
	return out
}

// wireEmptyStateView builds the panel that renders when a request's own
// category filter (or, if unconfigured, the whole wire) turns up nothing.
// Page()'s first render and FeedFragmentWithError (the /wire/fragment poll
// target) both call this, so an empty result reads identically either way
// — WireEmptyState's own doc comment already makes that guarantee for the
// general case; F4 extends it to a filtered-empty result, which used to
// read the same "your wire is quiet" copy for every category regardless of
// how many signals every OTHER chip actually held.
func wireEmptyStateView(windowItems []signalwire.Signal, wireStatus signalwire.Status, category string, now time.Time) WireEmptyView {
	view := WireEmptyView{
		WireConfigured: wireStatus.Configured,
		WireIssue:      wireStatus.ConfigurationIssue,
		Category:       category,
		ShowGeneric:    wireStatus.Configured && category == "",
		ShowFiltered:   wireStatus.Configured && category != "",
	}
	if !wireStatus.Configured || category == "" {
		return view
	}
	view.CategoryNoun = wireCategoryNoun(category)
	view.WindowLabel = wireWindowLabel(now, windowItems)
	filters := wireFilterMaps(category, wireCategoryCounts(windowItems), len(windowItems))
	if label, href, ok := wireNearestFilter(filters, category); ok {
		view.HasNearest = true
		view.NearestLabel = label
		view.NearestHref = href
	}
	return view
}

// wireFragmentURL is the data-gosx-region-url the wire feed polls
// (gosx#217): /wire/fragment, mirroring the current category filter so a
// periodic poll never drops back to the unfiltered list.
func wireFragmentURL(category string) string {
	category = wireCategory(category)
	if category == "" {
		return "/wire/fragment"
	}
	return "/wire/fragment?category=" + neturl.QueryEscape(category)
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			// The wire feed's data-gosx-region/-interval poll (gosx#217)
			// needs the declarative-regions client module, which ships in
			// the shared bootstrap runtime, not the lean navigation script
			// every page already loads. EnableBootstrap with zero islands,
			// engines, hubs, or controllers registered on this page
			// resolves to the small "lite" bootstrap bundle (~29 KB
			// gzipped), not the full island runtime.
			ctx.Runtime().EnableBootstrap()
			signals, err := signalwire.Default()
			if err != nil {
				return nil, err
			}
			stats, err := openstats.Default()
			if err != nil {
				return nil, err
			}
			request := ctx.Request
			if view, ok := ctx.ActionState("submit-sighting"); ok {
				request = wireRequestWithActionCategory(request, view)
			}
			data := wirePageData(request, signals, stats)
			data["wire_return_target_field"] = wireReturnTargetField
			data["wire_return_target"] = wireReturnTargetForData(data)
			applySubmissionState(ctx, data)
			// primary_action (larch's PageActionBar contract, item 5, wave
			// 7b): the sighting form (#wire-sighting-form, page.gsx) is the
			// one verb worth surfacing — /wire's whole reason for a
			// manager to scroll past the feed. Set only when a form is
			// actually on the page to submit (data.can_submit, computed
			// above by wirePageData): a signed-out visitor sees a sign-in
			// link instead of the form, and a bar action naming a
			// nonexistent form id would be a dead control.
			if canSubmit, _ := data["can_submit"].(bool); canSubmit {
				data["primary_action"] = map[string]any{
					"label": "Send a tip",
					"href":  "#community-input",
					"kind":  "submit",
					"form":  "wire-sighting-form",
					"tone":  "primary",
				}
			}
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Signal Wire")},
				Description: "League news, community chatter, and NFL intel in one feed.",
			}, nil
		},
		Actions: route.FileActions{
			"submit-sighting": func(ctx *action.Context) error {
				reporterID, reporterName, ok := sightingReporter(ctx.Request)
				if !ok {
					return action.Error(http.StatusUnauthorized, "Google sign-in is required to add a sighting")
				}
				signals, err := signalwire.Default()
				if err != nil {
					return action.Error(http.StatusServiceUnavailable, "The signal wire is unavailable")
				}
				signal, err := signals.SubmitSighting(signalwire.CommunitySubmission{
					ReporterID:   reporterID,
					ReporterName: reporterName,
					EvidenceType: ctx.FormData["evidence_type"],
					SourceName:   ctx.FormData["source_name"],
					SourceURL:    ctx.FormData["source_url"],
					Summary:      ctx.FormData["summary"],
				})
				if err != nil {
					return wireValidationWithRedirect(ctx, wireRedirectTarget(ctx.FormData["category"]), err)
				}
				confirmation := wireTipConfirmation(league.Default().Config().Name, signal.Text)
				actionui.RedirectBackWithScopedNotice(ctx, wireNoticeRoute, wireRedirectTarget(ctx.FormData["category"]), confirmation)
				return nil
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}

// wireModeLabels turns signalwire.Service's runtime mode constants into
// the SAME six state words the Manager Guide documents for every data-
// freshness surface (app/guide/page.gsx#data-states: LIVE, CACHED, STALE,
// DEGRADED, OFFLINE, UNAVAILABLE) — not a seventh, wire-only vocabulary
// (F30, gap-audit J6). The worst offender: ModeSourceError used to read
// "QUIET", which sounds like "no news right now" rather than "a source
// failed"; DEGRADED ("the latest refresh failed but last-good data
// remains") is the guide's own word for exactly that. The default case
// stays a safe, already-documented word, never the raw mode token, so an
// unmapped future mode still reads as English.
var wireModeLabels = map[string]string{
	signalwire.ModeDisabled:        "UNAVAILABLE",
	signalwire.ModeAwaitingSources: "UNAVAILABLE",
	// Ready/SyndicationReady are connected with fresh data on hand but not
	// actively streaming this instant — CACHED ("a fresh saved snapshot")
	// fits that better than LIVE, and keeps LIVE (and the pulsing live
	// lamp, wireLiveIndicator) reserved for the two modes that are
	// genuinely streaming right now, matching this label's behavior
	// before F30.
	signalwire.ModeReady:            "CACHED",
	signalwire.ModeSyndicationReady: "CACHED",
	signalwire.ModeSyndicating:      "LIVE",
	signalwire.ModeResolvingSources: "CACHED",
	signalwire.ModeConnecting:       "CACHED",
	signalwire.ModeStreaming:        "LIVE",
	signalwire.ModeReconnecting:     "STALE",
	signalwire.ModeSourceError:      "DEGRADED",
	signalwire.ModeStopped:          "UNAVAILABLE",
}

func wireModeLabel(mode string) string {
	if label, ok := wireModeLabels[mode]; ok {
		return label
	}
	return "UNAVAILABLE"
}

// wireTipConfirmationTextLimit caps wireTipConfirmation's echoed text at
// a length that still reads as one line in a flash banner. The full
// text is already visible in the feed itself once the redirect lands.
const wireTipConfirmationTextLimit = 120

// wireTipConfirmation is the sent-state message after a manager submits
// a tip (F37, gap-audit J6, handed over from the help/locker worker): a
// bare "Your tip is on the wire." gave no sign the submission was heard
// correctly. This names the recipient (the league every tip actually
// goes to) and repeats what was sent, truncated on a rune boundary
// rather than a byte one so a truncated multi-byte character never
// corrupts the confirmation.
func wireTipConfirmation(leagueName, text string) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > wireTipConfirmationTextLimit {
		text = strings.TrimSpace(string(runes[:wireTipConfirmationTextLimit])) + "…"
	}
	if leagueName == "" {
		return fmt.Sprintf("Your tip is on the wire: %q", text)
	}
	return fmt.Sprintf("Your tip is on the wire for %s: %q", leagueName, text)
}

// wireIntervalLabel names a duration in plain words ("2 minutes", "45
// seconds") for a sentence, not a bare stat tile. F13 (gap-audit J6): the
// source panel's own refresh cadence used to be a hard-coded "2 min" no
// matter what WIRE_FEED_INTERVAL was actually set to; this reads the
// real configured value (signalwire.Status.FeedInterval).
func wireIntervalLabel(d time.Duration) string {
	if d <= 0 {
		d = 2 * time.Minute
	}
	if d < time.Minute {
		n := int(d / time.Second)
		if n < 1 {
			n = 1
		}
		return fmt.Sprintf("%d %s", n, league.Plural(n, "second"))
	}
	n := int(d / time.Minute)
	if n < 1 {
		n = 1
	}
	return fmt.Sprintf("%d %s", n, league.Plural(n, "minute"))
}

func wireFeedStaleThreshold(status signalwire.Status) time.Duration {
	if status.FeedStaleAfter > 0 {
		return status.FeedStaleAfter
	}
	return signalwire.DeriveFeedStaleAfter(0)
}

// wireFeedHealthLabelAt names one source's own row state. "Failed" (F31,
// gap-audit J6) replaces the old bare "ERROR": page.gsx pairs it with the
// source's own failure reason and last-success time inline, rather than
// a single opaque word. "LIVE"/"STALE"/"UNAVAILABLE" match the Manager
// Guide's own six-word vocabulary (see wireModeLabels); "NEVER CHECKED"
// has no real doc equivalent (none of the six describe "has not run
// yet") and stays plain English rather than borrowing a word that would
// misstate what actually happened.
func wireFeedHealthLabelAt(feed signalwire.FeedStatus, staleAfter time.Duration, now time.Time) string {
	if feed.LastError != "" || feed.State == "error" {
		return "Failed"
	}
	if feed.LastChecked.IsZero() {
		return "NEVER CHECKED"
	}
	if feed.LastChecked.Before(now.Add(-staleAfter)) {
		return "STALE"
	}
	if feed.State != "ready" {
		return "UNAVAILABLE"
	}
	return "LIVE"
}

// wireFeedHealthLabel is deliberately derived from the timestamps and error
// retained by the internal service. A feed that has never completed a check
// must not look ready merely because its configured state says "waiting".
func wireFeedHealthLabel(feed signalwire.FeedStatus, now time.Time) string {
	return wireFeedHealthLabelAt(feed, signalwire.DeriveFeedStaleAfter(0), now)
}

func wireFeedHealthLabelForStatus(feed signalwire.FeedStatus, status signalwire.Status, now time.Time) string {
	return wireFeedHealthLabelAt(feed, wireFeedStaleThreshold(status), now)
}

// wireKeptLabel names what a source row's raw "accepted" count actually
// is (F31, gap-audit J6): "READY · 0 kept" read like a broken source with
// no explanation of what "kept" counted. "N stories kept after
// filtering" says plainly that this is a count of items that passed the
// wire's own relevance filter, not everything the source published.
func wireKeptLabel(accepted int64) string {
	n := int(accepted)
	// "story" pluralizes irregularly ("stories"), which league.Plural's
	// suffix-only rule does not handle, so this spells both forms out
	// rather than producing "storys".
	noun := "stories"
	if n == 1 {
		noun = "story"
	}
	return fmt.Sprintf("%d %s kept after filtering", n, noun)
}

func wireFeedCheckedLabel(feed signalwire.FeedStatus) string {
	if feed.LastChecked.IsZero() {
		return "NEVER CHECKED"
	}
	return displayTime(feed.LastChecked)
}

func wireFeedPublishedLabel(feed signalwire.FeedStatus) string {
	if feed.LastPublished.IsZero() {
		return "NEVER PUBLISHED"
	}
	return displayTime(feed.LastPublished)
}

func wireHasDegradedFeed(status signalwire.Status, now time.Time) bool {
	if len(status.Feeds) == 0 || status.Mode == signalwire.ModeDisabled || status.Mode == signalwire.ModeAwaitingSources {
		return false
	}
	for _, feed := range status.Feeds {
		if wireFeedHealthLabelForStatus(feed, status, now) != "LIVE" {
			return true
		}
	}
	return false
}

func wireHasPartialOutage(status signalwire.Status, now time.Time) bool {
	if wireHasDegradedFeed(status, now) {
		return true
	}
	if status.SourcesPartial || (status.SourceIssue != "" && status.Mode != signalwire.ModeSourceError) {
		return true
	}
	// A failed Bluesky source can coexist with healthy syndication feeds. The
	// service keeps source_error instead of overwriting it with syndicating, so
	// this branch makes that partial outage visible in the aggregate label.
	return status.BlueskyConfigured && len(status.Feeds) > 0 && status.Mode == signalwire.ModeSourceError
}

// wirePresentationLabel is the aggregate product label. The runtime mode is
// still the source of truth for a healthy wire, but a single failed, stale, or
// never-checked feed is visible even when a Bluesky stream remains healthy.
func wirePresentationLabel(status signalwire.Status, now time.Time) string {
	base := wireModeLabel(status.Mode)
	if base == "UNAVAILABLE" {
		return base
	}
	if wireHasPartialOutage(status, now) {
		return "DEGRADED"
	}
	return base
}

// wireHealthLabel is the feed-sync region's own status word (the small
// "sync-state" line beside the feed heading). It used to add two more
// synonyms on top of wirePresentationLabel's already-documented word
// ("HEALTHY" for a fine LIVE/READY wire, "PARTIAL" for a partial outage)
// — F30 (gap-audit J6) retires both: this region now states the exact
// same six-word vocabulary the masthead does, because a manager reading
// two different words 200px apart has no reason to believe they mean the
// same thing.
func wireHealthLabel(status signalwire.Status, now time.Time) string {
	base := wireModeLabel(status.Mode)
	if base == "UNAVAILABLE" {
		return base
	}
	if wireHasPartialOutage(status, now) {
		return "DEGRADED"
	}
	return base
}

// wireLiveIndicator is the only wire status allowed to render the glowing live
// lamp. Every non-live state remains visible in the adjacent text label without
// suggesting that the feed is currently streaming.
func wireLiveIndicator(status signalwire.Status, now time.Time) string {
	if wirePresentationLabel(status, now) == "LIVE" {
		return "LIVE"
	}
	return ""
}

// dataStateLabels turns the open-data dataset/feed state constants (shared
// by openstats.DatasetStatus.State and signalwire's per-feed State) into
// plain football labels. The default case is a safe neutral word, never
// the raw state token.
var dataStateLabels = map[string]string{
	"ready":            "READY",
	"waiting":          "WAITING",
	"disabled":         "OFF",
	"awaiting_release": "NOT OUT YET",
	"error":            "UNAVAILABLE",
}

func dataStateLabel(state string) string {
	if label, ok := dataStateLabels[state]; ok {
		return label
	}
	return "UNAVAILABLE"
}

// evidenceTypeLabels turns a feed's or signal's evidence_type token into a
// plain football label. The default case is a safe neutral word, never the
// raw token.
var evidenceTypeLabels = map[string]string{
	"news":           "NEWS",
	"community_feed": "COMMUNITY",
	"social":         "SOCIAL MEDIA",
}

func evidenceTypeLabel(evidenceType string) string {
	if label, ok := evidenceTypeLabels[evidenceType]; ok {
		return label
	}
	return "SOURCE"
}

func wirePageData(request *http.Request, signals *signalwire.Service, stats *openstats.Service) map[string]any {
	wireStatus := signals.Status()
	openStatus := stats.Status()
	now := time.Now().UTC()
	viewer := league.Default().Viewer(request)
	category := wireCategory(request.URL.Query().Get("category"))
	recent := signals.Recent(50, category)
	windowItems := signals.Recent(200, "")
	items := make([]WireSignalCard, 0, len(recent))
	for _, signal := range recent {
		items = append(items, wireSignalCard(signal, wireStatus, now))
	}
	sources := make([]map[string]any, 0, len(wireStatus.Sources))
	for _, source := range wireStatus.Sources {
		name := source.Handle
		if name == "" {
			name = shortDID(source.DID)
		}
		sources = append(sources, map[string]any{
			"name": name,
			"did":  source.DID,
		})
	}
	feeds := make([]map[string]any, 0, len(wireStatus.Feeds))
	readyFeeds := 0
	feedIgnored := int64(0)
	for _, feed := range wireStatus.Feeds {
		feedState := wireFeedHealthLabelForStatus(feed, wireStatus, now)
		if feedState == "LIVE" {
			readyFeeds++
		}
		feedIgnored += feed.Ignored
		checked := wireFeedCheckedLabel(feed)
		published := wireFeedPublishedLabel(feed)
		feeds = append(feeds, map[string]any{
			"name":           feed.Name,
			"url":            feed.URL,
			"evidence":       evidenceTypeLabel(feed.EvidenceType),
			"state":          feedState,
			"accepted":       feed.Accepted,
			"ignored":        feed.Ignored,
			"kept_label":     wireKeptLabel(feed.Accepted),
			"checked":        checked,
			"last_checked":   checked,
			"published":      published,
			"last_published": published,
			// last_success (F31, gap-audit J6): the failed-source line
			// ("Failed · <reason> · last success <time>") reuses the same
			// last-published instant, named for what it means to a reader
			// in that sentence rather than the neutral "published".
			"last_success":  published,
			"has_checked":   !feed.LastChecked.IsZero(),
			"has_published": !feed.LastPublished.IsZero(),
			"has_error":     feed.LastError != "",
			"last_error":    feed.LastError,
		})
	}
	lastID := ""
	if len(recent) > 0 {
		lastID = recent[0].ID
	}
	visibleFeeds, overflowFeeds := splitMaps(feeds, wireVisibleFeedCount)
	visibleSources, overflowSources := splitMaps(sources, wireVisibleSourceCount)
	return map[string]any{
		"viewer":                 viewer,
		"league":                 league.Default().LeagueIdentityForViewer(request),
		"signals":                items,
		"feed_list":              wireFeedListView(items, wireVisibleSignalCount),
		"feeds_visible":          visibleFeeds,
		"feeds_overflow":         overflowFeeds,
		"has_feeds_overflow":     len(overflowFeeds) > 0,
		"feeds_overflow_count":   len(overflowFeeds),
		"sources_visible":        visibleSources,
		"sources_overflow":       overflowSources,
		"has_sources_overflow":   len(overflowSources) > 0,
		"sources_overflow_count": len(overflowSources),
		"empty":                  len(items) == 0,
		"last_event_id":          lastID,
		"category":               category,
		"filters":                wireFilterMaps(category, wireCategoryCounts(windowItems), len(windowItems)),
		"fragment_url":           wireFragmentURL(category),
		"wire_mode":              wirePresentationLabel(wireStatus, now),
		"wire_health":            wireHealthLabel(wireStatus, now),
		"wire_indicator":         wireLiveIndicator(wireStatus, now),
		"wire_configured":        wireStatus.Configured,
		"wire_issue":             wireStatus.ConfigurationIssue,
		"wire_source_issue":      wireStatus.SourceIssue,
		"wire_error":             wireStatus.LastError,
		// wire_empty is WireEmptyState's spread source: a strict component
		// called from this legacy Page() body must receive one {...} spread,
		// never named attributes built from separate map keys (gosx's
		// legacy-caller rule), so wire_configured/wire_issue are bundled
		// here as the one struct the template spreads.
		"wire_empty":            wireEmptyStateView(windowItems, wireStatus, category, now),
		"source_count":          len(wireStatus.Sources) + len(wireStatus.Feeds),
		"bluesky_count":         len(wireStatus.Sources),
		"feed_count":            len(wireStatus.Feeds),
		"feed_ready":            readyFeeds,
		"feed_stale_after":      wireStatus.FeedStaleAfter,
		"feeds":                 feeds,
		"sources":               sources,
		"can_submit":            league.Default().DemoMode() || viewer["signed_in"] == true,
		"signal_count":          wireStatus.RelevantSignals,
		"ignored_count":         wireStatus.IgnoredPosts + feedIgnored,
		"deleted_count":         wireStatus.DeletedSignals,
		"schedule_state":        dataStateLabel(openStatus.Schedules.State),
		"schedule_rows":         openStatus.Schedules.Rows,
		"schedule_updated":      displayTime(openStatus.Schedules.LastUpdated),
		"player_state":          dataStateLabel(openStatus.PlayerStats.State),
		"player_rows":           openStatus.PlayerStats.Rows,
		"player_updated":        displayTime(openStatus.PlayerStats.LastUpdated),
		"injury_state":          dataStateLabel(openStatus.Injuries.State),
		"injury_rows":           openStatus.Injuries.Rows,
		"injury_updated":        displayTime(openStatus.Injuries.LastUpdated),
		"season":                openStatus.Season,
		"refresh_seconds":       20,
		"source_check_interval": wireIntervalLabel(wireStatus.FeedInterval),
	}
}

// FeedFragment renders the markup /wire/fragment answers with (main.go's
// GET /wire/fragment handler): the data-gosx-region primitive (gosx#217)
// replaces the wire feed's children with this response verbatim. It keeps
// this historical Node-returning API for callers that already use it; the
// server route uses FeedFragmentWithError so a failed sibling-program load
// becomes an HTTP error instead of an empty successful response.
func FeedFragment(request *http.Request, signals *signalwire.Service) gosx.Node {
	node, err := FeedFragmentWithError(request, signals)
	if err != nil {
		return gosx.Node{}
	}
	return node
}

// FeedFragmentWithError is the error-reporting form used by the production
// /wire/fragment handler. GoSX v0.53.6's relocation-safe route API resolves
// page.gsx next to this source file even in a -trimpath binary moved away from
// its build checkout. The program is loaded exactly once per request, then
// every row (or the empty state) is rendered through the typed components the
// initial page uses; no second HTML/node implementation can drift from them.
var loadWirePageProgram = sync.OnceValues(func() (*ir.Program, error) {
	return route.LoadFileProgramHere("page.gsx")
})

func FeedFragmentWithError(request *http.Request, signals *signalwire.Service) (gosx.Node, error) {
	program, err := loadWirePageProgram()
	if err != nil {
		return gosx.Node{}, fmt.Errorf("load wire page.gsx: %w", err)
	}
	category := wireCategory(request.URL.Query().Get("category"))
	wireStatus := signals.Status()
	now := time.Now().UTC()
	recent := signals.Recent(50, category)
	if len(recent) == 0 {
		return route.RenderProgramComponentNode(program, "WireEmptyState", route.ProgramRenderEnv{
			Props: wireEmptyStateView(signals.Recent(200, ""), wireStatus, category, now),
		})
	}
	items := make([]WireSignalCard, 0, len(recent))
	for _, signal := range recent {
		items = append(items, wireSignalCard(signal, wireStatus, now))
	}
	// The same visible-head/collapsed-tail split wireFeedListView gives
	// Page()'s own first render (item 5, wave 7b) — so a 20s /wire/fragment
	// poll can never silently uncollapse, or re-collapse past a different
	// count than, whatever a manager left open. RenderProgramComponentNode
	// only resolves "component"-keyword declarations by name (empirically:
	// pointing it at WireFeedList, a plain func, rendered zero cards with
	// no error — the reflection-driven Props binding that lookup uses does
	// not walk a func-style entry point the way it does SignalCard/
	// WireEmptyState), so the overflow <details> wrapper is hand-built
	// here from gosx's own node primitives around per-card
	// RenderProgramComponentNode("SignalCard", ...) calls, rather than by
	// invoking WireFeedList through that same lookup.
	visible, overflow := splitSignalCards(items, wireVisibleSignalCount)
	visibleNodes, err := renderSignalCardNodes(program, visible)
	if err != nil {
		return gosx.Node{}, err
	}
	if len(overflow) == 0 {
		return gosx.Fragment(visibleNodes...), nil
	}
	overflowNodes, err := renderSignalCardNodes(program, overflow)
	if err != nil {
		return gosx.Node{}, err
	}
	detailsArgs := []any{
		gosx.Attrs(gosx.Attr("class", "wire-more")),
		gosx.El("summary", gosx.Attrs(gosx.Attr("class", "wire-more__summary")), gosx.Text(fmt.Sprintf("Show %d more", len(overflow)))),
	}
	for _, node := range overflowNodes {
		detailsArgs = append(detailsArgs, node)
	}
	details := gosx.El("details", detailsArgs...)
	return gosx.Fragment(append(visibleNodes, details)...), nil
}

// renderSignalCardNodes renders each item through the same typed SignalCard
// component (page.gsx) the initial page uses, so a card's markup can never
// drift between the first render and a later /wire/fragment poll.
func renderSignalCardNodes(program *ir.Program, items []WireSignalCard) ([]gosx.Node, error) {
	nodes := make([]gosx.Node, 0, len(items))
	for _, card := range items {
		node, err := route.RenderProgramComponentNode(program, "SignalCard", route.ProgramRenderEnv{
			Props: card,
		})
		if err != nil {
			return nil, fmt.Errorf("render wire SignalCard %q: %w", card.ID, err)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// PulseData is the small polled JSON object /api/wire/pulse answers with
// (main.go's wirePulseHandler): the data-gosx-live-bind text region on the
// wire page's masthead and status line (gosx#217) reads these three flat
// keys — "mode", "count", "status" — replacing the old bespoke
// syncWire()'s setText calls for the same three elements.
func PulseData(signals *signalwire.Service) map[string]any {
	wireStatus := signals.Status()
	now := time.Now().UTC()
	count := wireStatus.RelevantSignals
	health := wireHealthLabel(wireStatus, now)
	status := fmt.Sprintf("%d relevant signal%s · %s · %s", count, pluralSuffix(count), health, displayTime(now))
	if issue := strings.TrimSpace(wireStatus.SourceIssue); issue != "" {
		status += " · " + issue
	}
	return map[string]any{
		"mode":         wirePresentationLabel(wireStatus, now),
		"count":        count,
		"status":       status,
		"health":       health,
		"indicator":    wireLiveIndicator(wireStatus, now),
		"source_issue": wireStatus.SourceIssue,
	}
}

func pluralSuffix(count int64) string {
	if count == 1 {
		return ""
	}
	return "s"
}

// WireSignalCard is one wire feed item as SignalCard (page.gsx, a strict
// component) reads it: a real struct, not a map, because a legacy Page()
// body spreading a slice entry into a strict component needs each entry
// to carry its own proven struct type (gosx's field-coverage boundary).
type WireSignalCard struct {
	ID          string
	Category    string
	Label       string
	HasLabel    bool
	Text        string
	Source      string
	ReportedBy  string
	HasReporter bool
	Evidence    string
	Trust       string
	Time        string
	URL         string
	HasURL      bool
	Rule        string
	// Confidence is kept on the struct (classification.Confidence × the
	// source's trust weight — see internal/wire's classifier and trust
	// policy) for callers that still need the raw figure, but page.gsx no
	// longer renders it next to Trust (F14, gap-audit J6): it is a
	// blended, internal-only score with no single plain-language name
	// ("relevance to your roster" would be false — the wire has no
	// roster awareness at all), and every card already carries the one
	// word that IS meaningful, Trust's own tier ("PUBLISHER",
	// "COMMUNITY", ...).
	Confidence         string
	Corroborations     int
	HasCorroboration   bool
	CorroborationLabel string
	Retained           bool
}

// WireEmptyView is WireEmptyState's (page.gsx, a strict component) spread
// source: whether the wire is configured and, when not, why — plus, for a
// filtered-empty result (F4, gap-audit J6), the active category's plain
// noun, how far back the current window reaches, and the nearest chip
// that still has something on it.
type WireEmptyView struct {
	WireConfigured bool
	WireIssue      string
	Category       string
	CategoryNoun   string
	WindowLabel    string
	HasNearest     bool
	NearestLabel   string
	NearestHref    string
	// ShowGeneric/ShowFiltered: see WireEmptyStateProps' doc comment
	// (page.gsx) for why these arrive precomputed rather than as a
	// compound <If> expression.
	ShowGeneric  bool
	ShowFiltered bool
}

func signalMap(signal signalwire.Signal) WireSignalCard {
	source := signal.SourceName
	if source == "" {
		source = signal.SourceHandle
	}
	if source == "" {
		source = shortDID(signal.SourceDID)
	}
	if source == "" {
		source = "League source"
	}
	corroborationLabel := "1 SOURCE"
	if signal.Corroborations > 1 {
		corroborationLabel = fmt.Sprintf("%d SOURCES", signal.Corroborations)
	}
	return WireSignalCard{
		ID:                 signal.ID,
		Category:           signal.Category,
		Label:              signal.Label,
		HasLabel:           signal.Label != "",
		Text:               signal.Text,
		Source:             source,
		ReportedBy:         signal.ReportedBy,
		HasReporter:        signal.ReportedBy != "",
		Evidence:           evidenceTypeLabel(signal.EvidenceType),
		Trust:              signal.TrustTier,
		Time:               displayTime(signal.OccurredAt),
		URL:                signal.SourceURL,
		HasURL:             signal.SourceURL != "",
		Rule:               signal.Rule,
		Confidence:         fmt.Sprintf("%.0f", signal.Confidence*100),
		Corroborations:     signal.Corroborations,
		HasCorroboration:   signal.Corroborations > 1,
		CorroborationLabel: corroborationLabel,
	}
}

func wireSignalCard(signal signalwire.Signal, status signalwire.Status, now time.Time) WireSignalCard {
	card := signalMap(signal)
	card.Retained = signalRetained(signal, status, now)
	return card
}

func signalRetained(signal signalwire.Signal, status signalwire.Status, now time.Time) bool {
	switch signal.Source {
	case signalwire.SourceFeed:
		for _, feed := range status.Feeds {
			if feed.Name == signal.SourceName {
				return wireFeedHealthLabelForStatus(feed, status, now) != "LIVE"
			}
		}
	case signalwire.SourceBluesky:
		if !status.BlueskyConfigured {
			return false
		}
		return status.Mode != signalwire.ModeStreaming && status.Mode != signalwire.ModeSyndicating
	}
	return false
}

// wireNoticeRoute is the page /wire's own confirmations are scoped to
// (F15, gap-audit J6): the sighting form's confirmation used to read the
// same untagged session flash every other page's own action reads, so a
// manager who submitted a tip and opened /locker before following the
// redirect saw the Wire's confirmation banner on the Locker Room page
// instead. See internal/actionui.RedirectBackWithScopedNotice.
const wireNoticeRoute = "/wire"

func applySubmissionState(ctx *route.RouteContext, data map[string]any) {
	data["has_notice"] = false
	data["notice"] = ""
	if notice, ok := actionui.ScopedNotice(ctx.Request, wireNoticeRoute); ok {
		data["has_notice"] = true
		data["notice"] = notice
	}
	data["has_submit_error"] = false
	data["submit_error"] = ""
	data["submit_evidence_type"] = "community"
	data["submit_source_name"] = ""
	data["submit_source_url"] = ""
	data["submit_summary"] = ""
	for _, name := range []string{"evidence_type", "source_name", "source_url", "summary"} {
		data["has_"+name+"_error"] = false
		data[name+"_error"] = ""
	}
	if view, ok := ctx.ActionState("submit-sighting"); ok {
		data["has_submit_error"] = !view.OK()
		data["submit_error"] = view.Message()
		for _, name := range []string{"evidence_type", "source_name", "source_url", "summary"} {
			if value := view.Value(name); value != "" {
				data["submit_"+name] = value
			}
			if message := view.Error(name); message != "" {
				data["has_"+name+"_error"] = true
				data[name+"_error"] = message
			}
		}
	}
	evidence, _ := data["submit_evidence_type"].(string)
	data["evidence_community"] = evidence == "community"
	data["evidence_news"] = evidence == "submitted_news"
	data["evidence_market"] = evidence == "market"
}

func sightingReporter(request *http.Request) (string, string, bool) {
	if user, ok := auth.Current(request); ok {
		user = league.Default().CanonicalUser(user)
		id := strings.TrimSpace(user.Email)
		if id == "" {
			id = strings.TrimSpace(user.ID)
		}
		name := strings.TrimSpace(user.Name)
		if name == "" && user.Email != "" {
			name = strings.Split(user.Email, "@")[0]
		}
		return id, name, id != ""
	}
	if league.Default().DemoMode() {
		return "demo-commissioner", "Demo commissioner", true
	}
	return "", "", false
}

func sightingFieldErrors(message string) map[string]string {
	lower := strings.ToLower(message)
	field := ""
	switch {
	case strings.Contains(lower, "summary"):
		field = "summary"
	case strings.Contains(lower, "source name"), strings.Contains(lower, "where you saw"):
		field = "source_name"
	case strings.Contains(lower, "source link"):
		field = "source_url"
	case strings.Contains(lower, "sighting type"):
		field = "evidence_type"
	}
	if field == "" {
		return nil
	}
	return map[string]string{field: message}
}

// displayTime renders one wire timestamp in the league's canonical zone
// with a relative label, per the contract's time rule (exact league-local
// time, timezone, and a useful relative value). It previously hard-coded
// America/Los_Angeles — three hours behind the league — and carried no
// relative text; then, after that fix, it kept its own uppercase,
// comma-free shape ("SEP 03 · 8:43 PM EDT") instead of the one format
// every other page's stored-instant display already converges on (F20,
// gap-audit J6: /locker read "Sep 4, 5:31 AM EDT", /activity read "Sep
// 4, 5:28 AM EDT" — the wire was the one page with a shape all its own).
func displayTime(value time.Time) string {
	if value.IsZero() {
		return "WAITING"
	}
	return league.Default().LeagueTimeStamp(value)
}

// formatWireTime is displayTime's pure core: the identical "Jan 2, 3:04
// PM MST · N minutes ago" shape LeagueTimeStamp produces, built from the
// same two already-exported pieces (a plain time.Format plus
// league.RelativeTime) so this stays testable with a fixed clock and
// location instead of the league singleton's own wall-clock-anchored
// service.
func formatWireTime(value, now time.Time, location *time.Location) string {
	if value.IsZero() {
		return "WAITING"
	}
	return value.In(location).Format("Jan 2, 3:04 PM MST") + " · " + league.RelativeTime(now, value)
}

func shortDID(did string) string {
	if len(did) <= 22 {
		return did
	}
	return did[:18] + "…"
}
