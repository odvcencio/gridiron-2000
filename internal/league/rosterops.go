// Roster-ops ticker: the daily waiver-processing run (roster-ops spec
// section 5.4) plus trade execution and expiry (section 6.1's
// T-exec/T-expire steps).
package league

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"gridiron-2000/internal/loopguard"
)

// rosterOpsTickPeriod is StartRosterOps's evaluation interval — the exact
// StartNotifier shape (notifications.go), a 60-second resolution that is
// exact enough against a once-daily run.
const rosterOpsTickPeriod = 60 * time.Second

// StartRosterOps runs the 60-second roster-ops evaluation loop. Call it
// once from main.go, beside StartDraftClock. Unlike StartNotifier, this
// loop always starts: state mutations (waiver processing, and WP-R5's
// trade execution/expiry) must run with mail wired or not — only the send
// step at the end of rosterOpsTick is itself notifyReady-gated, matching
// every other notify hook (section 5.4's "why a separate ticker" note).
// All decision logic lives in rosterOpsTick, which tests drive directly
// with a fake clock; no goroutine, no sleeps, in the test suite.
func (s *Service) StartRosterOps(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(rosterOpsTickPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// loopguard.Tick: a panic in waiver/trade/IR evaluation
				// must not end roster-ops for the rest of the process's
				// life (audit item 12); the next tick still runs.
				loopguard.Tick(ctx, "rosterOps", 0, func() { s.rosterOpsTick(s.clock()) })
			}
		}
	}()
}

// rosterOpsTick is the whole time-driven roster-ops decision for one
// instant (section 5.4), evaluated in order: the waiver run predicate,
// trade execution and expiry (section 6.1's T-exec/T-expire steps), then
// the healed-IR lifecycle (instance B IR rule).
func (s *Service) rosterOpsTick(now time.Time) {
	s.evalWeekAutoClose(now)
	s.evalPlayoffAutoAdvance(now)
	s.evalWaiverRun(now)
	s.evalTradeTick(now)
	s.evalHealedIR(now)
}

// autoCloseActorEmail and autoCloseActorName attribute an automatic week
// close in the commissioner ledger. The platform, not a person, took this
// action, and the ledger says so rather than crediting a commissioner who
// was asleep -- the same "system" actor zones.go already uses for the
// healed-IR auto-cut.
const (
	autoCloseActorEmail = "system"
	autoCloseActorName  = "Gridiron"
)

// evalWeekAutoClose closes a ready week on the next minute tick. Complete
// saved final boxes settle it immediately after the last game.
// The existing weekly turn remains a backstop for delayed game feeds.
//
// The walk stops at the first week that is not ready, so weeks can only
// ever close in order: week 3 never closes past an open week 2, whatever
// the feed says about their games. A commissioner keeps the manual close
// AND the force-close override for a stalled feed; this only removes the
// need to press the button when nothing is stalled.
func (s *Service) evalWeekAutoClose(now time.Time) {
	state := s.store.Snapshot()
	if state.Schedule == nil {
		return
	}
	games := s.schedule()
	statsUpdatedAt := s.statsUpdatedAt()
	for _, scheduled := range state.Schedule.Weeks {
		if scheduleWeekIsFinal(scheduled) {
			continue
		}
		info := s.AdminWeekCloseInfo(scheduled.Week, now)
		due, why := info.Ready, "all games are final and final player stats are available"
		if !due {
			due, why = weekCloseTurnDue(games, scheduled.Week, statsUpdatedAt, now, s.matchupLocation())
		}
		if !due {
			return
		}
		kind := "week.auto_close"
		summary := fmt.Sprintf("closed week %d after every game was final and player stats had settled", scheduled.Week)
		if !info.Ready {
			// The turn arrived before the clean conditions did. The close
			// still happens, and the ledger records that it settled on
			// degraded data rather than clean data.
			kind = "week.auto_close_degraded"
			summary = fmt.Sprintf(
				"closed week %d on the weekly turn with %d of %d games reported final; %s",
				scheduled.Week, info.GamesFinal, info.GamesTotal, info.Reason,
			)
		}
		reason := why
		if _, _, err := s.closeWeek(scheduled.Week, now); err != nil {
			log.Printf("roster ops: auto-close week %d: %v", scheduled.Week, err)
			return
		}
		log.Printf("roster ops: closed week %d automatically; %s", scheduled.Week, reason)
		if _, err := s.store.RecordCommissionerEvent(
			autoCloseActorEmail, autoCloseActorName, kind, summary,
			CommissionerEventRefs{Week: scheduled.Week}, now,
		); err != nil {
			log.Printf("commissioner event: %s: %v", kind, err)
		}
	}
}

func (s *Service) evalPlayoffAutoAdvance(now time.Time) {
	state := s.store.Snapshot()
	if state.Phase != PhasePlayoffs || !postseasonPublished(state.Playoffs) || PlayoffsComplete(state.Playoffs) {
		return
	}
	advanced, weeks, err := s.advancePlayoffsFromLedger(state, now, true)
	if err != nil {
		return
	}
	firstWeek := 0
	if len(weeks) > 0 {
		firstWeek = weeks[0]
	}
	summary := "advanced the playoff bracket automatically after final boxes and stats settled"
	if firstWeek > 0 {
		summary = fmt.Sprintf("advanced playoff week %d automatically after final boxes and stats settled", firstWeek)
	}
	log.Printf("roster ops: %s", summary)
	s.notifyPlayoffUpdate(s.store.Snapshot(), advanced, "advanced", now)
	if _, err := s.store.RecordCommissionerEvent(
		autoCloseActorEmail, autoCloseActorName, "playoff.auto_advance", summary,
		CommissionerEventRefs{Week: firstWeek}, now,
	); err != nil {
		log.Printf("commissioner event: playoff.auto_advance: %v", err)
	}
}

// ---------------------------------------------------------------------
// Healed-IR lifecycle (roster-ops instance B spec, 2026-08-18 owner decision): a
// healed IR player must be activated (with a corresponding drop) before
// his NFL team's next kickoff. Unresolved at kickoff, the platform
// auto-cuts him — a typed auto-drop transaction — and he becomes
// waiver-eligible the following week, never an instant free agent.
// ---------------------------------------------------------------------

// healedIRWarnWindow is the due window before an IR occupant's deadline
// kickoff the warning notification fires in — the N18 lineup-warning
// precedent's own window (notifications.go: "due window
// [firstKickoff(week)-24h, firstKickoff(week)]"), reused here rather than
// inventing a second one.
const healedIRWarnWindow = 24 * time.Hour

// deferredClearsAt resolves an auto-cut player's clear instant (instance B IR
// rule: "waiver-eligible THE FOLLOWING WEEK, not an instant free agent").
// Unlike a manager's own drop (clearsAt's clear_days formula), an
// auto-cut always defers to the first daily waiver-processing run at or
// after the following NFL week's earliest kickoff — never sooner, even
// when clear_days would resolve faster. When no game anchors "the
// following week" (an empty or exhausted schedule mirror), this falls
// back to one week (7 days) past droppedAt, then the standard first-run
// rule, so the mechanism still terminates against a thin test schedule.
func deferredClearsAt(cfg Config, games []GameInfo, droppedAt time.Time) time.Time {
	week := lineupCurrentWeekAt(games, droppedAt)
	if first, ok := firstKickoff(games, week+1); ok {
		return firstRunAtOrAfter(cfg, first)
	}
	return firstRunAtOrAfter(cfg, droppedAt.Add(7*24*time.Hour))
}

// evalHealedIR evaluates every team's IR occupants on every roster-ops
// tick: an occupant whose canonical injury status no longer carries one
// of the league's eligible codes (irOccupantHealed, zones.go) is
// "healed." Inside the due window before his NFL team's next kickoff, a
// warning notification fires (N19, once per week per player —
// recordAndSend's ledger); at or after that kickoff, unresolved, the
// platform auto-cuts him (AutoCutHealedIR, one atomic persist). When the
// injury feeds are not trustworthy (injuryFeedsReady: the pool is down, or
// an offline pool with no weekly report wired) the whole evaluation is a
// no-op: an outage never reads as a recovery. Idempotent by construction:
// AutoCutHealedIR removes the zone assignment it just cut, so a repeat
// tick's fresh snapshot never re-sees an already-cut player.
func (s *Service) evalHealedIR(now time.Time) {
	state := s.store.Snapshot()
	if len(state.RosterZones) == 0 {
		return
	}
	pool := s.pool()
	if !s.injuryFeedsReady(pool) {
		return
	}
	games := s.schedule()
	week := lineupCurrentWeekAt(games, now)
	for teamID, zones := range state.RosterZones {
		for playerID, za := range zones {
			if za.Zone != zoneIR {
				continue
			}
			player, ok := pool.byID[playerID]
			if !ok {
				continue
			}
			if !s.irOccupantHealed(pool, player) {
				continue // still qualifies; stays parked on IR
			}
			kickoff, ok := nextKickoffForTeam(games, player.NFLTeam, now)
			if !ok {
				continue // no scheduled game to anchor a deadline against
			}
			if now.Before(kickoff.Add(-healedIRWarnWindow)) {
				continue // not due yet
			}
			if now.Before(kickoff) {
				s.notifyHealedIRWarning(state, teamID, player, week, kickoff, now)
				continue
			}
			s.autoCutHealedIR(teamID, player, week, now)
		}
	}
}

// autoCutHealedIR appends the instance B IR rule's typed auto-drop transaction and
// clears the zone assignment, one atomic Store call.
func (s *Service) autoCutHealedIR(teamID string, player Player, week int, now time.Time) {
	if _, err := s.store.AutoCutHealedIR(teamID, transactionPlayerFromPlayer(player), s.cfg.Season, week, now); err != nil {
		log.Printf("roster ops: AutoCutHealedIR(%s, %s) failed: %v", teamID, player.ID, err)
	}
}

// evalTradeTick implements section 6.1's T-exec and T-expire steps: every
// open offer past its 7-day age or the trade deadline expires; every
// accepted offer past AcceptedAt + review_hours attempts execution
// (Store.ExecuteTradeOffer — the same routine ApproveTrade's early
// execution calls). An offer a community veto has already resolved never
// reaches this switch in "accepted" state (Store.FileTradeVetoOffer's doc
// comment), so "vetoes below threshold" (section 6.1's T-exec note) needs
// no separate check here. Each offer resolves through its own Store call,
// one lock and one persist per offer — trades are rare enough that a
// shared per-tick persist (ProcessWaivers's batching) buys nothing.
func (s *Service) evalTradeTick(now time.Time) {
	state := s.store.Snapshot()
	if len(state.TradeOffers) == 0 {
		return
	}
	games := s.schedule()
	pool := s.pool()
	starterCount, rosterCap := tradeRosterBounds()
	for _, offer := range state.TradeOffers {
		switch offer.Status {
		case TradeStatusOpen:
			if _, err := s.store.ExpireTradeOffer(offer.ID, s.cfg, now); err != nil {
				log.Printf("roster ops: ExpireTradeOffer(%s) failed: %v", offer.ID, err)
			}
		case TradeStatusAccepted:
			// An agreed trade runs at the league's next processing window,
			// not the instant its review clock expires (owner directive,
			// 2026-09-15). Review still has to elapse; the trade then
			// waits for the same daily run that resolves waivers, so a
			// roster never changes shape in the middle of a slate of
			// games and every move in a day lands together.
			if now.Before(tradeExecutesAt(s.cfg, offer.AcceptedAt)) {
				continue
			}
			if playerPoolIsUnavailable(pool) {
				// The offer remains accepted and due. Recovery retries this same
				// transition; an outage is not a terminal failed trade.
				log.Printf("roster ops: ExecuteTradeOffer(%s) deferred because player data is unavailable", offer.ID)
				continue
			}
			txn, err := s.store.ExecuteTradeOffer(offer.ID, s.cfg, games, pool.byID, now, starterCount, rosterCap)
			if errors.Is(err, ErrTradeAssetLocked) {
				// Temporary, not terminal: the trade now waits for a
				// processing run, and that wait can land on a lock the
				// accept instant did not have. Hold it for the next run
				// rather than destroying an agreement over scheduling.
				log.Printf("roster ops: ExecuteTradeOffer(%s) deferred: %v", offer.ID, err)
				continue
			}
			if err != nil {
				s.notifyTradeFailed(offer)
				continue
			}
			s.notifyTradeExecuted(offer, txn)
		}
	}
}

// tradeExecutesAt is the single answer to "when does this agreed trade
// actually move players". Review elapses first, then the trade waits for
// the first daily processing run at or after that — the same instant
// ProcessWaivers uses, so waivers and trades settle together rather than
// a trade landing alone at 3am mid-slate.
func tradeExecutesAt(cfg Config, acceptedAt time.Time) time.Time {
	review := acceptedAt.Add(time.Duration(cfg.Trades.ReviewHours) * time.Hour)
	return firstRunAtOrAfter(cfg, review)
}

// evalWaiverRun implements section 5.4 step 1: resolve nextRun from
// WaiversProcessedThrough and cfg.Waivers.ProcessTime; a zero
// WaiversProcessedThrough baselines to now without processing (no
// retroactive runs on a fresh or migrated state, the notifyLastPruneAt
// boot precedent inverted); otherwise, once now reaches nextRun, run
// Store.ProcessWaivers and fire N14 for every resolved claim.
func (s *Service) evalWaiverRun(now time.Time) {
	state := s.store.Snapshot()
	cfg := s.cfg

	if state.WaiversProcessedThrough.IsZero() {
		if err := s.store.BaselineWaiversProcessedThrough(now); err != nil {
			log.Printf("roster ops: baseline WaiversProcessedThrough failed: %v", err)
		}
		return
	}

	nextRun := nextWaiverProcessingRun(cfg, state.WaiversProcessedThrough, now)
	if now.Before(nextRun) {
		return
	}

	games := s.schedule()
	if len(games) == 0 {
		// F2: do not resolve or advance waiver state against an empty
		// schedule mirror. With no games, playerLockedForRosterMutation can
		// never prove any player's game is live, so a run here could
		// silently resolve a claim whose named drop should still be
		// kickoff-locked — exactly the same defer-not-fail precedent the
		// pool guard just below already applies to a missing player source.
		log.Printf("roster ops: waiver run deferred because the schedule source is empty")
		return
	}
	pool := s.pool()
	if playerPoolIsUnavailable(pool) {
		// Do not resolve or advance waiver state against an empty source. A
		// missing player lookup is a data outage, not an authoritative failed
		// claim; leave the run due so the next healthy tick can retry it.
		log.Printf("roster ops: waiver run deferred because player data is unavailable")
		return
	}
	rosterCap := CurrentRoster().Total()
	results, err := s.store.ProcessWaivers(nextRun, cfg, games, pool.byID, rosterCap)
	if err != nil {
		log.Printf("roster ops: ProcessWaivers failed: %v", err)
		return
	}
	for _, result := range results {
		s.notifyWaiverResult(result, nextRun)
	}
}

// AdminRunWaivers forces one out-of-cycle waiver processing run (F5:
// commissioner oversight for a run that is stuck or overdue). It calls
// Store.ProcessWaivers directly — the exact same resolution path
// evalWaiverRun drives on its own schedule — so a forced run can never
// diverge from the ordinary cycle's rules, and fires the same N14
// notifications evalWaiverRun does once the run's single persist has
// committed. now is the run's authoritative resolution instant (the
// commissioner's own clock), not a computed nextRun: a force-run is by
// definition out of cycle.
//
// expectedToken matches AdminForceAutopick's errAdminActionStale pattern
// (2026-08-30 review, finding 10): the control's own render computed
// waiverRunToken(state) and the caller must echo it back unchanged, so a
// double submit — the confirmation screen still open after an ordinary
// scheduled run, or another commissioner action, already resolved the
// same claims — fails closed instead of processing (an empty) run twice.
func (s *Service) AdminRunWaivers(r *http.Request, confirmation, expectedToken string) ([]WaiverResult, error) {
	if err := s.requireCommissioner(r); err != nil {
		return nil, err
	}
	if err := requireMutationConfirmation(RunWaiversConfirmation, confirmation); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(expectedToken)
	if token == "" {
		return nil, errAdminActionStale
	}
	pool := s.pool()
	if playerPoolIsUnavailable(pool) {
		return nil, fmt.Errorf("player data is unavailable; try again once the pool refreshes")
	}
	games := s.schedule()
	if len(games) == 0 {
		return nil, fmt.Errorf("the schedule source is unavailable; try again once it refreshes")
	}
	state := s.store.Snapshot()
	if token != waiverRunToken(state) {
		return nil, errAdminActionStale
	}
	now := s.clock()
	rosterCap := CurrentRoster().Total()
	results, err := s.store.ProcessWaivers(now, s.cfg, games, pool.byID, rosterCap)
	if err != nil {
		return nil, err
	}
	for _, result := range results {
		s.notifyWaiverResult(result, now)
	}
	summary := fmt.Sprintf("force-ran the waiver cycle (%s)", CountNoun(len(results), "claim"))
	if _, err := s.RecordCommissionerEvent(r, "waivers.force_run", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: waivers.force_run: %v", err)
	}
	return results, nil
}
