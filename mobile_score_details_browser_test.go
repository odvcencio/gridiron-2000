//go:build e2e

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// TestBrowserMobileScoreDetails exercises real matchup projection popovers
// and their touch targets on both sides of the scoreboard.
func TestBrowserMobileScoreDetails(t *testing.T) {
	child, _, bot, _ := teamWeekQASeededLeague(t)
	ctx := newBrowserContext(t, chromePath(t))
	for _, vp := range []struct {
		name          string
		width, height int64
	}{{"narrow", 320, 800}, {"phone", 390, 844}, {"desktop", 1440, 900}} {
		if err := chromedp.Run(ctx, emulation.SetTouchEmulationEnabled(vp.width <= 390)); err != nil {
			t.Fatal(err)
		}
		signInBrowserSeat(t, ctx, child, bot, "/matchups?week=1", vp.width, vp.height)
		if err := chromedp.Run(ctx, chromedp.WaitVisible(`.my-matchup .starter-cell__proj .projection-value`, chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		for _, side := range []string{"false", "true"} {
			selector := `.my-matchup .starter-cell[data-right="` + side + `"] .starter-cell__proj .projection-value`
			if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('`+selector+`').scrollIntoView({block:'center',behavior:'instant'})`, nil)); err != nil {
				t.Fatal(err)
			}
			if vp.width <= 390 {
				r := elementBoundingRect(t, ctx, selector)
				point := []*input.TouchPoint{{X: r.Left + r.Width/2, Y: r.Top + r.Height/2, ID: 1}}
				if err := chromedp.Run(ctx, input.DispatchTouchEvent(input.TouchStart, point), input.DispatchTouchEvent(input.TouchEnd, nil), chromedp.Sleep(200*time.Millisecond)); err != nil {
					t.Fatal(err)
				}
			} else if err := chromedp.Run(ctx, chromedp.Focus(selector, chromedp.ByQuery)); err != nil {
				t.Fatal(err)
			}
			var probe struct {
				Left, Right, Top, Width, Height float64
				Visible                         bool
			}
			script := `(()=>{let x=document.querySelector('` + selector + `'),t=x.querySelector('.projection-tip'),r=t.getBoundingClientRect(),p=x.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,width:p.width,height:p.height,visible:getComputedStyle(t).display!=='none'}})()`
			if err := chromedp.Run(ctx, chromedp.Evaluate(script, &probe)); err != nil {
				t.Fatal(err)
			}
			if dir := os.Getenv("GRIDIRON_SCORE_DETAILS_PROOF"); dir != "" {
				var screenshot []byte
				if err := chromedp.Run(ctx, chromedp.CaptureScreenshot(&screenshot)); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, vp.name+"-"+side+".png"), screenshot, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if !probe.Visible || probe.Left < 0 || probe.Right > float64(vp.width)+1 || probe.Top < 0 {
				t.Errorf("%s side %s: popover outside screen: %+v", vp.name, side, probe)
			}
			if vp.width <= 390 && (probe.Width < 44 || probe.Height < 44) {
				t.Errorf("%s side %s: target too small: %+v", vp.name, side, probe)
			}
			if vp.width <= 390 {
				score := `.my-matchup .starter-cell[data-right="` + side + `"] .starter-cell__pts`
				// The historical fixture has no scoring breakdown; insert one
				// example into the real live-bound node to exercise its popup.
				if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('`+score+` .points-tip__rows').textContent='Passing yards (per yard) x312 12.5\nPassing touchdowns x3 12.0\nInterception thrown x1 -2.0';document.querySelector('`+score+`').scrollIntoView({block:'center',behavior:'instant'})`, nil)); err != nil {
					t.Fatal(err)
				}
				r := elementBoundingRect(t, ctx, score)
				point := []*input.TouchPoint{{X: r.Left + r.Width/2, Y: r.Top + r.Height/2, ID: 1}}
				if err := chromedp.Run(ctx, input.DispatchTouchEvent(input.TouchStart, point), input.DispatchTouchEvent(input.TouchEnd, nil), chromedp.Sleep(200*time.Millisecond)); err != nil {
					t.Fatal(err)
				}
				var got struct {
					Visible                    bool
					Left, Right, Width, Height float64
				}
				if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const e=document.querySelector('`+score+`'),t=e.querySelector('.points-tip'),r=t.getBoundingClientRect(),b=e.getBoundingClientRect();return {visible:getComputedStyle(t).display!=='none',left:r.left,right:r.right,width:b.width,height:b.height}})()`, &got)); err != nil {
					t.Fatal(err)
				}
				if !got.Visible || got.Left < 0 || got.Right > float64(vp.width)+1 || got.Width < 44 || got.Height < 44 {
					t.Errorf("%s side %s: scoring details not tappable or clipped: %+v", vp.name, side, got)
				}
			}
		}
		if vp.width <= 390 {
			var count int
			if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const xs=[...document.querySelectorAll('.my-matchup .matchup-pairs-totals .projection-value'),...document.querySelectorAll('.scorebug .scorebug__proj-value')].filter(e=>getComputedStyle(e).display!=='none').slice(0,4);xs.forEach((e,i)=>e.setAttribute('data-score-ux-target',i));return xs.length})()`, &count)); err != nil {
				t.Fatal(err)
			}
			if count != 4 {
				var debug string
				_ = chromedp.Run(ctx, chromedp.Evaluate(`JSON.stringify([...document.querySelectorAll('.scorebug')].map(e=>({phase:e.dataset.phase,values:[...e.querySelectorAll('.scorebug__proj-value')].map(p=>({display:getComputedStyle(p).display,width:p.getBoundingClientRect().width}))})))`, &debug))
				t.Fatalf("%s: expected two totals and two other-game projections, got %d; %s", vp.name, count, debug)
			}
			for i := 0; i < count; i++ {
				selector := fmt.Sprintf(`[data-score-ux-target="%d"]`, i)
				if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('`+selector+`').scrollIntoView({block:'center',behavior:'instant'})`, nil)); err != nil {
					t.Fatal(err)
				}
				r := elementBoundingRect(t, ctx, selector)
				point := []*input.TouchPoint{{X: r.Left + r.Width/2, Y: r.Top + r.Height/2, ID: 1}}
				if err := chromedp.Run(ctx, input.DispatchTouchEvent(input.TouchStart, point), input.DispatchTouchEvent(input.TouchEnd, nil), chromedp.Sleep(200*time.Millisecond)); err != nil {
					t.Fatal(err)
				}
				var got struct {
					Visible, CardOpen          bool
					Left, Right, Width, Height float64
				}
				if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const e=document.querySelector('`+selector+`'),t=e.querySelector('.projection-tip'),r=t.getBoundingClientRect(),b=e.getBoundingClientRect(),c=e.closest('.scorebug');return {visible:getComputedStyle(t).display!=='none',left:r.left,right:r.right,width:b.width,height:b.height,cardOpen:!!c&&c.open}})()`, &got)); err != nil {
					t.Fatal(err)
				}
				if !got.Visible || got.Left < 0 || got.Right > float64(vp.width)+1 || got.Width < 44 || got.Height < 44 || got.CardOpen {
					t.Errorf("%s total/other projection %d: %+v", vp.name, i, got)
				}
				if scroll, width := documentOverflowPx(t, ctx); scroll > width {
					t.Errorf("%s total/other projection %d: document overflow %d > %d", vp.name, i, scroll, width)
				}
				if dir := os.Getenv("GRIDIRON_SCORE_DETAILS_PROOF"); dir != "" && (i == 0 || i == 2) {
					var screenshot []byte
					if err := chromedp.Run(ctx, chromedp.CaptureScreenshot(&screenshot)); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-extra-%d.png", vp.name, i)), screenshot, 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
}
