//go:build e2e

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestBrowserTradeDetailsRemainReadable uses real offer actions and a long
// note, then checks both managers' views through review and history.
func TestBrowserTradeDetailsRemainReadable(t *testing.T) {
	child, league := startTeamTransferFlagshipDraftedChild(t)
	setClockAbsolute(t, child.URL, time.Date(2026, time.September, 9, 12, 0, 0, 0, time.UTC))
	a, b := league.bots[0], league.bots[1]
	ctx := newBrowserContext(t, chromePath(t))
	const nameA = "The Unbelievably Long Fantasy Football"
	const nameB = "The Remarkably Long Sunday Champions"
	note := "Please review the full offer carefully. " + strings.Repeat("The roster change matters this week. ", 5) + "Final detail: I can discuss the return."
	if len(note) > 280 {
		t.Fatal("note exceeds trade limit")
	}
	capture := func(name string) {
		t.Helper()
		dir := os.Getenv("GRIDIRON_MOBILE_READABILITY_PROOF")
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
	for _, entry := range []struct {
		who  int
		name string
	}{{0, nameA}, {1, nameB}} {
		signInBrowserSeat(t, ctx, child, league.bots[entry.who], "/team?identity=edit#team-identity", 390, 844)
		if err := chromedp.Run(ctx, chromedp.WaitVisible("#team-name-input", chromedp.ByQuery), chromedp.SetValue("#team-name-input", entry.name, chromedp.ByQuery), chromedp.Submit(".team-rename-form", chromedp.ByQuery), chromedp.Sleep(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	signInBrowserSeat(t, ctx, child, a, "/trades?counterparty="+b.TeamID, 390, 844)
	give, get := tradeLifecycleQAChoosePair(t, tradeLifecycleQAReadComposer(t, ctx))
	tradeLifecycleQAProposeManaged(t, ctx, child, b.TeamID, give, get, note, 390, 844)

	check := func(ctx context.Context, section, wantTeam, viewport string) {
		t.Helper()
		var found struct {
			Note, Team               string
			NoteClipped, TeamClipped bool
		}
		script := fmt.Sprintf(`(()=>{const a=document.querySelector(%q+' article'); if(!a)return {};const n=a.querySelector('.trade-offer__note'), t=a.querySelector('.trade-offer__teams');function clipped(e){return !e || e.scrollHeight>e.clientHeight+1||e.scrollWidth>e.clientWidth+1||e.getAttribute('data-gosx-text-layout-max-lines')!==null}return {note:n?n.textContent:'',team:t?t.textContent:'',noteClipped:clipped(n),teamClipped:clipped(t)}})()`, section)
		if err := chromedp.Run(ctx, chromedp.Evaluate(script, &found)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(found.Note, note) || !strings.Contains(found.Team, wantTeam) || found.NoteClipped || found.TeamClipped {
			t.Fatalf("%s %s: incomplete offer: %+v", viewport, section, found)
		}
		if scroll, width := documentOverflowPx(t, ctx); scroll > width {
			t.Fatalf("%s %s overflow: %d > %d", viewport, section, scroll, width)
		}
	}
	for _, vp := range []struct {
		name string
		w, h int64
	}{{"narrow", 320, 800}, {"phone", 390, 844}, {"desktop", 1440, 900}} {
		signInBrowserSeat(t, ctx, child, a, "/trades", vp.w, vp.h)
		check(ctx, "#outbox", nameB, vp.name)
		signInBrowserSeat(t, ctx, child, b, "/trades", vp.w, vp.h)
		check(ctx, "#inbox", nameA, vp.name)
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#inbox article').scrollIntoView({block:'start',behavior:'instant'});window.scrollBy(0,-90)`, nil)); err != nil {
			t.Fatal(err)
		}
		capture("inbox-" + vp.name)
		var usable struct {
			Expiry, Header, Brand bool
			Detail                string
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{const small=[...document.querySelectorAll('#inbox article small')].find(e=>e.textContent.includes('Offer expires'));const b=document.querySelector('.mobile-navigation-enhanced .mobile-brand'),a=document.querySelector('.rail-attention-chip--mobile'),m=document.querySelector('.mobile-navigation-open'),t=b&&b.querySelector('strong');const r=e=>e.getBoundingClientRect(),hidden=!m||getComputedStyle(m).display==='none';return {expiry:!!small&&small.scrollWidth<=small.clientWidth+1&&small.scrollHeight<=small.clientHeight+1,header:!a||!b||hidden||(r(b).right<=r(a).left+1&&r(a).right<=r(m).left+1&&r(m).right<=innerWidth+1),brand:hidden||!!t&&(t.scrollWidth<=t.clientWidth+1&&t.scrollHeight<=t.clientHeight+1),detail:t&&[t.textContent,t.scrollWidth,t.clientWidth,t.scrollHeight,t.clientHeight,getComputedStyle(t).lineHeight].join('|')}})()`, &usable)); err != nil || !usable.Expiry || !usable.Header || !usable.Brand {
			t.Fatalf("%s expiry or mobile header is clipped: %+v %v", vp.name, usable, err)
		}
		signInBrowserSeat(t, ctx, child, a, "/activity", vp.w, vp.h)
		var search struct {
			TextWidth, Available, Width float64
			Font                        string
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{let e=document.querySelector('#activity-search'),s=getComputedStyle(e),c=document.createElement('canvas').getContext('2d');c.font=s.font;return {textWidth:c.measureText(e.placeholder).width,available:e.clientWidth-parseFloat(s.paddingLeft)-parseFloat(s.paddingRight),width:e.clientWidth,font:s.font}})()`, &search)); err != nil || search.TextWidth > search.Available {
			t.Fatalf("%s activity search placeholder does not fit: %+v %v", vp.name, search, err)
		}
	}
	ctx = newBrowserContext(t, chromePath(t))
	signInBrowserSeat(t, ctx, child, b, "/trades", 390, 844)
	offerID := tradeLifecycleQAAcceptManaged(t, ctx, child, note, give.Name, get.Name)
	check(ctx, "#pending-review", nameA, "phone pending")
	signInBrowserSeat(t, ctx, child, league.commish, "/trades#review", 390, 844)
	tradeLifecycleQAApproveManaged(t, ctx, child, offerID, note)
	signInBrowserSeat(t, ctx, child, a, "/trades", 390, 844)
	check(ctx, "#history", nameA, "phone history")
	var both bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#history .trade-offer__teams').textContent.includes(`+fmt.Sprintf("%q", nameB)+`)`, &both)); err != nil || !both {
		t.Fatalf("history missing second full team name: %v", err)
	}
}
