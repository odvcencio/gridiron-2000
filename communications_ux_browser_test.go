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

// TestBrowserCommunicationSettingsAndNotes exercises the real rendered
// settings and a long commissioner note in an isolated league.
func TestBrowserCommunicationSettingsAndNotes(t *testing.T) {
	child, league, ctx := startSeatedBrowserChild(t)
	note := "Commissioner update: " + strings.Repeat("Please review the upcoming schedule and lineup deadlines. ", 5) + "Final detail: Sunday games remain editable until their own kickoff."
	if len(note) > 500 {
		t.Fatal("fixture exceeds announcement limit")
	}
	capture := func(name string) {
		dir := os.Getenv("GRIDIRON_COMMUNICATIONS_PROOF")
		if dir == "" {
			return
		}
		var img []byte
		// Let the enhanced page finish painting after a navigation or scroll.
		if err := chromedp.Run(ctx, chromedp.Sleep(time.Second), chromedp.CaptureScreenshot(&img)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), img, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, viewport := range []struct {
		name          string
		width, height int64
	}{{"phone", 390, 844}, {"desktop", 1440, 900}} {
		signInBrowserSeat(t, ctx, child, league.commish, "/settings", viewport.width, viewport.height)
		var offSelected bool
		if err := chromedp.Run(ctx, chromedp.WaitVisible("#notify-pickem", chromedp.ByQuery), chromedp.Evaluate(`document.querySelector('#notify-pickem input[name="enabled"][value="false"]').parentElement.querySelector('button').getAttribute('aria-pressed') === 'true'`, &offSelected)); err != nil {
			t.Fatal(err)
		}
		if !offSelected {
			t.Fatalf("%s Pick'em setting does not select Off before activation", viewport.name)
		}
		if scroll, width := documentOverflowPx(t, ctx); scroll > width {
			t.Fatalf("%s settings overflow %d > %d", viewport.name, scroll, width)
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#notify-pickem').scrollIntoView({block:'center',behavior:'instant'})`, nil), chromedp.Sleep(500*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		capture("settings-" + viewport.name)
	}
	signInBrowserSeat(t, ctx, child, league.commish, "/admin?section=announcements", 390, 844)
	var health string
	if err := chromedp.Run(ctx, chromedp.WaitVisible("#admin-announcements .scoring-note", chromedp.ByQuery), chromedp.Text("#admin-announcements .scoring-note", &health, chromedp.ByQuery), chromedp.Evaluate(`document.querySelector('#admin-announcements .scoring-note').scrollIntoView({block:'center',behavior:'instant'})`, nil), chromedp.Sleep(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(health, "accepted by the provider") || !strings.Contains(health, "does not confirm inbox delivery") {
		t.Fatalf("mail health copy is incomplete: %q", health)
	}
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible("#admin-announcement-body", chromedp.ByQuery),
		chromedp.SetValue("#admin-announcement-body", note, chromedp.ByQuery),
		chromedp.Submit("#admin-announcements form", chromedp.ByQuery),
		chromedp.WaitVisible(".announcement-list .announcement-item", chromedp.ByQuery),
	); err != nil {
		t.Fatalf("post announcement: %v", err)
	}
	var observed string
	var clipped bool
	if err := chromedp.Run(ctx,
		chromedp.Text(".announcement-list .announcement-item p", &observed, chromedp.ByQuery),
		chromedp.Evaluate(`(()=>{const e=document.querySelector('.announcement-list .announcement-item p');return e.scrollHeight>e.clientHeight+1})()`, &clipped),
		chromedp.Evaluate(`document.querySelector('.announcement-list .announcement-item').scrollIntoView({block:'center',behavior:'instant'})`, nil),
		chromedp.Sleep(500*time.Millisecond),
	); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(observed, "Final detail: Sunday games") || clipped {
		t.Fatalf("long note is truncated: clipped=%v text=%q", clipped, observed)
	}
	capture("announcement-phone")
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('#admin-announcements .scoring-note').scrollIntoView({block:'center',behavior:'instant'})`, nil), chromedp.Sleep(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	capture("delivery-health-phone")
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1440, 900), chromedp.Evaluate(`document.querySelector('.announcement-list .announcement-item').scrollIntoView({block:'center',behavior:'instant'})`, nil), chromedp.Sleep(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if scroll, width := documentOverflowPx(t, ctx); scroll > width {
		t.Fatalf("desktop admin overflow %d > %d", scroll, width)
	}
	capture("announcement-desktop")
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(390, 844)); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(ctx, chromedp.Navigate(child.URL+"/"), chromedp.WaitVisible(".announcement-banner a", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	var href string
	if err := chromedp.Run(ctx, chromedp.AttributeValue(".announcement-banner a", "href", &href, nil, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	if href != "/#commissioner-notes" {
		t.Fatalf("read-full-note href = %q", href)
	}
	if scroll, width := documentOverflowPx(t, ctx); scroll > width {
		t.Fatalf("home overflow %d > %d", scroll, width)
	}
	t.Log(fmt.Sprintf("verified settings, full note and banner destination for %d-character note", len(note)))
}
