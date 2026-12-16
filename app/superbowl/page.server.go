package superbowl

import (
	"fmt"
	"strconv"
	"strings"

	"gridiron-2000/internal/actionui"
	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/action"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

// NoticeRoute scopes flash notices to /superbowl so actions here never leak onto other routes.
const NoticeRoute = "/superbowl"

func parseOptionalQuarterScore(rawAway, rawHome string) (league.SuperBowlQuarterScore, bool, error) {
	aStr := strings.TrimSpace(rawAway)
	hStr := strings.TrimSpace(rawHome)
	if aStr == "" && hStr == "" {
		return league.SuperBowlQuarterScore{Set: false}, true, nil
	}
	if aStr == "" || hStr == "" {
		return league.SuperBowlQuarterScore{}, false, fmt.Errorf("enter both away and home scores together (or leave both blank to clear)")
	}
	a, err := strconv.Atoi(aStr)
	if err != nil {
		return league.SuperBowlQuarterScore{}, false, fmt.Errorf("score %q must be a whole number", aStr)
	}
	h, err := strconv.Atoi(hStr)
	if err != nil {
		return league.SuperBowlQuarterScore{}, false, fmt.Errorf("score %q must be a whole number", hStr)
	}
	return league.SuperBowlQuarterScore{Away: a, Home: h, Set: true}, true, nil
}

func superBowlValidation(ctx *action.Context, anchor string, err error) error {
	validation := actionui.Validation(ctx, "superbowl", "superbowl", err)
	if action.WantsJSON(ctx.Request) {
		return validation
	}
	if result, ok := validation.(*action.ResultError); ok {
		result.Result.Redirect = "/superbowl" + anchor
	}
	return validation
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			data := league.Default().SuperBowlKnockoutData(ctx.Request)
			data["action_claim"] = ctx.ActionPath("sb-claim-square")
			data["action_autopick"] = ctx.ActionPath("sb-autopick")
			data["action_open"] = ctx.ActionPath("sb-open")
			data["action_lock"] = ctx.ActionPath("sb-lock")
			data["action_scores"] = ctx.ActionPath("sb-scores")
			data["action_reset"] = ctx.ActionPath("sb-reset")
			data["has_notice"] = false
			data["notice"] = ""
			if notice, ok := actionui.ScopedNotice(ctx.Request, NoticeRoute); ok {
				data["has_notice"] = true
				data["notice"] = notice
			}
			data["has_sb_error"] = false
			data["sb_error"] = ""
			for _, name := range []string{"sb-claim-square", "sb-autopick", "sb-open", "sb-lock", "sb-scores", "sb-reset"} {
				if view, ok := ctx.ActionState(name); ok {
					if msg := view.Error("superbowl"); msg != "" {
						data["has_sb_error"] = true
						data["sb_error"] = msg
						break
					}
				}
			}
			if canAuto, _ := data["can_autopick"].(bool); canAuto {
				data["primary_action"] = map[string]any{
					"label": "Claim squares",
					"href":  "#sb-board",
					"kind":  "link",
					"tone":  "primary",
				}
			}
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Super Bowl Knockout")},
				Description: "Super Bowl Knockout 10×10 squares distributed by Combined Pick'em, Fantasy Regular Season, Fantasy Playoffs, and Playoff Blitz.",
			}, nil
		},
		Actions: route.FileActions{
			"sb-claim-square": func(ctx *action.Context) error {
				cell, err := strconv.Atoi(strings.TrimSpace(ctx.FormData["cell"]))
				if err != nil {
					return superBowlValidation(ctx, "#sb-board", fmt.Errorf("select a valid square"))
				}
				release := strings.TrimSpace(ctx.FormData["mode"]) == "release"
				if err := league.Default().SuperBowlClaimSquare(ctx.Request, cell, release); err != nil {
					return superBowlValidation(ctx, "#sb-board", err)
				}
				msg := fmt.Sprintf("Claimed square #%02d.", cell)
				if release {
					msg = fmt.Sprintf("Released square #%02d.", cell)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, "/superbowl#sb-board", msg)
				return nil
			},
			"sb-autopick": func(ctx *action.Context) error {
				added, err := league.Default().SuperBowlAutoPick(ctx.Request)
				if err != nil {
					return superBowlValidation(ctx, "#sb-board", err)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, "/superbowl#sb-board", fmt.Sprintf("Claimed %d random square(s).", added))
				return nil
			},
			"sb-open": func(ctx *action.Context) error {
				refresh := strings.TrimSpace(ctx.FormData["refresh"]) == "true"
				if err := league.Default().SuperBowlOpenBoard(ctx.Request, ctx.FormData["away_team"], ctx.FormData["home_team"], refresh); err != nil {
					return superBowlValidation(ctx, "#sb-admin", err)
				}
				msg := "Super Bowl Knockout board opened and 100 square shares frozen."
				if refresh {
					msg = "Refreshed 100 square allocations from latest combined standings."
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, "/superbowl#sb-board", msg)
				return nil
			},
			"sb-lock": func(ctx *action.Context) error {
				if err := league.Default().SuperBowlLockBoard(ctx.Request, ctx.FormData["away_team"], ctx.FormData["home_team"]); err != nil {
					return superBowlValidation(ctx, "#sb-admin", err)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, "/superbowl#sb-board", "Auto-filled remaining squares and drew 0–9 digits.")
				return nil
			},
			"sb-scores": func(ctx *action.Context) error {
				scores := make(map[string]league.SuperBowlQuarterScore, 4)
				for _, q := range []string{"q1", "q2", "q3", "final"} {
					sc, provided, err := parseOptionalQuarterScore(ctx.FormData[q+"_away"], ctx.FormData[q+"_home"])
					if err != nil {
						return superBowlValidation(ctx, "#sb-admin", err)
					}
					if provided {
						scores[q] = sc
					}
				}
				if err := league.Default().SuperBowlSetScores(ctx.Request, ctx.FormData["away_team"], ctx.FormData["home_team"], scores); err != nil {
					return superBowlValidation(ctx, "#sb-admin", err)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, "/superbowl#sb-winners", "Updated Super Bowl teams and quarter scores.")
				return nil
			},
			"sb-reset": func(ctx *action.Context) error {
				if err := league.Default().SuperBowlResetBoard(ctx.Request, ctx.FormData["confirmation"]); err != nil {
					return superBowlValidation(ctx, "#sb-admin", err)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, "/superbowl#sb-board", "Super Bowl Knockout board reset to live preview.")
				return nil
			},
		},
	}); err != nil {
		panic(fmt.Sprintf("register /superbowl module: %v", err))
	}
}
