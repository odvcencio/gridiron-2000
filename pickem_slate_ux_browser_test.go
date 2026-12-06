//go:build e2e

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestBrowserPickemSlateFreezeSummary(t *testing.T) {
	statsRoot := t.TempDir()
	writePickemLockQASnapshot(t, statsRoot, pickemLockQAScheduleCSV, pickemLockQAScheduleManifest)
	child := startSimChild(t, "", "GOSX_APP_ROOT="+browserAppRoot(t), "OPEN_STATS_ROOT="+statsRoot, "NFL_SEASON=2026", "GRIDIRON_TEST_CLOCK="+pickemLockQAStart.Format(time.RFC3339))
	league := seatLeagueWith(t, child, true)
	ctx := newBrowserContext(t, chromePath(t))
	for _, viewport := range []pickemLockQAViewport{{"phone", 390, 844}, {"desktop", 1440, 900}} {
		signInBrowserSeat(t, ctx, child, league.bots[0], "/pickem?week=1", viewport.width, viewport.height)
		waitPickemLockQASlate(t, ctx)
		var result struct {
			Summary     string `json:"summary"`
			DatesInRows int    `json:"datesInRows"`
			Details     int    `json:"details"`
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const slate=document.querySelector('#pickem-slate'); return {summary:slate.querySelector('.pickem-rule-note').innerText, datesInRows:[...slate.querySelectorAll('.pickem-market')].filter(e=>/FREEZES |FROZEN (?:MON|TUE|WED|THU|FRI|SAT|SUN)/.test(e.innerText)).length, details:slate.querySelectorAll('.pickem-market details').length};})()`, &result)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Summary, "LINES FREEZE") || result.DatesInRows != 0 || result.Details != 0 {
			t.Fatalf("%s unexpected slate: %+v", viewport.name, result)
		}
		assertPickemLockQAOverflow(t, ctx, viewport, "summary")
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#pickem-slate').scrollIntoView({block:'start',behavior:'instant'}); window.scrollBy(0, -65)`, nil)); err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("GRIDIRON_PICKEM_UX_PROOF"); dir != "" {
			var image []byte
			if err := chromedp.Run(ctx, chromedp.CaptureScreenshot(&image)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, viewport.name+".png"), image, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
