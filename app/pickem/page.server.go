package pickem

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

// A live Pick'em sheet needs a fast cadence while any displayed game can
// change lock/result truth. Once every displayed game is final, the region
// deliberately slows to reduce needless polling while retaining a manual
// recovery path and ETag protection.
const (
	pickemRegionFastInterval  = "4s"
	pickemRegionFinalInterval = "30s"
)

// pickemGameRowView is one pick'em game row as PickemRow (page.gsx, a
// strict component) reads it: the game itself plus the per-request fields
// (the pickem-set action path, the CSRF token) the template used to read
// from actionPath/csrf.token directly. Game nests league.PickemGameRow
// structurally (gosx#230): a spread's nested struct-typed field is proved
// by the fields the callee reads, not by its declared type's name, so
// this needs only to share shape with page.gsx's own PickemGameRow
// declaration.
type pickemGameRowView struct {
	Game   league.PickemGameRow
	Action string
	CSRF   string
	// LeaguePicks is lifted out of Game to PickemRow's own top-level
	// props. A strict component iterates a typed struct slice that its
	// props name directly (app/team/page.gsx's own Breakdown precedent);
	// reaching one through a nested struct field is not the same proved
	// shape, so the ledger travels beside Game rather than inside it.
	LeaguePicks    []league.PickemGamePickView
	HasLeaguePicks bool
	LeaguePickLead string
	ShowSpreadLock bool
	CanPick        bool
}

// pickemGameRowViews bakes the one request-scoped state every row needs
// (the pickem-set action path, the CSRF token) into each game.
func pickemGameRowViews(games []league.PickemGameRow, actionPath, csrfToken, sharedLock string, canPick bool) []pickemGameRowView {
	out := make([]pickemGameRowView, 0, len(games))
	for _, game := range games {
		out = append(out, pickemGameRowView{
			Game:           game,
			Action:         actionPath,
			CSRF:           csrfToken,
			LeaguePicks:    game.LeaguePicks,
			HasLeaguePicks: game.HasLeaguePicks,
			LeaguePickLead: pickemLedgerLead(game),
			ShowSpreadLock: game.SpreadLock != "" && game.SpreadLock != sharedLock,
			CanPick:        canPick,
		})
	}
	return out
}

// Summarize only a lock actually shared by multiple rows. Persisted market
// locks can differ for early games, and a missing timestamp is not evidence
// that a game shares the common freeze.
func pickemSharedFreeze(games []league.PickemGameRow) (string, string) {
	counts := make(map[string]int)
	shared, count := "", 0
	for _, game := range games {
		if game.SpreadLock == "" || game.MarketUnavailable || game.SpreadState == "WAITING FOR LINE" {
			continue
		}
		counts[game.SpreadLock]++
		if counts[game.SpreadLock] > count {
			shared, count = game.SpreadLock, counts[game.SpreadLock]
		}
	}
	if count < 2 {
		return "", ""
	}
	label := "SOME LINES "
	if count == len(games) {
		label = "LINES "
	} else if count > len(games)/2 {
		label = "MOST LINES "
	}
	if strings.HasPrefix(shared, "FREEZES ") {
		return shared, label + "FREEZE · " + strings.TrimPrefix(shared, "FREEZES ")
	}
	if strings.HasPrefix(shared, "FROZEN ") {
		return shared, label + "FROZEN · " + strings.TrimPrefix(shared, "FROZEN ")
	}
	return shared, label + shared
}

// pickemLedgerLead is the one-line heading above a locked row's league
// ledger. It names what the list is for -- the permanent record of who
// called this game -- and, once the game is final, how the league did on
// it, so a settled sheet reads at a glance without counting glyphs.
func pickemLedgerLead(game league.PickemGameRow) string {
	if len(game.LeaguePicks) == 0 {
		return ""
	}
	hits, misses := 0, 0
	for _, entry := range game.LeaguePicks {
		if entry.Correct {
			hits++
		} else if entry.Wrong {
			misses++
		}
	}
	if hits+misses == 0 {
		return fmt.Sprintf("LEAGUE CALLS · %d IN", len(game.LeaguePicks))
	}
	return fmt.Sprintf("LEAGUE CALLS · %d HIT · %d MISSED", hits, misses)
}

// pickemWeekValue accepts only a positive, canonical week number from a
// form/query value. The action uses this to rebuild a same-origin return
// target; arbitrary strings never reach a Location header.
func pickemWeekValue(raw string) (int, bool) {
	week, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || week < 1 {
		return 0, false
	}
	return week, true
}

func pickemRedirectTarget(rawWeek string) string {
	if week, ok := pickemWeekValue(rawWeek); ok {
		return "/pickem?week=" + strconv.Itoa(week)
	}
	return "/pickem"
}

func pickemActionPath(base string, week int) string {
	if week < 1 {
		return base
	}
	return base + "?week=" + strconv.Itoa(week)
}

func pickemFragmentURL(request *http.Request) string {
	if request == nil || request.URL == nil {
		return "/pickem/fragment"
	}
	if rawWeek := strings.TrimSpace(request.URL.Query().Get("week")); rawWeek != "" {
		if week, ok := pickemWeekValue(rawWeek); ok {
			values := url.Values{}
			values.Set("week", strconv.Itoa(week))
			return "/pickem/fragment?" + values.Encode()
		}
	}
	return "/pickem/fragment"
}

func pickemFragmentInterval(data map[string]any) string {
	games, ok := data["games"].([]league.PickemGameRow)
	if !ok || len(games) == 0 {
		return pickemRegionFinalInterval
	}
	for _, game := range games {
		if !game.Final {
			return pickemRegionFastInterval
		}
	}
	return pickemRegionFinalInterval
}

// preparePickemData is shared by the full page and the read-only HTML
// fragment. It only adapts typed game rows for the strict GSX component; the
// fragment's loader supplies PickemDataReadOnly so polling cannot reconcile
// markets, backfill entries, provision membership, or otherwise mutate state.
func preparePickemData(data map[string]any, request *http.Request, actionPath string) map[string]any {
	return preparePickemDataWithCSRF(data, request, actionPath, session.Token(request))
}

func preparePickemDataWithCSRF(data map[string]any, request *http.Request, actionPath, csrfToken string) map[string]any {
	data["pickem_fragment_interval"] = pickemFragmentInterval(data)
	data["freeze_summary"] = ""
	data["has_freeze_summary"] = false
	if games, ok := data["games"].([]league.PickemGameRow); ok {
		sharedLock, freezeSummary := pickemSharedFreeze(games)
		data["freeze_summary"] = freezeSummary
		data["has_freeze_summary"] = freezeSummary != ""
		if actionPath == "" {
			actionPath = "/pickem/__actions/pickem-set"
		}
		if week, ok := data["week"].(int); ok {
			actionPath = pickemActionPath(actionPath, week)
		}
		canPick, _ := data["can_pick"].(bool)
		data["games"] = pickemGameRowViews(games, actionPath, csrfToken, sharedLock, canPick)
	}
	data["pickem_fragment_url"] = pickemFragmentURL(request)
	data["pickem_refresh_url"] = pickemRedirectTarget(fmt.Sprint(data["week"]))
	data["has_notice"] = false
	data["notice"] = ""
	data["has_pickem_error"] = false
	data["pickem_error"] = ""
	return data
}

// pickemValidation keeps native POST-redirect-GET validation on the week the
// member submitted from. Managed forms stay in place so GoSX can project the
// validation result into the current page without losing its selected week.
func pickemValidation(ctx *action.Context, rawWeek string, err error) error {
	return pickemValidationWithRedirect(ctx, pickemRedirectTarget(rawWeek), err)
}

func pickemValidationWithRedirect(ctx *action.Context, redirect string, err error) error {
	validation := actionui.Validation(ctx, "pickem", "pickem", err)
	if action.WantsJSON(ctx.Request) {
		return validation
	}
	if result, ok := validation.(*action.ResultError); ok {
		result.Result.Redirect = redirect
	}
	return validation
}

// pickemSetAction keeps the route's mutation boundary injectable for tests:
// PickemSet owns market validation and persistence, while this adapter owns
// only the action's validation projection and selected-week redirect.
func pickemSetAction(ctx *action.Context, set func(*http.Request, string, string) (league.GameInfo, error)) error {
	_, err := set(ctx.Request, ctx.FormData["game_id"], ctx.FormData["team"])
	if err != nil {
		redirect := league.Default().PickemRedirectTarget(ctx.FormData["week"])
		return pickemValidationWithRedirect(ctx, redirect, err)
	}
	// The redirect fires for both native and GoSX-managed callers. GoSX's
	// managed-form runtime (client/runtime/host/navigation.ts,
	// submitManagedActionForm) re-renders the current document only when a
	// JSON action result carries a non-empty "redirect" field; the previous
	// plain ctx.Success reply, carrying only a "refresh" data value, never
	// triggered that re-render, so a selected pick kept aria-pressed=false
	// and "YOUR PICKS THIS WEEK 0" until a manual reload. This matches the
	// already-working team-rename and notification-set actions.
	//
	// J3 F8: the target now names the picked game's own row
	// (PickemRedirectTargetForGame), and a managed request keeps that
	// fragment (RedirectWithNoticeToRow) instead of stripping it — a
	// manager making fourteen picks lands back on the game just answered,
	// not the top of the page, whether or not JavaScript is available.
	message := ctx.FormData["team"] + " picked."
	target := league.Default().PickemRedirectTargetForGame(ctx.FormData["week"], ctx.FormData["game_id"])
	actionui.RedirectWithNoticeToRow(ctx, target, message)
	return nil
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			ctx.Runtime().EnableBootstrap()
			ctx.Runtime().BindHub(matchupspage.ScoresLiveHubName, matchupspage.ScoresLiveBindingPath(), nil)
			data := preparePickemData(league.Default().PickemData(ctx.Request), ctx.Request, ctx.ActionPath("pickem-set"))
			if store := session.Current(ctx.Request); store != nil {
				if flashes := store.Flashes("notice"); len(flashes) > 0 {
					data["has_notice"] = true
					data["notice"] = fmt.Sprint(flashes[0])
				}
			}
			for _, name := range []string{"pickem-set"} {
				if view, ok := ctx.ActionState(name); ok {
					if message := view.Error("pickem"); message != "" {
						data["has_pickem_error"] = true
						data["pickem_error"] = message
					}
				}
			}
			// primary_action (larch's PageActionBar contract, item 9, wave
			// 7b): each game picks itself with its own small managed form
			// (PickemRow, page.gsx) -- there is no single "submit picks"
			// form the whole page shares, so this links to the slate
			// section (#pickem-slate) instead of naming a form id. Set
			// only when the viewer can actually pick (data.can_pick,
			// PickemData/pickem.go): a signed-out visitor sees a
			// sign-in prompt in that same section, not a pick control,
			// so a bar action would send them somewhere with nothing to
			// do.
			//
			// has_open_games (PickemData) gates it a second way: a
			// settled week's sheet is a record, not a form, so it must
			// not offer an action whose target holds nothing but
			// disabled controls.
			canPick, _ := data["can_pick"].(bool)
			hasOpenGames, _ := data["has_open_games"].(bool)
			if canPick && hasOpenGames {
				data["primary_action"] = map[string]any{
					"label": "Make your picks",
					"href":  "#pickem-slate",
					"kind":  "link",
					"tone":  "primary",
				}
			}
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Pick 'Em")},
				Description: "Weekly against-the-spread picks with Thursday line freezes and per-game kickoff locks.",
			}, nil
		},
		Actions: route.FileActions{
			"pickem-set": func(ctx *action.Context) error {
				return pickemSetAction(ctx, league.Default().PickemSet)
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}
