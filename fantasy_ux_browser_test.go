//go:build e2e

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestBrowserFantasyWeekAndTradeUX exercises real navigation and a long team
// name using the same authenticated pages a manager sees.
func TestBrowserFantasyWeekAndTradeUX(t *testing.T) {
	child, league, bot, _ := teamWeekQASeededLeague(t)
	ctx := newBrowserContext(t, chromePath(t))
	capture := func(name string) {
		t.Helper()
		dir := os.Getenv("GRIDIRON_FANTASY_UX_PROOF")
		if dir == "" {
			return
		}
		var image []byte
		if err := chromedp.Run(ctx, chromedp.Sleep(time.Second), chromedp.CaptureScreenshot(&image)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), image, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, viewport := range []struct {
		name          string
		width, height int64
	}{{"phone", 390, 844}, {"desktop", 1440, 900}} {
		signInBrowserSeat(t, ctx, child, bot, "/matchups?week=1", viewport.width, viewport.height)
		if err := chromedp.Run(ctx,
			chromedp.WaitVisible(`.pickem-weeknav form button[type="submit"]`, chromedp.ByQuery),
			chromedp.Evaluate(`document.querySelector('.pickem-weeknav').scrollIntoView({block:'center',behavior:'instant'})`, nil),
		); err != nil {
			t.Fatalf("%s week selector: %v", viewport.name, err)
		}
		var unobscured bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const b=document.querySelector('.pickem-weeknav form button'); const r=b.getBoundingClientRect(); return document.elementFromPoint(r.left+r.width/2,r.top+r.height/2) === b;})()`, &unobscured)); err != nil || !unobscured {
			t.Fatalf("%s week Go button is obscured, error %v", viewport.name, err)
		}
		capture("matchups-" + viewport.name)
		if err := chromedp.Run(ctx,
			chromedp.SetValue(`#matchups-week-select`, "2", chromedp.ByQuery),
			chromedp.Click(`.pickem-weeknav form button[type="submit"]`, chromedp.ByQuery),
			chromedp.Poll(`new URLSearchParams(location.search).get('week') === '2'`, nil),
			chromedp.WaitVisible(`#matchups-week-select`, chromedp.ByQuery),
		); err != nil {
			t.Fatalf("%s submit matchup week: %v", viewport.name, err)
		}
		var location string
		if err := chromedp.Run(ctx, chromedp.Location(&location)); err != nil || !strings.Contains(location, "week=2") {
			t.Fatalf("%s week selection location = %q, error %v", viewport.name, location, err)
		}
		if scroll, width := documentOverflowPx(t, ctx); scroll > width {
			t.Fatalf("%s matchups overflow: %d > %d", viewport.name, scroll, width)
		}
	}

	// Rename a real second manager's team, then choose it as a trade partner.
	longName := "The Unbelievably Long Fantasy Football"
	other := league.bots[1]
	signInBrowserSeat(t, ctx, child, other, "/team?identity=edit#team-identity", 390, 844)
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`#team-name-input`, chromedp.ByQuery),
		chromedp.SetValue(`#team-name-input`, longName, chromedp.ByQuery),
		chromedp.Submit(`.team-rename-form`, chromedp.ByQuery),
		chromedp.Sleep(time.Second),
	); err != nil {
		t.Fatalf("rename fixture team: %v", err)
	}
	for _, viewport := range []struct {
		name          string
		width, height int64
	}{{"phone", 390, 844}, {"desktop", 1440, 900}} {
		signInBrowserSeat(t, ctx, child, bot, "/trades", viewport.width, viewport.height)
		var result struct {
			Text    string `json:"text"`
			Clipped bool   `json:"clipped"`
			Href    string `json:"href"`
		}
		script := fmt.Sprintf(`(()=>{const e=[...document.querySelectorAll('.trade-partners a')].find(a=>a.textContent.includes(%q)); if(!e)return {}; const s=e.querySelector('span'); return {text:s.textContent,clipped:s.scrollWidth>s.clientWidth+1||s.scrollHeight>s.clientHeight+1,href:e.getAttribute('href')};})()`, longName)
		if err := chromedp.Run(ctx, chromedp.WaitVisible(`.trade-partners`, chromedp.ByQuery), chromedp.Evaluate(script, &result)); err != nil {
			t.Fatalf("%s read trade partner: %v", viewport.name, err)
		}
		if result.Text != longName || result.Clipped || result.Href == "" {
			t.Fatalf("%s trade partner: %+v", viewport.name, result)
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('.trade-partners').scrollIntoView({block:'center',behavior:'instant'})`, nil)); err != nil {
			t.Fatal(err)
		}
		capture("trades-" + viewport.name)
		if err := chromedp.Run(ctx, chromedp.Navigate(child.URL+result.Href), chromedp.WaitVisible(`.trade-composer`, chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		var heading string
		if err := chromedp.Run(ctx, chromedp.Text(`.trade-composer__side:nth-child(2) h3`, &heading, chromedp.ByQuery)); err != nil || !strings.Contains(strings.ToLower(heading), strings.ToLower(longName)) {
			t.Fatalf("%s selected partner heading = %q, error %v", viewport.name, heading, err)
		}
		var stacked bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const [a,b]=document.querySelectorAll('.trade-composer__side');return b.getBoundingClientRect().top >= a.getBoundingClientRect().bottom-1})()`, &stacked)); err != nil || stacked != (viewport.name == "phone") {
			t.Fatalf("%s trade side layout stacked=%t, error %v", viewport.name, stacked, err)
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('.trade-composer').scrollIntoView({block:'start',behavior:'instant'}); window.scrollBy(0, -90)`, nil)); err != nil {
			t.Fatal(err)
		}
		capture("composer-" + viewport.name)
		if scroll, width := documentOverflowPx(t, ctx); scroll > width {
			var offenders []string
			_ = chromedp.Run(ctx, chromedp.Evaluate(`Array.from(document.querySelectorAll('body *')).filter(e=>{const r=e.getBoundingClientRect(); return r.right>innerWidth+1 && getComputedStyle(e).position!=='fixed'}).slice(0,15).map(e=>e.tagName+'.'+e.className+' '+e.getBoundingClientRect().right)`, &offenders))
			t.Fatalf("%s trades overflow: %d > %d; %v", viewport.name, scroll, width, offenders)
		}
	}
}
