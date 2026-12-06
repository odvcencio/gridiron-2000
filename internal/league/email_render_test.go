package league

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAllEmailTemplates builds each email family with representative data.
// Set EMAIL_RENDER_DIR to retain the generated HTML for client/viewport checks.
func TestAllEmailTemplates(t *testing.T) {
	kickoff := time.Date(2026, 10, 29, 20, 15, 0, 0, time.UTC)
	players := lineupFixturePlayers()
	svc := lineupWarningTestService(t, kickoff, players)
	state := svc.store.Snapshot()
	member := state.Members["manager@example.com"]
	game := GameInfo{ID: "g1", Week: 1, Kickoff: kickoff, Away: "PIT", Home: "NYJ", Final: true, ScoresPresent: true, AwayScore: 21, HomeScore: 17}
	pick := DraftPick{Number: 1, Round: 1, TeamID: member.TeamID, PlayerID: players[0].ID, MadeAt: kickoff.Add(-time.Hour)}
	offer := TradeOffer{ID: "trd-example", FromTeamID: member.TeamID, ToTeamID: "team-2", Give: []string{players[0].ID}, Get: []string{players[1].ID}, Note: "A sample offer."}
	week := ScheduleWeek{Week: 1, Matchups: []LeagueMatchup{{HomeTeamID: member.TeamID, AwayTeamID: "team-2", HomeScore: 112.4, AwayScore: 99.8, Final: true}}}
	bracket := PlayoffState{Revision: 1, Matchups: []PlayoffMatchup{{Bracket: "championship", Round: 1, Week: 1, HomeTeamID: member.TeamID, AwayTeamID: "team-2"}}}
	claim := WaiverResult{Claim: WaiverClaim{ID: "clm-example", TeamID: member.TeamID, AddID: players[0].ID}, Outcome: "won", Position: 1}
	messages := map[string]renderedNotification{
		"seat-claimed":           svc.buildSeatClaimed(state, member),
		"draft-reminder-24h":     svc.buildDraftReminder(state, member, reminderLeads[0]),
		"draft-reminder-1h":      svc.buildDraftReminder(state, member, reminderLeads[1]),
		"draft-reminder-invitee": svc.buildDraftReminderInvitee(state, "invitee@example.com", reminderLeads[0]),
		"draft-order":            svc.buildDraftOrderDrawn(state, []string{member.TeamID, "team-2"}, "example", member),
		"on-the-clock":           svc.buildOnTheClock(state, kickoff, member.TeamID, member, 1),
		"autopick":               svc.buildAutopickMade(state, pick, member, "autopick", 1),
		"draft-complete":         svc.buildDraftComplete(state, member, "example"),
		"pickem-reminder":        svc.buildPickemReminder(member, 1, []GameInfo{game}),
		"pickem-results":         svc.buildPickemResults(member, 1, []GameInfo{game}, nil, map[string]string{"g1": "PIT"}, kickoff.Add(-time.Hour), kickoff.Add(4*time.Hour)),
		"scoring-change":         svc.buildScoringChange(member, "example", [][]string{{"Passing yards", "0.04", "0.04"}}),
		"season-kickoff":         svc.buildSeasonKickoff(member, kickoff),
		"matchup-recap":          svc.buildMatchupRecap(state, member, week),
		"playoff-update":         svc.buildPlayoffUpdate(state, bracket, "published", member),
		"announcement":           svc.buildAnnouncement(Announcement{ID: "example", Body: "The league meeting is on Thursday.", PostedAt: kickoff}, member),
		"waiver-won":             svc.buildWaiverResult(state, claim, member, kickoff),
		"trade-offer":            svc.buildTradeOffer(offer, member),
		"trade-executed":         svc.buildTradeExecuted(state, offer, member, member.TeamID),
		"trade-failed":           svc.buildTradeFailed(offer, member, "The roster changed."),
		"trade-vetoed":           svc.buildTradeVetoed(offer, member, "League vote"),
		"lineup-warning":         svc.buildLineupWarning(member, EffectiveLineup{}, []lineupProblem{{SlotID: "QB", PlayerLabel: "EMPTY", Issue: "EMPTY"}, {SlotID: "RB1", PlayerLabel: players[0].Name, Issue: "OUT", Replacement: players[1].Name}}, 1, kickoff),
		"healed-ir":              svc.buildHealedIRWarning(member, players[0], 1, kickoff),
	}
	for _, outcome := range []string{"beaten", "failed", "deferred", "expired"} {
		variant := claim
		variant.Outcome = outcome
		variant.Reason = "The player is no longer available."
		variant.WinningTeamID = "team-2"
		messages["waiver-"+outcome] = svc.buildWaiverResult(state, variant, member, kickoff)
	}
	messages["scoring-defaults"] = svc.buildScoringChange(member, "defaults", nil)
	messages["scoring-long-label"] = svc.buildScoringChange(member, "long", [][]string{{strings.Repeat("long", 25), "0.04", "0.04"}})
	for _, action := range []string{"advanced", "corrected"} {
		messages["playoff-"+action] = svc.buildPlayoffUpdate(state, bracket, action, member)
	}
	previousMode := svc.cfg.Waivers.Mode
	svc.cfg.Waivers.Mode = "faab"
	for _, outcome := range []string{"won", "beaten"} {
		variant := claim
		variant.Outcome = outcome
		variant.WinningTeamID = "team-2"
		variant.Claim.Bid = 12
		messages["waiver-faab-"+outcome] = svc.buildWaiverResult(state, variant, member, kickoff)
	}
	svc.cfg.Waivers.Mode = previousMode
	subject, text, html := svc.InviteEmailTemplate(nil, "invitee@example.com")
	messages["commissioner-invite"] = renderedNotification{Subject: subject, Text: text, HTML: html}
	for name, message := range messages {
		t.Run(name, func(t *testing.T) {
			if strings.TrimSpace(message.Subject) == "" || strings.TrimSpace(message.Text) == "" || strings.TrimSpace(message.HTML) == "" {
				t.Fatal("subject, text, and HTML must all be present")
			}
			if strings.Contains(message.HTML, "%!") || !strings.Contains(message.HTML, "<a href=\"") {
				t.Fatal("HTML has a formatting error or no action link")
			}
			if dir := os.Getenv("EMAIL_RENDER_DIR"); dir != "" {
				if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(message.HTML), 0644); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
