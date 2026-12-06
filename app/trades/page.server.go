package trades

import (
	"fmt"
	matchupspage "gridiron-2000/app/matchups"
	"gridiron-2000/internal/actionui"
	"log"
	"net/http"
	"net/url"
	"strings"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/action"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

// tradeErrorFields lists every action name whose validation error should
// surface as the page's single error banner (roster-ops spec section 8.3:
// COMPOSE, INBOX/OUTBOX, REVIEW, and VOTE all share one notice stack, the
// board/players page precedent).
var tradeErrorFields = []string{
	"trade-propose", "trade-counter", "trade-decline", "trade-withdraw",
	"trade-accept", "trade-approve", "trade-veto-commissioner", "trade-veto-vote",
}

func tradeFormIDs(values []string) string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			id := strings.TrimSpace(part)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ",")
}

// tradeFormValues preserves checkbox groups and companion fields when a
// propose/counter validation fails. Result.Values is scalar, so groups use a
// stable comma-separated representation for native and managed recovery.
func tradeFormValues(ctx *action.Context) map[string]string {
	values := map[string]string{}
	if ctx == nil {
		return values
	}
	for _, key := range []string{"team_id", "to_team_id", "offer_id", "counterparty", "note"} {
		if value, ok := ctx.FormData[key]; ok {
			values[key] = value
		}
	}
	if ctx.Request != nil {
		_ = ctx.Request.ParseForm()
		for _, key := range []string{"give", "get"} {
			if submitted, ok := ctx.Request.Form[key]; ok {
				values[key] = tradeFormIDs(submitted)
			} else if value, ok := ctx.FormData[key]; ok {
				values[key] = tradeFormIDs([]string{value})
			}
		}
	}
	return values
}

func tradeValidation(ctx *action.Context, err error) error {
	message := actionui.Message("trades", err)
	return action.Validation(message, map[string]string{"offer_id": message}, tradeFormValues(ctx))
}

func tradeRequestWithCounterparty(request *http.Request, counterparty string) *http.Request {
	if request == nil || strings.TrimSpace(counterparty) == "" {
		return request
	}
	clone := request.Clone(request.Context())
	url := *request.URL
	query := url.Query()
	query.Set("counterparty", strings.TrimSpace(counterparty))
	url.RawQuery = query.Encode()
	clone.URL = &url
	return clone
}

// tradeFragmentURL carries the only Trade Desk browse state into the GET
// region. Action forms echo this value in a hidden field, so native
// POST-redirect-GET and managed refreshes converge on the same counterparty
// rather than dropping a manager back at an unselected composer.
func tradeFragmentURL(request *http.Request) string {
	values := url.Values{}
	if request != nil && request.URL != nil {
		if counterparty := strings.TrimSpace(request.URL.Query().Get("counterparty")); counterparty != "" {
			values.Set("counterparty", counterparty)
		}
	}
	if encoded := values.Encode(); encoded != "" {
		return "/trades/fragment?" + encoded
	}
	return "/trades/fragment"
}

func tradeRedirectTarget(counterparty string) string {
	counterparty = strings.TrimSpace(counterparty)
	if counterparty == "" {
		return "/trades"
	}
	values := url.Values{}
	values.Set("counterparty", counterparty)
	return "/trades?" + values.Encode()
}

// tradeMutationSuccess always redirects, for both native and GoSX-managed
// callers. GoSX's managed-form runtime (client/runtime/host/navigation.ts,
// submitManagedActionForm) re-renders the current document only when a JSON
// action result carries a non-empty "redirect" field; the previous plain
// ctx.Success reply, carrying only a "refresh" data value, never triggered
// that re-render, so a sent offer, a countered inbox row, or a settled trade
// left the outbox and inbox on their pre-mutation state until a manual
// reload. Routing every mutation through one 303-with-redirect shape matches
// the already-working team-rename and notification-set actions.
func tradeMutationSuccess(ctx *action.Context, message string) error {
	actionui.RedirectWithScopedNotice(ctx, NoticeRoute, tradeRedirectTarget(ctx.FormData["counterparty"]), message)
	return nil
}

// NoticeRoute is /trades' own confirmation scope (J6 F15 residue, wave
// E): every page used to read the same untagged session flash every
// other page's own action wrote, so a manager who sent or settled an
// offer here and opened another page before following the redirect saw
// that other page's confirmation instead. See
// internal/actionui.RedirectWithScopedNotice and ScopedNotice.
const NoticeRoute = "/trades"

// tradesReviewAndOpenCounts (F12, J4 console gap-audit) replaces the old
// tradesAttentionCount, which read the league-wide attention item list
// and counted any /trades-routed entry regardless of status — so two OPEN
// offers a manager sent were counted the same as a genuinely accepted
// trade awaiting review, and the empty-inbox message called them
// "accepted trades in review" while the review panel itself said there
// was nothing to review. This instead reads the exact rows the page
// renders below the message: reviewCount is the viewer's own
// pending-review rows (an offer the other side already accepted, waiting
// on this viewer or the commissioner) plus any outbox row that has
// itself been accepted by its recipient; openSentCount is the viewer's
// own outbox rows still open. Kept defensive: pending_review/outbox are
// plain map[string]any values, not typed structs, so a missing or
// reshaped key degrades to zero instead of panicking.
func tradesReviewAndOpenCounts(data map[string]any) (reviewCount, openSentCount int) {
	if rows, ok := data["pending_review"].([]league.TradeOfferRow); ok {
		reviewCount += len(rows)
	}
	if rows, ok := data["outbox"].([]league.TradeOfferRow); ok {
		for _, row := range rows {
			switch row.Status {
			case league.TradeStatusAccepted:
				reviewCount++
			case league.TradeStatusOpen:
				openSentCount++
			}
		}
	}
	return reviewCount, openSentCount
}

// emptyInboxMessage is the /trades empty-inbox copy (leftover build item
// 3, extended by F12): when the viewer's own inbox has no incoming
// offers, name whatever is actually true below it instead of the generic
// "nothing waiting" line — an accepted trade in review (it needs a
// decision) leads; failing that, an open offer the viewer sent reads as
// open, never "accepted".
func emptyInboxMessage(reviewCount, openSentCount int) string {
	if reviewCount > 0 {
		verb := "is"
		if reviewCount != 1 {
			verb = "are"
		}
		return fmt.Sprintf("No new offers — %d accepted %s %s in review below.", reviewCount, league.Plural(reviewCount, "trade"), verb)
	}
	if openSentCount > 0 {
		verb := "is"
		if openSentCount != 1 {
			verb = "are"
		}
		return fmt.Sprintf("No new offers — %d %s you sent %s still open.", openSentCount, league.Plural(openSentCount, "offer"), verb)
	}
	return "Nothing waiting on your response right now."
}

func tradeSelectOptions(options []league.TradeRosterOption, raw string) []league.TradeRosterOption {
	selected := map[string]bool{}
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			selected[id] = true
		}
	}
	for i := range options {
		options[i].Selected = selected[options[i].ID]
	}
	return options
}

func applyTradeProposeRecovery(data map[string]any, view action.View) {
	if note, ok := view.Result.Values["note"]; ok {
		data["compose_note"] = note
	}
	if options, ok := data["my_options"].([]league.TradeRosterOption); ok {
		data["my_options"] = tradeSelectOptions(options, view.Value("give"))
	}
	if options, ok := data["compose_options"].([]league.TradeRosterOption); ok {
		data["compose_options"] = tradeSelectOptions(options, view.Value("get"))
	}
}

func applyTradeCounterRecovery(data map[string]any, view action.View) {
	offerID := strings.TrimSpace(view.Value("offer_id"))
	rows, ok := data["inbox"].([]league.TradeOfferRow)
	if !ok || offerID == "" {
		return
	}
	for i := range rows {
		if rows[i].ID != offerID {
			continue
		}
		rows[i].CounterGiveOptions = tradeSelectOptions(rows[i].CounterGiveOptions, view.Value("give"))
		rows[i].CounterGetOptions = tradeSelectOptions(rows[i].CounterGetOptions, view.Value("get"))
		if note, ok := view.Result.Values["note"]; ok {
			rows[i].CounterNote = note
		}
		rows[i].HasCounterRecovery = true
	}
	data["inbox"] = rows
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			ctx.Runtime().EnableBootstrap()
			ctx.Runtime().BindHub(matchupspage.ScoresLiveHubName, matchupspage.RosterLiveBindingPath(league.Default().RosterCommitVersion()), nil)
			request := ctx.Request
			if view, ok := ctx.ActionState("trade-propose"); ok && !view.OK() {
				counterparty := view.Value("to_team_id")
				if counterparty == "" {
					counterparty = view.Value("counterparty")
				}
				request = tradeRequestWithCounterparty(request, counterparty)
			}
			data := league.Default().TradesData(request)
			data["trades_fragment_url"] = tradeFragmentURL(request)
			data["trades_fragment_interval"] = tradesRegionInterval
			data["empty_inbox_message"] = emptyInboxMessage(tradesReviewAndOpenCounts(data))
			data["has_notice"] = false
			data["notice"] = ""
			if notice, ok := actionui.ScopedNotice(ctx.Request, NoticeRoute); ok {
				data["has_notice"] = true
				data["notice"] = notice
			}
			data["has_trades_error"] = false
			data["trades_error"] = ""
			for _, name := range tradeErrorFields {
				if view, ok := ctx.ActionState(name); ok {
					if message := view.Error("offer_id"); message != "" {
						data["has_trades_error"] = true
						data["trades_error"] = message
					}
				}
			}
			if view, ok := ctx.ActionState("trade-propose"); ok && !view.OK() {
				applyTradeProposeRecovery(data, view)
			}
			if view, ok := ctx.ActionState("trade-counter"); ok && !view.OK() {
				applyTradeCounterRecovery(data, view)
			}
			// primary_action (larch's PageActionBar contract, item 10, wave
			// 7b): "Propose a trade" links to the composer's own stable
			// wrapper id (#trades-live-region, Page()'s own div — it
			// survives the region's live swaps, unlike anything inside
			// TradeDeskRegion) rather than submitting a form: the compose
			// form itself only exists once a counterparty is chosen
			// (data.compose_active, TradeDeskRegion), so a link that lands
			// a manager on the counterparty picker is the one target that
			// is always present. Gated on can_compose: a seatless viewer
			// has no roster to trade from.
			if canCompose, _ := data["can_compose"].(bool); canCompose {
				data["primary_action"] = map[string]any{
					"label": "Propose a trade",
					"href":  "#trades-live-region",
					"kind":  "link",
					"tone":  "primary",
				}
			}
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Trade Desk")},
				Description: "Propose, review, and settle trades with the rest of the league.",
			}, nil
		},
		Actions: route.FileActions{
			// trade-propose applies the roster-ops spec section 6.1 propose
			// step. give/get are checkbox groups (multiple values under the
			// same field name), so this reads them from the parsed
			// *http.Request.Form directly rather than ctx.FormData (which
			// keeps only the first value per key).
			"trade-propose": func(ctx *action.Context) error {
				toTeamID := ctx.FormData["to_team_id"]
				message, err := league.Default().ProposeTrade(ctx.Request, ctx.FormData["team_id"], toTeamID,
					ctx.Request.Form["give"], ctx.Request.Form["get"], nil, ctx.FormData["note"])
				if err != nil {
					return tradeValidation(ctx, err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			"trade-counter": func(ctx *action.Context) error {
				offerID := ctx.FormData["offer_id"]
				message, err := league.Default().CounterTrade(ctx.Request, ctx.FormData["team_id"], offerID,
					ctx.Request.Form["give"], ctx.Request.Form["get"], nil, ctx.FormData["note"])
				if err != nil {
					return tradeValidation(ctx, err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			"trade-decline": func(ctx *action.Context) error {
				message, err := league.Default().DeclineTrade(ctx.Request, ctx.FormData["team_id"], ctx.FormData["offer_id"], ctx.FormData["confirmation"])
				if err != nil {
					return actionui.Validation(ctx, "trades", "offer_id", err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			"trade-withdraw": func(ctx *action.Context) error {
				message, err := league.Default().WithdrawTrade(ctx.Request, ctx.FormData["team_id"], ctx.FormData["offer_id"])
				if err != nil {
					return actionui.Validation(ctx, "trades", "offer_id", err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			"trade-accept": func(ctx *action.Context) error {
				message, err := league.Default().AcceptTrade(ctx.Request, ctx.FormData["team_id"], ctx.FormData["offer_id"], ctx.FormData["confirmation"])
				if err != nil {
					return actionui.Validation(ctx, "trades", "offer_id", err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			// trade-approve is the commissioner's early-execution action
			// (commissioner or both veto mode).
			"trade-approve": func(ctx *action.Context) error {
				message, err := league.Default().ApproveTrade(ctx.Request, ctx.FormData["offer_id"], ctx.FormData["confirmation"])
				if err != nil {
					return actionui.Validation(ctx, "trades", "offer_id", err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			// trade-veto-commissioner is the commissioner's veto action
			// (commissioner or both mode).
			"trade-veto-commissioner": func(ctx *action.Context) error {
				message, err := league.Default().CommissionerVetoTrade(ctx.Request, ctx.FormData["offer_id"], ctx.FormData["confirmation"])
				if err != nil {
					return actionui.Validation(ctx, "trades", "offer_id", err)
				}
				return tradeMutationSuccess(ctx, message)
			},
			// trade-veto-vote is a non-party manager's veto vote (vote or
			// both mode).
			"trade-veto-vote": func(ctx *action.Context) error {
				message, err := league.Default().VoteVetoTrade(ctx.Request, ctx.FormData["team_id"], ctx.FormData["offer_id"])
				if err != nil {
					return actionui.Validation(ctx, "trades", "offer_id", err)
				}
				return tradeMutationSuccess(ctx, message)
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}
