package dfs

import (
	"fmt"
	"log"
	"net/url"
	"strings"

	"gridiron-2000/internal/actionui"
	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/action"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

const (
	dfsEntryAnchor       = "#dfs-entry"
	dfsReturnTargetField = action.ReturnTargetField
)

// NoticeRoute is Playoff Blitz's own confirmation scope: slot saves and
// clears redirect back here with a scoped notice, so a confirmation
// written on another page never flashes on this one (and vice versa).
// See internal/actionui.RedirectBackWithScopedNotice and ScopedNotice.
const NoticeRoute = "/dfs"

// dfsRedirectTarget keeps the selected playoff slate, the targeted slot,
// the position filter, and the pool search in view after a mutation.
// The slate is validated against the four playoff rounds; the fixed
// path and anchor make the submitted GoSX return target same-origin
// and locally useful.
func dfsRedirectTarget(slate, targetSlot, pos, query string) string {
	slate = strings.ToLower(strings.TrimSpace(slate))
	if slate != "wc" && slate != "div" && slate != "conf" && slate != "sb" {
		slate = ""
	}
	targetSlot = strings.ToUpper(strings.TrimSpace(targetSlot))
	switch targetSlot {
	case "QB", "RB1", "RB2", "WR1", "WR2", "TE", "FLEX", "K", "DST":
	default:
		targetSlot = ""
	}
	pos = strings.ToUpper(strings.TrimSpace(pos))
	if pos == "ALL" {
		pos = ""
	}
	values := url.Values{}
	if slate != "" {
		values.Set("slate", slate)
	}
	if targetSlot != "" {
		values.Set("slot", targetSlot)
	}
	if pos != "" {
		values.Set("pos", pos)
	}
	if query = strings.TrimSpace(query); query != "" {
		values.Set("q", query)
	}
	target := "/dfs"
	if encoded := values.Encode(); encoded != "" {
		target += "?" + encoded
	}
	return target + dfsEntryAnchor
}

func dfsSlateForData(data map[string]any) string {
	if slate, ok := data["selected_slate"].(string); ok && strings.TrimSpace(slate) != "" {
		return slate
	}
	return fmt.Sprint(data["slate"])
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			data := league.Default().PlayoffDFSData(ctx.Request)
			data["dfs_return_target_field"] = dfsReturnTargetField
			data["dfs_return_target"] = dfsRedirectTarget(
				dfsSlateForData(data),
				fmt.Sprint(data["target_slot"]),
				fmt.Sprint(data["pos_filter"]),
				fmt.Sprint(data["search_query"]),
			)
			data["has_notice"] = false
			data["notice"] = ""
			if notice, ok := actionui.ScopedNotice(ctx.Request, NoticeRoute); ok {
				data["has_notice"] = true
				data["notice"] = notice
			}
			data["has_dfs_error"] = false
			data["dfs_error"] = ""
			for _, name := range []string{"dfs-set-slot", "dfs-clear-slot"} {
				if view, ok := ctx.ActionState(name); ok {
					if message := view.Error("dfs"); message != "" {
						data["has_dfs_error"] = true
						data["dfs_error"] = message
					}
				}
			}
			if canEdit, _ := data["can_edit"].(bool); canEdit {
				data["primary_action"] = map[string]any{
					"label": "Build lineup",
					"href":  dfsEntryAnchor,
					"kind":  "link",
					"tone":  "primary",
				}
			}
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Playoff Blitz")},
				Description: "Playoff DFS: build a nine-player lineup for a single playoff round.",
			}, nil
		},
		Actions: route.FileActions{
			"dfs-set-slot": func(ctx *action.Context) error {
				err := league.Default().PlayoffDFSSetSlot(ctx.Request, ctx.FormData["slate"], ctx.FormData["slot"], ctx.FormData["player_id"])
				if err != nil {
					return actionui.Validation(ctx, "dfs", "dfs", err)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, dfsRedirectTarget(ctx.FormData["slate"], "", ctx.FormData["pos"], ctx.FormData["q"]), "Playoff DFS slot saved.")
				return nil
			},
			"dfs-clear-slot": func(ctx *action.Context) error {
				err := league.Default().PlayoffDFSClearSlot(ctx.Request, ctx.FormData["slate"], ctx.FormData["slot"])
				if err != nil {
					return actionui.Validation(ctx, "dfs", "dfs", err)
				}
				actionui.RedirectBackWithScopedNotice(ctx, NoticeRoute, dfsRedirectTarget(ctx.FormData["slate"], "", ctx.FormData["pos"], ctx.FormData["q"]), "Playoff DFS slot cleared.")
				return nil
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}
