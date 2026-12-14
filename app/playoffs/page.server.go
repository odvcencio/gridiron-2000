package playoffs

import (
	"log"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			data := league.Default().PlayoffsPageData(ctx.Request.Context(), ctx.Request)
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("Playoffs")},
				Description: "Playoff bracket, projected picture, and Best of the Worst standings.",
			}, nil
		},
	}); err != nil {
		log.Fatal(err)
	}
}
