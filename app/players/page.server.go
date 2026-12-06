package players

import (
	"fmt"
	"gridiron-2000/internal/actionui"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	matchupspage "gridiron-2000/app/matchups"
	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/action"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
	"m31labs.dev/gosx/session"
)

// redirectTarget rebuilds "/players" with the acting row's whole view
// preserved -- position, search, availability, pool order, and page -- so a
// player-add/player-drop POST redirect lands back where the manager acted
// instead of resetting it. avail and sort join pos/q/page here because
// either one reverting silently reshuffles the list under a manager who
// just signed somebody off it.
func redirectTarget(pos, query, avail, sort, page string) string {
	values := url.Values{}
	if pos != "" {
		values.Set("pos", pos)
	}
	if query != "" {
		values.Set("q", query)
	}
	if avail != "" {
		values.Set("avail", avail)
	}
	// Only the non-default order needs saying; see league.playersSortParam.
	if strings.EqualFold(strings.TrimSpace(sort), "rank") {
		values.Set("sort", "rank")
	}
	if parsed, err := strconv.Atoi(page); err == nil && parsed > 1 {
		values.Set("page", strconv.Itoa(parsed))
	}
	if len(values) == 0 {
		return "/players"
	}
	return "/players?" + values.Encode()
}

func waiverRedirectTarget(pos, query, avail, sort, page string) string {
	return redirectTarget(pos, query, avail, sort, page) + "#waivers"
}

// playersFormView reads the acting form's own view fields in one place, so
// every action below rebuilds the same target from the same five inputs.
func playersFormView(ctx *action.Context) (pos, query, avail, sort, page string) {
	return ctx.FormData["pos"], ctx.FormData["q"], ctx.FormData["avail"], ctx.FormData["sort"], ctx.FormData["page"]
}

// playersMutationSuccess always redirects, for both native and GoSX-managed
// callers. GoSX's managed-form runtime (client/runtime/host/navigation.ts,
// submitManagedActionForm) re-renders the current document only when a JSON
// action result carries a non-empty "redirect" field; the previous plain
// ctx.Success reply, carrying only a "refresh" data value, never triggered
// that re-render, so a signed free agent, a dropped roster spot, or a filed
// claim left the pool and waiver rows on their pre-mutation state until a
// manual reload. Routing every mutation through one 303-with-redirect shape
// matches the already-working team-rename and notification-set actions.
func playersMutationSuccess(ctx *action.Context, target, message string) error {
	actionui.RedirectWithNotice(ctx, target, message)
	return nil
}

func playersFragmentURL(request *http.Request, kind string) string {
	values := url.Values{}
	if request != nil && request.URL != nil {
		query := request.URL.Query()
		if pos := query.Get("pos"); pos != "" {
			values.Set("pos", pos)
		}
		if search := query.Get("q"); search != "" {
			values.Set("q", search)
		}
		if page := query.Get("page"); page != "" {
			if parsed, err := strconv.Atoi(page); err == nil && parsed > 1 {
				values.Set("page", strconv.Itoa(parsed))
			}
		}
		// avail (J1 F23, 2026-09-07 UX pass): this fragment's own region
		// (data-gosx-region-url, page.gsx) refetches PlayersData with a
		// FRESH request built from this URL alone — a request that
		// carries no "avail" here silently re-resolved the server's own
		// smart default (free agents once the draft is complete),
		// overwriting an explicit "?avail=all" moments after first
		// paint. Carried through exactly like pos/q/page above.
		if avail := query.Get("avail"); avail != "" {
			values.Set("avail", avail)
		}
		// sort rides along for the identical reason avail does: the region
		// refetches PlayersData from this URL alone, and a URL with no
		// "sort" re-resolves the server default (last week's points),
		// silently undoing an explicit "?sort=rank" seconds after paint.
		if sort := query.Get("sort"); sort != "" {
			values.Set("sort", sort)
		}
	}
	target := "/players/fragment/" + kind
	if encoded := values.Encode(); encoded != "" {
		return target + "?" + encoded
	}
	return target
}

// playersNoticeSummary (item 4, wave-7 re-audit — yew) counts how many of
// the masthead's own conditional notices actually render, and names the
// highest-priority one true. Errors take precedence over success notices so
// they cannot be hidden in the mobile disclosure. Neither number nor name is used for anything
// but display: page.gsx still owns every condition and every notice's own
// markup, unchanged; this only lets it decide, per notice, whether that
// notice belongs in the always-visible first slot or the phone-only
// <details> "N notices" disclosure behind it (both copies of each
// condition already exist in page.gsx — a notice's own rich, varied
// markup, from a plain string to nested action links, cannot be
// generically driven off one shared <Each> the way page.gsx's simpler
// wire-source overflow list is, so each of the two slots is authored
// once, both slots sharing this same struct's own boolean).
func playersNoticeSummary(data map[string]any) (count int, firstKind string) {
	viewer, _ := data["viewer"].(map[string]any)
	viewerDemo, _ := viewer["demo"].(bool)
	poolStatus, _ := data["pool_status"].(map[string]any)
	poolStatusHasNotice, _ := poolStatus["has_notice"].(bool)
	poolUnavailable, _ := data["pool_unavailable"].(bool)
	canEdit, _ := data["can_edit"].(bool)
	freeAgencyOpen, _ := data["free_agency_open"].(bool)
	hasMatchupSource, _ := data["has_matchup_source"].(bool)
	hasNotice, _ := data["has_notice"].(bool)
	hasPlayersError, _ := data["has_players_error"].(bool)

	// A rejected move must remain visible even alongside a success notice.
	conditions := []struct {
		kind string
		on   bool
	}{
		{"error", hasPlayersError},
		{"flash", hasNotice},
		{"demo", viewerDemo},
		{"public_entry", !poolUnavailable && !canEdit},
		{"fa_closed", !poolUnavailable && !freeAgencyOpen},
		{"pool_status", poolStatusHasNotice},
		{"matchup", hasMatchupSource},
	}
	for _, condition := range conditions {
		if !condition.on {
			continue
		}
		count++
		if firstKind == "" {
			firstKind = condition.kind
		}
	}
	return count, firstKind
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			ctx.Runtime().EnableBootstrap()
			ctx.Runtime().BindHub(matchupspage.ScoresLiveHubName, matchupspage.RosterLiveBindingPath(league.Default().RosterCommitVersion()), nil)
			data := league.Default().PlayersData(ctx.Request)
			// No primary_action (larch's PageActionBar contract, item 2, wave
			// 7b): the sticky search-and-filter rail (.pool-filter-rail,
			// page.gsx) already puts "Search players" one tap away from
			// anywhere in the list, at every scroll position — a bar action
			// pointing at the same #pool-search target would be a second,
			// redundant control for the identical verb.
			data["pool_fragment_url"] = playersFragmentURL(ctx.Request, "pool")
			data["pool_fragment_interval"] = playersRegionInterval
			data["waiver_fragment_url"] = playersFragmentURL(ctx.Request, "waivers")
			data["waiver_fragment_interval"] = playersRegionInterval
			data["has_notice"] = false
			data["notice"] = ""
			if store := session.Current(ctx.Request); store != nil {
				if flashes := store.Flashes("notice"); len(flashes) > 0 {
					data["has_notice"] = true
					data["notice"] = fmt.Sprint(flashes[0])
				}
			}
			data["has_players_error"] = false
			data["players_error"] = ""
			for _, name := range []string{"player-add", "player-drop", "claim-file", "watch-toggle"} {
				if view, ok := ctx.ActionState(name); ok {
					if message := view.Error("player_id"); message != "" {
						data["has_players_error"] = true
						data["players_error"] = message
					}
				}
			}
			for _, name := range []string{"claim-cancel", "claim-move"} {
				view, ok := ctx.ActionState(name)
				if !ok {
					continue
				}
				if message := view.Error("claim_id"); message != "" {
					data["has_players_error"] = true
					data["players_error"] = message
				}
			}
			noticeCount, noticeFirstKind := playersNoticeSummary(data)
			data["notice_count"] = noticeCount
			data["notice_first_kind"] = noticeFirstKind
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Player Pool")},
				Description: "Browse the league's player pool and manage free-agent moves.",
			}, nil
		},
		Actions: route.FileActions{
			// player-add applies the roster-ops spec section 5.3
			// player-add action: an instant free-agent signing, with an
			// optional drop_id when the roster is full.
			// watch-toggle stars or unstars one pool player on the signed-in
			// member's private watchlist (ToggleWatch, internal/league/
			// watchlist.go); no seat is required.
			"watch-toggle": func(ctx *action.Context) error {
				message, err := league.Default().ToggleWatch(ctx.Request, ctx.FormData["player_id"], ctx.FormData["watched"] == "1")
				if err != nil {
					return actionui.Validation(ctx, "players", "player_id", err)
				}
				return playersMutationSuccess(ctx, redirectTarget(playersFormView(ctx)), message)
			},
			"player-add": func(ctx *action.Context) error {
				message, err := league.Default().AddPlayer(ctx.Request, ctx.FormData["team_id"], ctx.FormData["player_id"], ctx.FormData["drop_id"], ctx.FormData["confirmation"])
				if err != nil {
					return actionui.Validation(ctx, "players", "player_id", err)
				}
				return playersMutationSuccess(ctx, redirectTarget(playersFormView(ctx)), message)
			},
			// player-drop applies the section 5.3 player-drop action.
			"player-drop": func(ctx *action.Context) error {
				message, err := league.Default().DropPlayer(ctx.Request, ctx.FormData["team_id"], ctx.FormData["player_id"], ctx.FormData["confirmation"])
				if err != nil {
					return actionui.Validation(ctx, "players", "player_id", err)
				}
				return playersMutationSuccess(ctx, redirectTarget(playersFormView(ctx)), message)
			},
			// claim-file applies the section 5.3 claim-filing action. bid
			// is only meaningful in faab mode; an empty field parses to 0,
			// which FileClaim rejects outside faab mode (W11) if a stray
			// non-zero value ever arrives instead.
			"claim-file": func(ctx *action.Context) error {
				bid, _ := strconv.Atoi(ctx.FormData["bid"])
				message, err := league.Default().FileClaim(ctx.Request, ctx.FormData["team_id"], ctx.FormData["player_id"], ctx.FormData["drop_id"], bid)
				if err != nil {
					return actionui.Validation(ctx, "players", "player_id", err)
				}
				return playersMutationSuccess(ctx, waiverRedirectTarget(playersFormView(ctx)), message)
			},
			// claim-cancel withdraws one of the acting team's own open
			// claims (section 5.3).
			"claim-cancel": func(ctx *action.Context) error {
				message, err := league.Default().CancelClaim(ctx.Request, ctx.FormData["team_id"], ctx.FormData["claim_id"])
				if err != nil {
					return actionui.Validation(ctx, "players", "claim_id", err)
				}
				return playersMutationSuccess(ctx, waiverRedirectTarget(playersFormView(ctx)), message)
			},
			// claim-move changes only the authenticated team's private filing
			// order; it never changes the public league waiver position.
			"claim-move": func(ctx *action.Context) error {
				message, err := league.Default().MoveClaim(ctx.Request, ctx.FormData["team_id"], ctx.FormData["claim_id"], ctx.FormData["direction"])
				if err != nil {
					return actionui.Validation(ctx, "players", "claim_id", err)
				}
				return playersMutationSuccess(ctx, waiverRedirectTarget(playersFormView(ctx)), message)
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}
