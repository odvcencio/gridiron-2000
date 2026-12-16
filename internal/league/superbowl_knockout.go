package league

import (
	crand "crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	SuperBowlStatusPreview = "preview"
	SuperBowlStatusOpen    = "open"
	SuperBowlStatusLocked  = "locked"
	SuperBowlStatusFinal   = "final"

	SuperBowlResetConfirmation = "RESET SUPER BOWL BOARD"
	superBowlTotalSquares      = 100
	superBowlDefaultFloor      = 3
)

// SuperBowlSquareCell represents one square in the rendered 10x10 grid.
type SuperBowlSquareCell struct {
	Index         int
	CellKey       string
	Row           int
	Col           int
	OwnerEmail    string
	OwnerName     string
	OwnerInitials string
	OwnerTeam     string
	HasOwnerTeam  bool
	Claimed       bool
	IsViewer      bool
	CanClaim      bool
	CanRelease    bool
	WinnerLabel   string
	IsWinner      bool
}

// SuperBowlGridRow represents one row of 10 cells paired with its home digit.
type SuperBowlGridRow struct {
	Row       int
	HomeDigit string
	Cells     []SuperBowlSquareCell
}

// SuperBowlAxisDigit labels one column along the away-team axis.
type SuperBowlAxisDigit struct {
	Index int
	Label string
}

// SuperBowlWinnerCard displays one Super Bowl milestone winner (Q1/Half/Q3/Final).
type SuperBowlWinnerCard struct {
	Key         string
	Label       string
	ScoreText   string
	DigitText   string
	WinnerName  string
	WinnerTeam  string
	SquareIndex int
	CellText    string
	HasScore    bool
	Awarded     bool
}

// SuperBowlAllocationRow explains one member's combined 4-contest ranking and square share.
type SuperBowlAllocationRow struct {
	Rank                string
	Email               string
	Name                string
	Team                string
	HasTeam             bool
	IsViewer            bool
	PickemLabel         string
	PickemScore         string
	PickemWeeksLabel    string
	PickemWeeksScore    string
	PickemWinsLabel     string
	PickemWinsScore     string
	FantasyRegLabel     string
	FantasyRegScore     string
	FantasyPlayoffLabel string
	FantasyPlayoffScore string
	DFSLabel            string
	DFSScore            string
	CombinedScore       string
	Floor               int
	Allocated           int
	Claimed             int
	Remaining           int
}

func cloneSuperBowlKnockout(in *SuperBowlKnockoutState) *SuperBowlKnockoutState {
	if in == nil {
		return nil
	}
	out := *in
	if in.FrozenAllocations != nil {
		out.FrozenAllocations = make(map[string]int, len(in.FrozenAllocations))
		for k, v := range in.FrozenAllocations {
			out.FrozenAllocations[k] = v
		}
	}
	if in.Squares != nil {
		out.Squares = make(map[string]string, len(in.Squares))
		for k, v := range in.Squares {
			out.Squares[k] = v
		}
	}
	out.AwayDigits = append([]int(nil), in.AwayDigits...)
	out.HomeDigits = append([]int(nil), in.HomeDigits...)
	if in.QuarterScores != nil {
		out.QuarterScores = make(map[string]SuperBowlQuarterScore, len(in.QuarterScores))
		for k, v := range in.QuarterScores {
			out.QuarterScores[k] = v
		}
	}
	return &out
}

func canonicalSBEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func sbInitials(name, email string) string {
	fields := strings.Fields(strings.TrimSpace(name))
	if len(fields) >= 2 {
		r1 := []rune(fields[0])
		r2 := []rune(fields[len(fields)-1])
		return strings.ToUpper(string(r1[:1]) + string(r2[:1]))
	}
	if len(fields) == 1 {
		r := []rune(fields[0])
		if len(r) >= 2 {
			return strings.ToUpper(string(r[:2]))
		}
		if len(r) == 1 {
			return strings.ToUpper(string(r))
		}
	}
	re := []rune(strings.TrimSpace(email))
	if len(re) >= 2 {
		return strings.ToUpper(string(re[:2]))
	}
	return "??"
}

func sbPillarScoresFromRanks(ranks map[string]int) map[string]float64 {
	n := len(ranks)
	scores := make(map[string]float64, n)
	if n == 0 {
		return scores
	}
	counts := make(map[int]int)
	for _, r := range ranks {
		if r > 0 {
			counts[r]++
		}
	}
	for email, r := range ranks {
		if r <= 0 {
			continue
		}
		tieSize := counts[r]
		if tieSize < 1 {
			tieSize = 1
		}
		avgRank := float64(r) + float64(tieSize-1)/2.0
		score := 100.0 * (float64(n) - avgRank + 1.0) / float64(n)
		if score < 0 {
			score = 0
		}
		scores[email] = score
	}
	return scores
}

type sbCombinedEntrant struct {
	email string
	name  string
	team  string

	pickemLabel         string
	pickemRank          int
	pickemScore         float64
	pickemWeeksLabel    string
	pickemWeeksScore    float64
	pickemWinsLabel     string
	pickemWinsScore     float64
	fantasyRegLabel     string
	fantasyRegRank      int
	fantasyRegScore     float64
	fantasyPlayoffLabel string
	fantasyPlayoffRank  int
	fantasyPlayoffScore float64
	dfsLabel            string
	dfsRank             int
	dfsScore            float64

	combinedScore float64
	floor         int
	allocated     int
}

func (s *Service) collectSBEntrants(state PersistedState) map[string]Member {
	entrants := make(map[string]Member, len(state.Members)+4)
	for key, m := range state.Members {
		email := canonicalSBEmail(m.Email)
		if email == "" {
			email = canonicalSBEmail(key)
		}
		if email == "" {
			continue
		}
		if existing, exists := entrants[email]; !exists || (existing.TeamID == "" && m.TeamID != "") {
			m.Email = email
			entrants[email] = m
		}
	}
	for raw := range state.Pickems {
		email := canonicalSBEmail(raw)
		if email == "" {
			continue
		}
		if _, exists := entrants[email]; !exists {
			entrants[email] = Member{Email: email}
		}
	}
	for _, byOwner := range state.PlayoffDFSEntries {
		for raw, entry := range byOwner {
			email := canonicalSBEmail(raw)
			if email == "" {
				email = canonicalSBEmail(entry.Email)
			}
			if email == "" {
				continue
			}
			if _, exists := entrants[email]; !exists {
				entrants[email] = Member{Email: email}
			}
		}
	}
	return entrants
}

func (s *Service) computeSuperBowlAllocations(r *http.Request, state PersistedState, now time.Time) ([]sbCombinedEntrant, map[string]int) {
	members := s.collectSBEntrants(state)
	emails := make([]string, 0, len(members))
	for email := range members {
		emails = append(emails, email)
	}
	sort.Strings(emails)
	if len(emails) == 0 {
		return nil, map[string]int{}
	}

	// 1. Combined Pick'em (Regular Season Weeks 1-18 + Playoff Pick'em Weeks 19-22):
	// Pick'em Weeks Won is weighted 20% (primary criteria) and Pick'em Total Wins is weighted 5% (tiebreak).
	allPickemGames := s.pickemSchedule()
	regGames := pickemRegularSeasonGames(allPickemGames)
	playoffGames := pickemPlayoffGames(allPickemGames)
	_, regPickemStandings := s.pickemSeasonHighlights(state, regGames, now)
	_, playoffPickemStandings := s.pickemPlayoffHighlights(state, playoffGames, now)
	weeksWonByEmail := make(map[string]int, len(emails))
	for rawOwner, st := range regPickemStandings {
		weeksWonByEmail[canonicalSBEmail(rawOwner)] += st.weeksWon
	}
	for rawOwner, st := range playoffPickemStandings {
		weeksWonByEmail[canonicalSBEmail(rawOwner)] += st.weeksWon
	}

	type pickemStat struct {
		weeksWon     int
		wins         int
		losses       int
		playoffWins  int
		participated bool
	}
	pickemStats := make(map[string]pickemStat, len(emails))
	var pickemOrdered []string
	for _, email := range emails {
		picks := state.Pickems[email]
		if len(picks) == 0 {
			continue
		}
		regEntered := effectivePickemEnteredAt(state, email, regGames)
		playEntered := effectivePlayoffPickemEnteredAt(state, email, playoffGames)
		regRec := tallyPicks(regGames, state.PickemMarkets, picks, regEntered, now)
		playRec := tallyPicks(playoffGames, state.PickemMarkets, picks, playEntered, now)
		if !regRec.Participated && !playRec.Participated {
			continue
		}
		totalWins := regRec.Wins + playRec.Wins
		totalLosses := regRec.Losses + playRec.Losses
		pickemStats[email] = pickemStat{
			weeksWon:     weeksWonByEmail[email],
			wins:         totalWins,
			losses:       totalLosses,
			playoffWins:  playRec.Wins,
			participated: true,
		}
		pickemOrdered = append(pickemOrdered, email)
	}

	// 1a. Pick'em Weeks Won (20%) — primary criterion.
	pickemWeeksOrder := append([]string(nil), pickemOrdered...)
	sort.Slice(pickemWeeksOrder, func(i, j int) bool {
		a, b := pickemStats[pickemWeeksOrder[i]], pickemStats[pickemWeeksOrder[j]]
		if a.weeksWon != b.weeksWon {
			return a.weeksWon > b.weeksWon
		}
		return pickemWeeksOrder[i] < pickemWeeksOrder[j]
	})
	pickemWeeksRanks := make(map[string]int, len(pickemWeeksOrder))
	for i, email := range pickemWeeksOrder {
		if i > 0 && pickemStats[pickemWeeksOrder[i-1]].weeksWon == pickemStats[email].weeksWon {
			pickemWeeksRanks[email] = pickemWeeksRanks[pickemWeeksOrder[i-1]]
			continue
		}
		pickemWeeksRanks[email] = i + 1
	}
	pickemWeeksScores := sbPillarScoresFromRanks(pickemWeeksRanks)

	// 1b. Pick'em Total Wins (5%) — tiebreaker criterion.
	sort.Slice(pickemOrdered, func(i, j int) bool {
		a, b := pickemStats[pickemOrdered[i]], pickemStats[pickemOrdered[j]]
		if a.wins != b.wins {
			return a.wins > b.wins
		}
		at, bt := a.wins+a.losses, b.wins+b.losses
		left, right := a.wins*bt, b.wins*at
		if left != right {
			return left > right
		}
		if a.playoffWins != b.playoffWins {
			return a.playoffWins > b.playoffWins
		}
		return pickemOrdered[i] < pickemOrdered[j]
	})
	pickemWinsRanks := make(map[string]int, len(pickemOrdered))
	for i, email := range pickemOrdered {
		if i > 0 {
			prev := pickemStats[pickemOrdered[i-1]]
			cur := pickemStats[email]
			pt, ct := prev.wins+prev.losses, cur.wins+cur.losses
			if prev.wins == cur.wins && prev.wins*ct == cur.wins*pt && prev.playoffWins == cur.playoffWins {
				pickemWinsRanks[email] = pickemWinsRanks[pickemOrdered[i-1]]
				continue
			}
		}
		pickemWinsRanks[email] = i + 1
	}
	pickemWinsScores := sbPillarScoresFromRanks(pickemWinsRanks)

	// 2. Fantasy Regular Season.
	fantasyRegRanks := make(map[string]int, len(emails))
	fantasyRegLabel := make(map[string]string, len(emails))
	if state.Schedule != nil && len(state.Schedule.Weeks) > 0 {
		hasFinal := false
		for _, wk := range state.Schedule.Weeks {
			if scheduleWeekIsFinal(wk) {
				hasFinal = true
				break
			}
		}
		if hasFinal {
			teamIDs := make([]string, 0, len(s.Teams()))
			for _, t := range s.Teams() {
				teamIDs = append(teamIDs, t.ID)
			}
			standings := ComputeStandings(*state.Schedule, teamIDs, TiebreakInputs{SeasonSeed: state.Schedule.Seed})
			teamStanding := make(map[string]Standing, len(standings))
			teamRank := make(map[string]int, len(standings))
			for idx, st := range standings {
				teamStanding[st.TeamID] = st
				teamRank[st.TeamID] = idx + 1
			}
			for _, email := range emails {
				teamID := members[email].TeamID
				if st, ok := teamStanding[teamID]; ok {
					fantasyRegRanks[email] = teamRank[teamID]
					fantasyRegLabel[email] = fmt.Sprintf("#%d (%d-%d)", teamRank[teamID], st.Wins, st.Losses)
				}
			}
		}
	}
	fantasyRegScores := sbPillarScoresFromRanks(fantasyRegRanks)

	// 3. Fantasy Playoffs (published bracket + Best of the Worst + consolation/toilet).
	fantasyPlayoffRanks, fantasyPlayoffLabels := s.computeFantasyPlayoffMemberRanks(state, members, emails, fantasyRegRanks)
	fantasyPlayoffScores := sbPillarScoresFromRanks(fantasyPlayoffRanks)

	// 4. Playoff Blitz (DFS Playoffs).
	dfsRanks := make(map[string]int, len(emails))
	dfsLabels := make(map[string]string, len(emails))
	dfsCtx := s.playoffDFSContextFor(r, state)
	dfsComputed := s.playoffDFSComputeStandings(dfsCtx, "")
	dfsShared := playoffDFSSharedRanks(dfsComputed)
	dfsByEmail := make(map[string]struct {
		rank  int
		total float64
	}, len(dfsComputed))
	for i, st := range dfsComputed {
		email := canonicalSBEmail(st.email)
		if _, exists := dfsByEmail[email]; !exists {
			dfsByEmail[email] = struct {
				rank  int
				total float64
			}{rank: dfsShared[i], total: st.total}
		}
	}
	for _, email := range emails {
		if st, ok := dfsByEmail[email]; ok {
			dfsRanks[email] = st.rank
			dfsLabels[email] = fmt.Sprintf("#%d (%.1f)", st.rank, st.total)
		}
	}
	dfsScores := sbPillarScoresFromRanks(dfsRanks)

	list := make([]sbCombinedEntrant, 0, len(emails))
	for _, email := range emails {
		m := members[email]
		name := s.pickemDisplayName(m, email)
		teamAbbr := ""
		if m.TeamID != "" {
			teamAbbr = s.teamView(state, m.TeamID).Abbreviation
		}
		pWeeksLabel := "—"
		pWinsLabel := "—"
		pLabel := "—"
		if ps, ok := pickemStats[email]; ok {
			pWeeksLabel = CountNoun(ps.weeksWon, "wk")
			pWinsLabel = fmt.Sprintf("%d-%d", ps.wins, ps.losses)
			pLabel = fmt.Sprintf("%d wk · %d-%d", ps.weeksWon, ps.wins, ps.losses)
		}
		frLabel := "—"
		if lbl, ok := fantasyRegLabel[email]; ok {
			frLabel = lbl
		}
		fpLabel := "—"
		if lbl, ok := fantasyPlayoffLabels[email]; ok {
			fpLabel = lbl
		}
		dLabel := "—"
		if lbl, ok := dfsLabels[email]; ok {
			dLabel = lbl
		}
		pWeeksScore := pickemWeeksScores[email]
		pWinsScore := pickemWinsScores[email]
		pScore := 0.80*pWeeksScore + 0.20*pWinsScore
		frScore := fantasyRegScores[email]
		fpScore := fantasyPlayoffScores[email]
		dScore := dfsScores[email]
		combined := 0.20*pWeeksScore + 0.05*pWinsScore + 0.25*frScore + 0.25*fpScore + 0.25*dScore
		list = append(list, sbCombinedEntrant{
			email:               email,
			name:                name,
			team:                teamAbbr,
			pickemLabel:         pLabel,
			pickemRank:          pickemWeeksRanks[email],
			pickemScore:         pScore,
			pickemWeeksLabel:    pWeeksLabel,
			pickemWeeksScore:    pWeeksScore,
			pickemWinsLabel:     pWinsLabel,
			pickemWinsScore:     pWinsScore,
			fantasyRegLabel:     frLabel,
			fantasyRegRank:      fantasyRegRanks[email],
			fantasyRegScore:     frScore,
			fantasyPlayoffLabel: fpLabel,
			fantasyPlayoffRank:  fantasyPlayoffRanks[email],
			fantasyPlayoffScore: fpScore,
			dfsLabel:            dLabel,
			dfsRank:             dfsRanks[email],
			dfsScore:            dScore,
			combinedScore:       combined,
		})
	}

	// Sort by combined score desc, then Pick'em + Fantasy Reg tiebreak, then email asc.
	sort.Slice(list, func(i, j int) bool {
		if math.Abs(list[i].combinedScore-list[j].combinedScore) > 1e-9 {
			return list[i].combinedScore > list[j].combinedScore
		}
		return list[i].email < list[j].email
	})

	// Distribute 100 squares with a small guaranteed floor using Hamilton / largest remainder.
	n := len(list)
	floor := superBowlDefaultFloor
	if n > 0 && floor*n > superBowlTotalSquares {
		floor = superBowlTotalSquares / n
	}
	remaining := superBowlTotalSquares - floor*n
	var totalWeight float64
	for i := range list {
		list[i].floor = floor
		list[i].allocated = floor
		totalWeight += list[i].combinedScore
	}

	if remaining > 0 {
		if totalWeight <= 0 {
			base := remaining / n
			extra := remaining % n
			for i := range list {
				list[i].allocated += base
				if i < extra {
					list[i].allocated++
				}
			}
		} else {
			type remItem struct {
				idx  int
				frac float64
			}
			rems := make([]remItem, n)
			used := 0
			for i := range list {
				exact := float64(remaining) * list[i].combinedScore / totalWeight
				whole := int(math.Floor(exact))
				list[i].allocated += whole
				used += whole
				rems[i] = remItem{idx: i, frac: exact - float64(whole)}
			}
			left := remaining - used
			sort.Slice(rems, func(i, j int) bool {
				if math.Abs(rems[i].frac-rems[j].frac) > 1e-12 {
					return rems[i].frac > rems[j].frac
				}
				li, lj := list[rems[i].idx], list[rems[j].idx]
				if math.Abs(li.combinedScore-lj.combinedScore) > 1e-9 {
					return li.combinedScore > lj.combinedScore
				}
				return li.email < lj.email
			})
			for i := 0; i < left && i < len(rems); i++ {
				list[rems[i].idx].allocated++
			}
		}
	}

	allocMap := make(map[string]int, len(list))
	for _, entry := range list {
		allocMap[entry.email] = entry.allocated
	}
	return list, allocMap
}

func (s *Service) computeFantasyPlayoffMemberRanks(state PersistedState, members map[string]Member, emails []string, fantasyRegRanks map[string]int) (map[string]int, map[string]string) {
	ranks := make(map[string]int, len(emails))
	labels := make(map[string]string, len(emails))
	if !postseasonPublished(state.Playoffs) {
		return ranks, labels
	}
	p := state.Playoffs
	seedByTeam := make(map[string]int, len(p.Seeds))
	for _, seed := range p.Seeds {
		seedByTeam[seed.TeamID] = seed.Seed
	}
	bowRankByTeam := make(map[string]int)
	if p.BestOfWorst != nil {
		for _, st := range p.BestOfWorst.Standings {
			bowRankByTeam[st.TeamID] = st.Rank
		}
	}
	type teamPlayoffKey struct {
		teamID       string
		tier         int // higher is better
		maxRound     int
		wonLastRound bool
		bowRank      int // lower is better (1 = best among BoW)
		seed         int // lower is better (0 = non-qualifier)
		regRank      int // lower is better
		label        string
	}
	maxRoundByTeam := make(map[string]int)
	wonRoundByTeam := make(map[string]int)
	consolWinner := p.ConsolationWinnerTeamID
	toiletWinner := p.ToiletTeamID
	for _, m := range p.Matchups {
		if m.Bracket == "" || m.Bracket == "championship" {
			if m.HomeTeamID != "" && m.Round > maxRoundByTeam[m.HomeTeamID] {
				maxRoundByTeam[m.HomeTeamID] = m.Round
			}
			if m.AwayTeamID != "" && m.Round > maxRoundByTeam[m.AwayTeamID] {
				maxRoundByTeam[m.AwayTeamID] = m.Round
			}
			if m.Final && m.WinnerTeamID != "" && m.Round > wonRoundByTeam[m.WinnerTeamID] {
				wonRoundByTeam[m.WinnerTeamID] = m.Round
			}
		}
	}

	teams := s.Teams()
	regByTeam := make(map[string]int)
	for _, email := range emails {
		if tid := members[email].TeamID; tid != "" && fantasyRegRanks[email] > 0 {
			regByTeam[tid] = fantasyRegRanks[email]
		}
	}

	teamKeys := make([]teamPlayoffKey, 0, len(teams))
	for _, tm := range teams {
		tid := tm.ID
		seed := seedByTeam[tid]
		key := teamPlayoffKey{
			teamID:   tid,
			maxRound: maxRoundByTeam[tid],
			bowRank:  bowRankByTeam[tid],
			seed:     seed,
			regRank:  regByTeam[tid],
		}
		if key.bowRank == 0 {
			key.bowRank = 999
		}
		if key.regRank == 0 {
			key.regRank = 999
		}
		switch {
		case p.ChampionTeamID != "" && tid == p.ChampionTeamID:
			key.tier = 100
			key.label = "Champion"
		case p.RunnerUpTeamID != "" && tid == p.RunnerUpTeamID:
			key.tier = 90
			key.label = "Runner-up"
		case p.ThirdPlaceTeamID != "" && tid == p.ThirdPlaceTeamID:
			key.tier = 80
			key.label = "3rd Place"
		case seed > 0:
			key.tier = 40 + key.maxRound*10
			if wonRoundByTeam[tid] >= key.maxRound && key.maxRound > 0 {
				key.tier += 5
				key.wonLastRound = true
			}
			switch {
			case key.bowRank < 999 && p.BestOfWorst != nil && p.BestOfWorst.Mode == "round1-losers":
				key.label = fmt.Sprintf("BoW #%d", key.bowRank)
			case p.BestOfWorstWinnerTeamID == tid:
				key.tier = 55
				key.label = "BoW Winner"
			default:
				key.label = fmt.Sprintf("Seed #%d · R%d", seed, max(1, key.maxRound))
			}
		case tid == consolWinner:
			key.tier = 25
			key.label = "Consolation W"
		case tid == toiletWinner:
			key.tier = 20
			key.label = "Toilet Bowl"
		case key.bowRank < 999:
			key.tier = 15
			key.label = fmt.Sprintf("BoW #%d", key.bowRank)
		default:
			key.tier = 10
			key.label = "Missed Playoffs"
		}
		teamKeys = append(teamKeys, key)
	}

	sort.Slice(teamKeys, func(i, j int) bool {
		a, b := teamKeys[i], teamKeys[j]
		if a.tier != b.tier {
			return a.tier > b.tier
		}
		if a.bowRank != b.bowRank {
			return a.bowRank < b.bowRank
		}
		if a.seed != b.seed && a.seed > 0 && b.seed > 0 {
			return a.seed < b.seed
		}
		if a.regRank != b.regRank {
			return a.regRank < b.regRank
		}
		return a.teamID < b.teamID
	})

	teamRank := make(map[string]int, len(teamKeys))
	teamLbl := make(map[string]string, len(teamKeys))
	for idx, k := range teamKeys {
		if idx > 0 {
			prev := teamKeys[idx-1]
			if prev.tier == k.tier && prev.bowRank == k.bowRank && prev.maxRound == k.maxRound && prev.wonLastRound == k.wonLastRound {
				// Distinct seeds inside the same unfinished round still tie fairly until decided.
				teamRank[k.teamID] = teamRank[prev.teamID]
				teamLbl[k.teamID] = k.label
				continue
			}
		}
		teamRank[k.teamID] = idx + 1
		teamLbl[k.teamID] = k.label
	}
	for _, email := range emails {
		tid := members[email].TeamID
		if tid == "" {
			continue
		}
		if r, ok := teamRank[tid]; ok {
			ranks[email] = r
			lbl := teamLbl[tid]
			prefix := fmt.Sprintf("#%d · ", r)
			if strings.HasPrefix(lbl, "Seed ") {
				// Avoid redundant "#1 · Seed #1 · R1"; display "#1 · R1".
				if _, rest, cut := strings.Cut(lbl, " · "); cut {
					lbl = rest
				}
			}
			labels[email] = prefix + lbl
		}
	}
	return ranks, labels
}

func (s *Service) resolveSuperBowlTeamsAndScores(sb *SuperBowlKnockoutState) (awayTeam, homeTeam string, scores map[string]SuperBowlQuarterScore) {
	awayTeam, homeTeam = "AFC", "NFC"
	scores = make(map[string]SuperBowlQuarterScore, 4)
	if sb != nil {
		if strings.TrimSpace(sb.AwayTeam) != "" {
			awayTeam = strings.ToUpper(strings.TrimSpace(sb.AwayTeam))
		}
		if strings.TrimSpace(sb.HomeTeam) != "" {
			homeTeam = strings.ToUpper(strings.TrimSpace(sb.HomeTeam))
		}
		for k, v := range sb.QuarterScores {
			scores[k] = v
		}
	}
	for _, game := range s.pickemSchedule() {
		if strings.EqualFold(strings.TrimSpace(game.GameType), "SB") || game.Week == 22 {
			if sb == nil || strings.TrimSpace(sb.AwayTeam) == "" {
				awayTeam = game.Away
			}
			if sb == nil || strings.TrimSpace(sb.HomeTeam) == "" {
				homeTeam = game.Home
			}
			if game.Final && game.ScoresPresent && !scores["final"].Set {
				scores["final"] = SuperBowlQuarterScore{
					Away: game.AwayScore,
					Home: game.HomeScore,
					Set:  true,
				}
			}
			break
		}
	}
	return awayTeam, homeTeam, scores
}

func sbCryptoPerm10() ([]int, int64, error) {
	var buf [8]byte
	if _, err := crand.Read(buf[:]); err != nil {
		return nil, 0, fmt.Errorf("draw random digits: %w", err)
	}
	seed := int64(binary.LittleEndian.Uint64(buf[:]) & ((1 << 62) - 1))
	if seed == 0 {
		seed = 1
	}
	rng := mrand.New(mrand.NewPCG(binary.LittleEndian.Uint64(buf[:]), uint64(seed)))
	perm := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	rng.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
	return perm, seed, nil
}

func sbRandomPerm(n int) ([]int, error) {
	var buf [16]byte
	if _, err := crand.Read(buf[:]); err != nil {
		return nil, fmt.Errorf("random draw: %w", err)
	}
	rng := mrand.New(mrand.NewPCG(binary.LittleEndian.Uint64(buf[:8]), binary.LittleEndian.Uint64(buf[8:])))
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = i
	}
	rng.Shuffle(n, func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out, nil
}

func sbWinningCellIndex(awayDigits, homeDigits []int, score SuperBowlQuarterScore) (int, bool) {
	if !score.Set || len(awayDigits) != 10 || len(homeDigits) != 10 {
		return -1, false
	}
	ad := ((score.Away % 10) + 10) % 10
	hd := ((score.Home % 10) + 10) % 10
	col, row := -1, -1
	for c, d := range awayDigits {
		if d == ad {
			col = c
			break
		}
	}
	for r, d := range homeDigits {
		if d == hd {
			row = r
			break
		}
	}
	if row < 0 || col < 0 {
		return -1, false
	}
	return row*10 + col, true
}

func (s *Service) effectiveSBAllocations(r *http.Request, state PersistedState, now time.Time) ([]sbCombinedEntrant, map[string]int) {
	computed, allocMap := s.computeSuperBowlAllocations(r, state, now)
	if state.SuperBowlKnockout != nil && state.SuperBowlKnockout.Status != "" && state.SuperBowlKnockout.Status != SuperBowlStatusPreview && len(state.SuperBowlKnockout.FrozenAllocations) > 0 {
		frozen := make(map[string]int, len(state.SuperBowlKnockout.FrozenAllocations))
		for k, v := range state.SuperBowlKnockout.FrozenAllocations {
			frozen[canonicalSBEmail(k)] = v
		}
		for i := range computed {
			if q, ok := frozen[computed[i].email]; ok {
				computed[i].allocated = q
			} else {
				computed[i].allocated = 0
			}
		}
		return computed, frozen
	}
	return computed, allocMap
}

// SuperBowlKnockoutData builds the strictly read-only projection for /superbowl.
func (s *Service) SuperBowlKnockoutData(r *http.Request) map[string]any {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	now := s.clock()
	state := s.store.Snapshot()
	viewer := s.viewerForSnapshot(r, state)
	viewerKey, _ := s.pickemViewerKeyForState(r, state)

	sb := state.SuperBowlKnockout
	status := SuperBowlStatusPreview
	if sb != nil && sb.Status != "" {
		status = sb.Status
	}
	awayTeam, homeTeam, scores := s.resolveSuperBowlTeamsAndScores(sb)
	if status == SuperBowlStatusLocked && scores["final"].Set {
		status = SuperBowlStatusFinal
	}

	entrants, allocMap := s.effectiveSBAllocations(r, state, now)
	squares := map[string]string{}
	if sb != nil {
		for cellKey, owner := range sb.Squares {
			if c := canonicalSBEmail(owner); c != "" {
				squares[cellKey] = c
			}
		}
	}
	claimedCountByOwner := make(map[string]int, len(allocMap))
	for _, owner := range squares {
		claimedCountByOwner[owner]++
	}

	var awayDigits, homeDigits []int
	digitsLocked := false
	if sb != nil && len(sb.AwayDigits) == 10 && len(sb.HomeDigits) == 10 {
		awayDigits = sb.AwayDigits
		homeDigits = sb.HomeDigits
		digitsLocked = true
	}

	// Build winner cards and cell winner badges.
	quarterOrder := []struct {
		key   string
		label string
		short string
	}{
		{"q1", "1st Quarter", "Q1"},
		{"q2", "Halftime", "H"},
		{"q3", "3rd Quarter", "Q3"},
		{"final", "Final Score", "F"},
	}
	cellWinners := make(map[int][]string)
	winnerCards := make([]SuperBowlWinnerCard, 0, len(quarterOrder))
	memberLookup := make(map[string]sbCombinedEntrant, len(entrants))
	for _, e := range entrants {
		memberLookup[e.email] = e
	}
	for _, q := range quarterOrder {
		sc := scores[q.key]
		card := SuperBowlWinnerCard{
			Key:         q.key,
			Label:       q.label,
			HasScore:    sc.Set,
			SquareIndex: -1,
			CellText:    "—",
			WinnerName:  "Awaiting lock & score",
			ScoreText:   "—",
			DigitText:   "—",
		}
		if sc.Set {
			card.ScoreText = fmt.Sprintf("%s %d · %s %d", awayTeam, sc.Away, homeTeam, sc.Home)
			card.DigitText = fmt.Sprintf("%s %d / %s %d", awayTeam, ((sc.Away%10)+10)%10, homeTeam, ((sc.Home%10)+10)%10)
		}
		if idx, ok := sbWinningCellIndex(awayDigits, homeDigits, sc); ok {
			card.SquareIndex = idx
			card.CellText = fmt.Sprintf("#%02d", idx)
			ownerEmail := squares[strconv.Itoa(idx)]
			if ownerEmail != "" {
				card.Awarded = true
				if e, found := memberLookup[ownerEmail]; found {
					card.WinnerName = e.name
					card.WinnerTeam = e.team
				} else {
					m, _ := memberByEmail(state.Members, ownerEmail)
					card.WinnerName = s.pickemDisplayName(m, ownerEmail)
				}
				cellWinners[idx] = append(cellWinners[idx], q.short)
			} else {
				card.WinnerName = "Unclaimed square"
			}
		} else if digitsLocked && !sc.Set {
			card.WinnerName = "Awaiting score"
		}
		winnerCards = append(winnerCards, card)
	}

	viewerAllocated := allocMap[viewerKey]
	viewerClaimed := claimedCountByOwner[viewerKey]
	viewerRemaining := viewerAllocated - viewerClaimed
	if viewerRemaining < 0 {
		viewerRemaining = 0
	}

	canInteract := status == SuperBowlStatusOpen && viewerKey != ""
	awayAxis := make([]SuperBowlAxisDigit, 10)
	for c := 0; c < 10; c++ {
		lbl := "?"
		if digitsLocked {
			lbl = strconv.Itoa(awayDigits[c])
		}
		awayAxis[c] = SuperBowlAxisDigit{Index: c, Label: lbl}
	}

	gridRows := make([]SuperBowlGridRow, 10)
	for row := 0; row < 10; row++ {
		homeLbl := "?"
		if digitsLocked {
			homeLbl = strconv.Itoa(homeDigits[row])
		}
		cells := make([]SuperBowlSquareCell, 10)
		for col := 0; col < 10; col++ {
			idx := row*10 + col
			cellKey := strconv.Itoa(idx)
			ownerEmail := squares[cellKey]
			claimed := ownerEmail != ""
			ownerName, initials, ownerTeam := "", "", ""
			if claimed {
				if e, ok := memberLookup[ownerEmail]; ok {
					ownerName = e.name
					ownerTeam = e.team
				} else {
					m, _ := memberByEmail(state.Members, ownerEmail)
					ownerName = s.pickemDisplayName(m, ownerEmail)
				}
				initials = sbInitials(ownerName, ownerEmail)
			}
			isViewer := viewerKey != "" && ownerEmail == viewerKey
			winTags := cellWinners[idx]
			cells[col] = SuperBowlSquareCell{
				Index:         idx,
				CellKey:       cellKey,
				Row:           row,
				Col:           col,
				OwnerEmail:    ownerEmail,
				OwnerName:     ownerName,
				OwnerInitials: initials,
				OwnerTeam:     ownerTeam,
				HasOwnerTeam:  ownerTeam != "",
				Claimed:       claimed,
				IsViewer:      isViewer,
				CanClaim:      canInteract && !claimed && viewerRemaining > 0,
				CanRelease:    canInteract && isViewer,
				WinnerLabel:   strings.Join(winTags, "·"),
				IsWinner:      len(winTags) > 0,
			}
		}
		gridRows[row] = SuperBowlGridRow{Row: row, HomeDigit: homeLbl, Cells: cells}
	}

	allocRows := make([]SuperBowlAllocationRow, 0, len(entrants))
	for i, e := range entrants {
		claimed := claimedCountByOwner[e.email]
		rem := e.allocated - claimed
		if rem < 0 {
			rem = 0
		}
		allocRows = append(allocRows, SuperBowlAllocationRow{
			Rank:                fmt.Sprintf("%02d", i+1),
			Email:               e.email,
			Name:                e.name,
			Team:                e.team,
			HasTeam:             e.team != "",
			IsViewer:            viewerKey != "" && e.email == viewerKey,
			PickemLabel:         e.pickemLabel,
			PickemScore:         fmt.Sprintf("%.1f", e.pickemScore),
			PickemWeeksLabel:    e.pickemWeeksLabel,
			PickemWeeksScore:    fmt.Sprintf("%.1f", e.pickemWeeksScore),
			PickemWinsLabel:     e.pickemWinsLabel,
			PickemWinsScore:     fmt.Sprintf("%.1f", e.pickemWinsScore),
			FantasyRegLabel:     e.fantasyRegLabel,
			FantasyRegScore:     fmt.Sprintf("%.1f", e.fantasyRegScore),
			FantasyPlayoffLabel: e.fantasyPlayoffLabel,
			FantasyPlayoffScore: fmt.Sprintf("%.1f", e.fantasyPlayoffScore),
			DFSLabel:            e.dfsLabel,
			DFSScore:            fmt.Sprintf("%.1f", e.dfsScore),
			CombinedScore:       fmt.Sprintf("%.1f", e.combinedScore),
			Floor:               e.floor,
			Allocated:           e.allocated,
			Claimed:             claimed,
			Remaining:           rem,
		})
	}

	statusLabel := "PREVIEW · STANDINGS LIVE"
	statusNote := "Square shares update live across Pick'em Weeks Won (20%), Pick'em Total Wins (5%), Fantasy Reg (25%), Fantasy Playoffs (25%), and Playoff Blitz (25%). Commissioner opens claiming once the Super Bowl field is set."
	switch status {
	case SuperBowlStatusOpen:
		statusLabel = "OPEN FOR SQUARE PICKS"
		statusNote = fmt.Sprintf("%d of 100 squares claimed. Pick any open squares up to your allocation before digits lock at kickoff.", len(squares))
	case SuperBowlStatusLocked:
		statusLabel = "DIGITS LOCKED · IN PLAY"
		statusNote = "All 100 squares are claimed and 0–9 row/column digits are locked for Super Bowl quarters."
	case SuperBowlStatusFinal:
		statusLabel = "FINAL · SETTLED"
		statusNote = "Super Bowl quarter and final winners are settled on the permanent board."
	}

	q1, q2, q3, qf := scores["q1"], scores["q2"], scores["q3"], scores["final"]
	scoreInput := func(v int, set bool) string {
		if !set {
			return ""
		}
		return strconv.Itoa(v)
	}

	return map[string]any{
		"viewer":             viewer,
		"public_entry":       s.publicEntryDataForViewerState(r, viewer, state),
		"can_pick":           viewerKey != "",
		"status":             status,
		"status_label":       statusLabel,
		"status_note":        statusNote,
		"is_preview":         status == SuperBowlStatusPreview,
		"is_open":            status == SuperBowlStatusOpen,
		"is_locked":          status == SuperBowlStatusLocked || status == SuperBowlStatusFinal,
		"is_final":           status == SuperBowlStatusFinal,
		"digits_locked":      digitsLocked,
		"away_team":          awayTeam,
		"home_team":          homeTeam,
		"away_digits":        awayAxis,
		"grid_rows":          gridRows,
		"winner_cards":       winnerCards,
		"allocations":        allocRows,
		"allocations_empty":  len(allocRows) == 0,
		"claimed_total":      len(squares),
		"unclaimed_total":    100 - len(squares),
		"viewer_allocated":   viewerAllocated,
		"viewer_claimed":     viewerClaimed,
		"viewer_remaining":   viewerRemaining,
		"can_autopick":       canInteract && viewerRemaining > 0,
		"q1_away":            scoreInput(q1.Away, q1.Set),
		"q1_home":            scoreInput(q1.Home, q1.Set),
		"q2_away":            scoreInput(q2.Away, q2.Set),
		"q2_home":            scoreInput(q2.Home, q2.Set),
		"q3_away":            scoreInput(q3.Away, q3.Set),
		"q3_home":            scoreInput(q3.Home, q3.Set),
		"final_away":         scoreInput(qf.Away, qf.Set),
		"final_home":         scoreInput(qf.Home, qf.Set),
		"reset_confirmation": SuperBowlResetConfirmation,
		"league":             s.leagueMapForSnapshot(r, state),
	}
}

// SuperBowlClaimSquare claims an open square or releases the viewer's own square.
func (s *Service) SuperBowlClaimSquare(r *http.Request, cell int, release bool) error {
	owner, err := s.pickemOwner(r)
	if err != nil {
		return err
	}
	if cell < 0 || cell >= superBowlTotalSquares {
		return fmt.Errorf("square must be between 0 and 99")
	}
	now := s.clock()
	cellKey := strconv.Itoa(cell)
	owner = canonicalSBEmail(owner)
	return s.store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		if sb.Status != SuperBowlStatusOpen {
			return fmt.Errorf("the Super Bowl Knockout board is not open for picks")
		}
		current := canonicalSBEmail(sb.Squares[cellKey])
		if release {
			if current != owner {
				return fmt.Errorf("you can only release your own square")
			}
			delete(sb.Squares, cellKey)
			return nil
		}
		if current != "" {
			return fmt.Errorf("square #%02d is already claimed", cell)
		}
		quota := sb.FrozenAllocations[owner]
		if quota <= 0 {
			return fmt.Errorf("you do not have any allocated squares on this board")
		}
		claimed := 0
		for _, o := range sb.Squares {
			if canonicalSBEmail(o) == owner {
				claimed++
			}
		}
		if claimed >= quota {
			return fmt.Errorf("all %d of your allocated squares are already claimed", quota)
		}
		sb.Squares[cellKey] = owner
		return nil
	})
}

// SuperBowlAutoPick fills all of the viewer's remaining square quota randomly.
func (s *Service) SuperBowlAutoPick(r *http.Request) (int, error) {
	owner, err := s.pickemOwner(r)
	if err != nil {
		return 0, err
	}
	now := s.clock()
	owner = canonicalSBEmail(owner)
	perm, err := sbRandomPerm(superBowlTotalSquares)
	if err != nil {
		return 0, err
	}
	added := 0
	if err := s.store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		if sb.Status != SuperBowlStatusOpen {
			return fmt.Errorf("the Super Bowl Knockout board is not open for picks")
		}
		quota := sb.FrozenAllocations[owner]
		claimed := 0
		for _, o := range sb.Squares {
			if canonicalSBEmail(o) == owner {
				claimed++
			}
		}
		need := quota - claimed
		if need <= 0 {
			return fmt.Errorf("all %d of your allocated squares are already claimed", quota)
		}
		for _, cell := range perm {
			if added >= need {
				break
			}
			cellKey := strconv.Itoa(cell)
			if canonicalSBEmail(sb.Squares[cellKey]) == "" {
				sb.Squares[cellKey] = owner
				added++
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return added, nil
}

// SuperBowlOpenBoard freezes the 4-contest 100-square allocations and opens claiming.
func (s *Service) SuperBowlOpenBoard(r *http.Request, awayTeam, homeTeam string, refreshAllocations bool) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	now := s.clock()
	state := s.store.Snapshot()
	_, allocMap := s.computeSuperBowlAllocations(r, state, now)
	if len(allocMap) == 0 {
		return fmt.Errorf("at least one league member is required to open the Super Bowl board")
	}
	awayTeam = strings.ToUpper(strings.TrimSpace(awayTeam))
	homeTeam = strings.ToUpper(strings.TrimSpace(homeTeam))
	return s.store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		if sb.Status == SuperBowlStatusLocked || sb.Status == SuperBowlStatusFinal {
			return fmt.Errorf("reset the board before re-opening a locked Super Bowl board")
		}
		if len(sb.FrozenAllocations) == 0 || refreshAllocations {
			sb.FrozenAllocations = allocMap
			// If refreshing allocations shrank anyone's quota, trim excess squares safely.
			counts := make(map[string]int)
			keys := make([]string, 0, len(sb.Squares))
			for k := range sb.Squares {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				o := canonicalSBEmail(sb.Squares[k])
				if o == "" || counts[o] >= sb.FrozenAllocations[o] {
					delete(sb.Squares, k)
					continue
				}
				counts[o]++
			}
		}
		if awayTeam != "" {
			sb.AwayTeam = awayTeam
		}
		if homeTeam != "" {
			sb.HomeTeam = homeTeam
		}
		sb.Status = SuperBowlStatusOpen
		if sb.OpenedAt.IsZero() {
			sb.OpenedAt = now.UTC()
		}
		return nil
	})
}

// SuperBowlLockBoard auto-fills unclaimed squares up to each member's quota,
// draws random 0-9 row/column digits, and locks the board.
func (s *Service) SuperBowlLockBoard(r *http.Request, awayTeam, homeTeam string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	now := s.clock()
	state := s.store.Snapshot()
	_, fallbackAlloc := s.computeSuperBowlAllocations(r, state, now)
	awayPerm, seedA, err := sbCryptoPerm10()
	if err != nil {
		return err
	}
	homePerm, _, err := sbCryptoPerm10()
	if err != nil {
		return err
	}
	cellPerm, err := sbRandomPerm(superBowlTotalSquares)
	if err != nil {
		return err
	}
	awayTeam = strings.ToUpper(strings.TrimSpace(awayTeam))
	homeTeam = strings.ToUpper(strings.TrimSpace(homeTeam))
	return s.store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		if sb.Status == SuperBowlStatusLocked || sb.Status == SuperBowlStatusFinal {
			return fmt.Errorf("Super Bowl digits are already locked")
		}
		if len(sb.FrozenAllocations) == 0 {
			sb.FrozenAllocations = fallbackAlloc
		}
		claimed := make(map[string]int, len(sb.FrozenAllocations))
		for _, o := range sb.Squares {
			if c := canonicalSBEmail(o); c != "" {
				claimed[c]++
			}
		}
		owners := make([]string, 0, len(sb.FrozenAllocations))
		for o := range sb.FrozenAllocations {
			owners = append(owners, o)
		}
		sort.Strings(owners)
		var fillQueue []string
		for _, o := range owners {
			for k := claimed[o]; k < sb.FrozenAllocations[o]; k++ {
				fillQueue = append(fillQueue, o)
			}
		}
		qIdx := 0
		for _, cell := range cellPerm {
			if qIdx >= len(fillQueue) {
				break
			}
			cellKey := strconv.Itoa(cell)
			if canonicalSBEmail(sb.Squares[cellKey]) == "" {
				sb.Squares[cellKey] = fillQueue[qIdx]
				qIdx++
			}
		}
		if awayTeam != "" {
			sb.AwayTeam = awayTeam
		}
		if homeTeam != "" {
			sb.HomeTeam = homeTeam
		}
		sb.AwayDigits = awayPerm
		sb.HomeDigits = homePerm
		sb.DigitSeed = seedA
		sb.Status = SuperBowlStatusLocked
		sb.LockedAt = now.UTC()
		return nil
	})
}

// SuperBowlSetScores saves commissioner-entered team labels and quarter/final scores.
func (s *Service) SuperBowlSetScores(r *http.Request, awayTeam, homeTeam string, scores map[string]SuperBowlQuarterScore) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	now := s.clock()
	awayTeam = strings.ToUpper(strings.TrimSpace(awayTeam))
	homeTeam = strings.ToUpper(strings.TrimSpace(homeTeam))
	return s.store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		if awayTeam != "" {
			sb.AwayTeam = awayTeam
		}
		if homeTeam != "" {
			sb.HomeTeam = homeTeam
		}
		for _, key := range []string{"q1", "q2", "q3", "final"} {
			sc, provided := scores[key]
			if !provided {
				continue
			}
			if !sc.Set {
				delete(sb.QuarterScores, key)
				continue
			}
			if sc.Away < 0 || sc.Home < 0 {
				return fmt.Errorf("scores cannot be negative")
			}
			sb.QuarterScores[key] = sc
		}
		if (sb.Status == SuperBowlStatusLocked || sb.Status == SuperBowlStatusFinal) && sb.QuarterScores["final"].Set {
			sb.Status = SuperBowlStatusFinal
		} else if sb.Status == SuperBowlStatusFinal && !sb.QuarterScores["final"].Set {
			sb.Status = SuperBowlStatusLocked
		}
		return nil
	})
}

// SuperBowlResetBoard resets the Super Bowl Knockout board back to preview after confirmation.
func (s *Service) SuperBowlResetBoard(r *http.Request, confirmation string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	if strings.TrimSpace(confirmation) != SuperBowlResetConfirmation {
		return fmt.Errorf("type %s to confirm resetting the Super Bowl Knockout board", SuperBowlResetConfirmation)
	}
	now := s.clock()
	return s.store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		sb.Status = SuperBowlStatusPreview
		sb.FrozenAllocations = map[string]int{}
		sb.Squares = map[string]string{}
		sb.AwayDigits = nil
		sb.HomeDigits = nil
		sb.DigitSeed = 0
		sb.QuarterScores = map[string]SuperBowlQuarterScore{}
		sb.OpenedAt = time.Time{}
		sb.LockedAt = time.Time{}
		return nil
	})
}
