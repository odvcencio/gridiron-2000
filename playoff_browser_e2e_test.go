//go:build e2e

package main

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestBrowserPlayoffsAndDFSResponsive(t *testing.T) {
	child, l, ctx := startSeatedBrowserChild(t)
	bot := l.bots[0]

	cases := []struct {
		path string
		want string
		w, h int64
	}{
		{path: "/playoffs", want: "FANTASY PLAYOFFS", w: 1280, h: 800},
		{path: "/playoffs", want: "FANTASY PLAYOFFS", w: 390, h: 844},
		{path: "/dfs", want: "Playoff Blitz", w: 1280, h: 800},
		{path: "/dfs", want: "Playoff Blitz", w: 390, h: 844},
	}
	for _, tc := range cases {
		navigateSignedInTo(t, ctx, child, bot, tc.path, tc.w, tc.h)

		var bodyText string
		if err := chromedp.Run(ctx, chromedp.Text("body", &bodyText, chromedp.ByQuery)); err != nil {
			t.Fatalf("%s [%dx%d] read body text: %v", tc.path, tc.w, tc.h, err)
		}
		if strings.Contains(bodyText, "WENT DARK") || strings.Contains(bodyText, "render strict component") {
			t.Fatalf("%s [%dx%d] rendered error page: %q", tc.path, tc.w, tc.h, bodyText)
		}
		if !strings.Contains(strings.ToUpper(bodyText), strings.ToUpper(tc.want)) {
			t.Fatalf("%s [%dx%d] missing expected text %q: %q", tc.path, tc.w, tc.h, tc.want, bodyText)
		}
		scrollW, innerW := documentOverflowPx(t, ctx)
		if scrollW > innerW {
			t.Errorf("%s [%dx%d] horizontal overflow: scrollWidth=%d innerWidth=%d", tc.path, tc.w, tc.h, scrollW, innerW)
		}
	}
}
