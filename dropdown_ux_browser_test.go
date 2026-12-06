//go:build e2e

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestBrowserFantasyDropdowns checks the actual app's ordinary, button-like,
// and Wire dropdowns, including native keyboard selection and option contrast.
func TestBrowserFantasyDropdowns(t *testing.T) {
	child, _, bot, _ := teamWeekQASeededLeague(t)
	ctx := newBrowserContext(t, chromePath(t))
	var reports []map[string]any
	capture := func(name string) {
		t.Helper()
		dir := os.Getenv("GRIDIRON_DROPDOWN_PROOF")
		if dir == "" {
			return
		}
		var img []byte
		if err := chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond), chromedp.CaptureScreenshot(&img)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), img, 0644); err != nil {
			t.Fatal(err)
		}
	}
	pages := []struct{ path, selector string }{
		{"/matchups?week=1", "#matchups-week-select"},
		{"/team?week=1", ".lineup-week-form select"},
		{"/activity", "#activity-team"},
		{"/wire", ".wire-submit-panel select"},
	}
	for _, viewport := range []struct {
		name          string
		width, height int64
	}{{"phone", 390, 844}, {"desktop", 1440, 900}} {
		for _, page := range pages {
			signInBrowserSeat(t, ctx, child, bot, page.path, viewport.width, viewport.height)
			if err := chromedp.Run(ctx, chromedp.WaitVisible(page.selector, chromedp.ByQuery)); err != nil {
				t.Fatalf("%s %s: %v", viewport.name, page.path, err)
			}
			var probes []struct {
				Label, Foreground, Background, Arrow string
				Ratio                                float64
				Alpha                                float64
			}
			// Inspect every actual select, including controls inside disclosures.
			// The added disabled option exercises the shared disabled style.
			const inspect = `(()=>{
				function rgba(s){return (s.match(/[\d.]+/g)||[]).map(Number)}
				function lum(c){return c.slice(0,3).map(v=>{v/=255;return v<=.04045?v/12.92:Math.pow((v+.055)/1.055,2.4)}).reduce((a,v,i)=>a+v*[.2126,.7152,.0722][i],0)}
				function contrast(a,b){let x=lum(a),y=lum(b);return (Math.max(x,y)+.05)/(Math.min(x,y)+.05)}
				return Array.from(document.querySelectorAll('#main-content select')).flatMap(s=>{
				 const d=document.createElement('option');d.disabled=true;d.textContent='Disabled example';s.appendChild(d);
				 const opts=Array.from(s.options).filter((o,i)=>i===0 || o.disabled);
				 const rows=opts.map(o=>{const c=getComputedStyle(o),fg=rgba(c.color),bg=rgba(c.backgroundColor);return {label:(s.getAttribute('aria-label')||s.name)+': '+o.textContent,foreground:c.color,background:c.backgroundColor,arrow:getComputedStyle(s).backgroundImage,ratio:contrast(fg,bg),alpha:bg.length===4?bg[3]:1}});
				 d.remove();return rows;
				});})()`
			if err := chromedp.Run(ctx, chromedp.Evaluate(inspect, &probes)); err != nil {
				t.Fatal(err)
			}
			if len(probes) == 0 {
				t.Fatalf("%s %s: no dropdown options found", viewport.name, page.path)
			}
			for _, p := range probes {
				if p.Alpha != 1 || p.Ratio < 4.5 || p.Arrow == "none" || p.Arrow == "" {
					t.Errorf("%s %s: unreadable or missing arrow: %+v", viewport.name, page.path, p)
				}
			}
			reports = append(reports, map[string]any{"viewport": viewport.name, "page": page.path, "options": probes})
			if scroll, width := documentOverflowPx(t, ctx); scroll > width {
				t.Errorf("%s %s: document overflow %d > %d", viewport.name, page.path, scroll, width)
			}
			if page.path == "/matchups?week=1" {
				if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#matchups-week-select').scrollIntoView({block:'center',behavior:'instant'})`, nil)); err != nil {
					t.Fatal(err)
				}
				capture("matchups-" + viewport.name)
			}
			if page.path == "/activity" {
				if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#activity-team').scrollIntoView({block:'center',behavior:'instant'})`, nil), chromedp.Click("#activity-team", chromedp.ByQuery)); err != nil {
					t.Fatal(err)
				}
				capture("activity-open-" + viewport.name)
				if err := chromedp.Run(ctx, chromedp.KeyEvent(kb.ArrowDown), chromedp.KeyEvent(kb.Enter), chromedp.Click("#activity-search", chromedp.ByQuery)); err != nil {
					t.Fatal(err)
				}
				var value string
				if err := chromedp.Run(ctx, chromedp.Value("#activity-team", &value, chromedp.ByQuery)); err != nil || value == "" {
					t.Fatalf("%s native keyboard selection = %q, err %v", viewport.name, value, err)
				}
				capture("activity-selected-" + viewport.name)
				var fields struct{ Placeholder, InvalidBorder string }
				if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const e=document.querySelector('#activity-search'); const placeholder=getComputedStyle(e,'::placeholder').color;e.setAttribute('aria-invalid','true');const invalidBorder=getComputedStyle(e).borderTopColor;e.removeAttribute('aria-invalid');return {placeholder,invalidBorder}})()`, &fields)); err != nil {
					t.Fatal(err)
				}
				if fields.Placeholder != "rgb(137, 149, 184)" || fields.InvalidBorder != "rgb(255, 102, 92)" {
					t.Fatalf("%s placeholder or error field style missing: %+v", viewport.name, fields)
				}
			}
			if page.path == "/wire" {
				if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('.wire-submit-panel select').scrollIntoView({block:'center',behavior:'instant'})`, nil)); err != nil {
					t.Fatal(err)
				}
				capture("wire-" + viewport.name)
			}
		}
	}
	if dir := os.Getenv("GRIDIRON_DROPDOWN_PROOF"); dir != "" {
		data, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "contrast-results.json"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}
