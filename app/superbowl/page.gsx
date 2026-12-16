package superbowl

// SuperBowlSquareCell mirrors internal/league's SuperBowlSquareCell.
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

// SuperBowlGridRow mirrors internal/league's SuperBowlGridRow.
type SuperBowlGridRow struct {
	Row       int
	HomeDigit string
	Cells     []SuperBowlSquareCell
}

// SuperBowlAxisDigit mirrors internal/league's SuperBowlAxisDigit.
type SuperBowlAxisDigit struct {
	Index int
	Label string
}

// SuperBowlWinnerCard mirrors internal/league's SuperBowlWinnerCard.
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

// SuperBowlAllocationRow mirrors internal/league's SuperBowlAllocationRow.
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

func Page() Node {
	return <main class="page sb-page" id="main-content">
		<section class="draft-masthead">
			<div class="draft-masthead__copy">
				<span class="signal-label">
					<span class="signal-mark" aria-hidden="true"></span>
					SUPER BOWL KNOCKOUT // 10×10 SQUARES
				</span>
				<h1>Super Bowl Knockout</h1>
				<p class="scoring-note">{data.status_note}</p>
			</div>
			<div class="draft-clock-panel">
				<span>Board status</span>
				<strong class="mono">{data.status_label}</strong>
				<div class="draft-clock-meta">
					<span><b class="mono">{data.claimed_total}</b>/100 claimed</span>
				</div>
			</div>
		</section>

		<If cond={data.has_notice || data.has_sb_error}>
			<div class="notice-stack">
				<If cond={data.has_notice}>
					<p class="flash-message">{data.notice}</p>
				</If>
				<If cond={data.has_sb_error}>
					<p class="error-message">{data.sb_error}</p>
				</If>
			</div>
		</If>

		<If cond={data.can_pick == false}>
			<div class="demo-message">
				<strong>{data.public_entry.state_label}</strong>
				<p>{data.public_entry.detail}</p>
				<a href={data.public_entry.action_href} data-gosx-link class="button button--compact">{data.public_entry.action_label}</a>
			</div>
		</If>

		<If cond={data.can_pick}>
			<section class="pickem-record" aria-label="Your Super Bowl square allocation">
				<div class="pickem-record__stat">
					<span class="section-index">YOUR ALLOCATION</span>
					<strong class="mono">{data.viewer_allocated}</strong>
				</div>
				<div class="pickem-record__stat">
					<span class="section-index">CLAIMED</span>
					<strong class="mono">{data.viewer_claimed}</strong>
				</div>
				<div class="pickem-record__stat">
					<span class="section-index">REMAINING</span>
					<strong class="mono">{data.viewer_remaining}</strong>
				</div>
				<div class="pickem-record__stat">
					<span class="section-index">QUICK FILL</span>
					<If cond={data.can_autopick}>
						<form method="post" action={data.action_autopick} data-gosx-managed="true">
							<input type="hidden" name="csrf_token" value={csrf.token}></input>
							<button class="button button--compact" type="submit">Auto-pick {data.viewer_remaining}</button>
						</form>
					</If>
					<If cond={data.can_autopick == false}>
						<strong class="mono">{data.status}</strong>
					</If>
				</div>
			</section>
		</If>

		<section class="player-pool" id="sb-winners">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">QUARTER &amp; FINAL KNOCKOUT PAYOFFS</span>
					<h2>{data.away_team} @ {data.home_team}</h2>
				</div>
			</div>
			<div class="sb-winners">
				<Each of={data.winner_cards} as="card">
					<article class="sb-winner-card" data-awarded={card.Awarded}>
						<span class="section-index">{card.Label}</span>
						<strong class="mono sb-winner-card__score">{card.ScoreText}</strong>
						<p class="sb-winner-card__who">
							<b>{card.WinnerName}</b>
							<If cond={card.WinnerTeam != ""}>
								<span class="position-chip">{card.WinnerTeam}</span>
							</If>
						</p>
						<small class="mono">{card.DigitText} · {card.CellText}</small>
					</article>
				</Each>
			</div>
		</section>

		<section class="player-pool" id="sb-board">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">10×10 BOARD · CLICK OPEN SQUARES TO CLAIM</span>
					<h2>Knockout Grid</h2>
				</div>
			</div>
			<div class="sb-grid-scroll">
				<table class="sb-grid" aria-label="Super Bowl Knockout 10 by 10 squares grid">
					<thead>
						<tr>
							<th class="sb-grid__corner mono" scope="col">{data.home_team} \ {data.away_team}</th>
							<Each of={data.away_digits} as="col">
								<th class="sb-grid__axis mono" scope="col">{col.Label}</th>
							</Each>
						</tr>
					</thead>
					<tbody>
						<Each of={data.grid_rows} as="row">
							<tr>
								<th class="sb-grid__axis mono" scope="row">{row.HomeDigit}</th>
								<Each of={row.Cells} as="cell">
									<td
										class="sb-cell"
										data-claimed={cell.Claimed}
										data-viewer={cell.IsViewer}
										data-winner={cell.IsWinner}
									>
										<If cond={cell.CanClaim}>
											<form method="post" action={data.action_claim} data-gosx-managed="true">
												<input type="hidden" name="csrf_token" value={csrf.token}></input>
												<input type="hidden" name="cell" value={cell.CellKey}></input>
												<input type="hidden" name="mode" value="claim"></input>
												<button class="sb-cell__btn" type="submit" title={"Claim square #" + cell.CellKey}>
													<span class="sb-cell__num mono">#{cell.CellKey}</span>
													<span class="sb-cell__init">+</span>
												</button>
											</form>
										</If>
										<If cond={cell.CanRelease}>
											<form method="post" action={data.action_claim} data-gosx-managed="true">
												<input type="hidden" name="csrf_token" value={csrf.token}></input>
												<input type="hidden" name="cell" value={cell.CellKey}></input>
												<input type="hidden" name="mode" value="release"></input>
												<button class="sb-cell__btn sb-cell__btn--mine" type="submit" title={cell.OwnerName + " (click to release)"}>
													<span class="sb-cell__init mono">{cell.OwnerInitials}</span>
													<span class="sb-cell__who">{cell.OwnerName}</span>
												</button>
											</form>
										</If>
										<If cond={cell.CanClaim == false && cell.CanRelease == false}>
											<div class="sb-cell__static" title={cell.OwnerName}>
												<If cond={cell.Claimed}>
													<span class="sb-cell__init mono">{cell.OwnerInitials}</span>
													<span class="sb-cell__who">{cell.OwnerName}</span>
													<If cond={cell.IsWinner}>
														<span class="sb-cell__win mono">{cell.WinnerLabel}</span>
													</If>
												</If>
												<If cond={cell.Claimed == false}>
													<span class="sb-cell__num mono">#{cell.CellKey}</span>
												</If>
											</div>
										</If>
									</td>
								</Each>
							</tr>
						</Each>
					</tbody>
				</table>
			</div>
		</section>

		<section class="player-pool" id="sb-allocations">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">20% PICK'EM WEEKS · 5% PICK'EM WINS · 25% FANTASY REG · 25% PLAYOFFS · 25% BLITZ</span>
					<h2>Combined Standings &amp; Square Distribution</h2>
				</div>
			</div>
			<p class="scoring-note">Every member gets a 3-square floor; remaining squares distribute proportionally across Pick'em Weeks Won (20%), Pick'em Total Wins tiebreak (5%), Fantasy Regular Season (25%), Fantasy Playoffs (25%), and Playoff Blitz (25%).</p>
			<div class="sb-alloc-wrap">
				<table class="sb-alloc-table" aria-label="Combined 4-contest Super Bowl Knockout allocation">
					<thead>
						<tr>
							<th class="pickem-standings__rank" scope="col">#</th>
							<th scope="col">Manager</th>
							<th scope="col">Pick'em Weeks (20%)</th>
							<th scope="col">Pick'em Wins (5%)</th>
							<th scope="col">Fantasy Reg (25%)</th>
							<th scope="col">Fantasy Playoffs (25%)</th>
							<th scope="col">Playoff Blitz (25%)</th>
							<th scope="col">Combined</th>
							<th scope="col">Squares</th>
						</tr>
					</thead>
					<tbody>
						<Each of={data.allocations} as="row">
							<tr class="pickem-standings__row" data-viewer={row.IsViewer}>
								<td class="pool-rank mono">{row.Rank}</td>
								<th scope="row">
									<div class="pickem-standings__manager">
										<span>{row.Name}</span>
										<If cond={row.HasTeam}><span class="position-chip">{row.Team}</span></If>
									</div>
								</th>
								<td class="mono">{row.PickemWeeksLabel} <small>({row.PickemWeeksScore})</small></td>
								<td class="mono">{row.PickemWinsLabel} <small>({row.PickemWinsScore})</small></td>
								<td class="mono">{row.FantasyRegLabel} <small>({row.FantasyRegScore})</small></td>
								<td class="mono">{row.FantasyPlayoffLabel} <small>({row.FantasyPlayoffScore})</small></td>
								<td class="mono">{row.DFSLabel} <small>({row.DFSScore})</small></td>
								<td class="mono"><b>{row.CombinedScore}</b></td>
								<td class="mono"><b>{row.Allocated}</b> <small>({row.Claimed} claimed)</small></td>
							</tr>
						</Each>
					</tbody>
				</table>
			</div>
		</section>

		<If cond={data.viewer.is_commissioner}>
			<section class="player-pool sb-admin-panel" id="sb-admin">
				<div class="pool-toolbar">
					<div>
						<span class="section-index">COMMISSIONER CONTROLS</span>
						<h2>Manage Super Bowl Knockout</h2>
					</div>
				</div>
				<div class="sb-admin-actions">
					<If cond={data.is_locked == false}>
						<form class="sb-admin-form" method="post" action={data.action_open} data-gosx-managed="true">
							<input type="hidden" name="csrf_token" value={csrf.token}></input>
							<label class="sb-field">
								<span class="section-index">AWAY</span>
								<input type="text" name="away_team" value={data.away_team} maxlength="8"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">HOME</span>
								<input type="text" name="home_team" value={data.home_team} maxlength="8"></input>
							</label>
							<If cond={data.is_preview}>
								<button class="button button--compact" type="submit">Open &amp; Freeze Allocations</button>
							</If>
							<If cond={data.is_open}>
								<input type="hidden" name="refresh" value="true"></input>
								<button class="board-button" type="submit">Refresh Allocations from Standings</button>
							</If>
						</form>
						<form class="sb-admin-form" method="post" action={data.action_lock} data-gosx-managed="true">
							<input type="hidden" name="csrf_token" value={csrf.token}></input>
							<input type="hidden" name="away_team" value={data.away_team}></input>
							<input type="hidden" name="home_team" value={data.home_team}></input>
							<button class="button button--compact" type="submit">Auto-fill Unclaimed &amp; Draw Digits</button>
						</form>
					</If>
					<form class="sb-admin-scores" method="post" action={data.action_scores} data-gosx-managed="true">
						<input type="hidden" name="csrf_token" value={csrf.token}></input>
						<div class="sb-score-grid">
							<label class="sb-field">
								<span class="section-index">AWAY TEAM</span>
								<input type="text" name="away_team" value={data.away_team} maxlength="8"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">HOME TEAM</span>
								<input type="text" name="home_team" value={data.home_team} maxlength="8"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">Q1 AWAY</span>
								<input type="number" name="q1_away" value={data.q1_away} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">Q1 HOME</span>
								<input type="number" name="q1_home" value={data.q1_home} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">HALF AWAY</span>
								<input type="number" name="q2_away" value={data.q2_away} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">HALF HOME</span>
								<input type="number" name="q2_home" value={data.q2_home} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">Q3 AWAY</span>
								<input type="number" name="q3_away" value={data.q3_away} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">Q3 HOME</span>
								<input type="number" name="q3_home" value={data.q3_home} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">FINAL AWAY</span>
								<input type="number" name="final_away" value={data.final_away} min="0"></input>
							</label>
							<label class="sb-field">
								<span class="section-index">FINAL HOME</span>
								<input type="number" name="final_home" value={data.final_home} min="0"></input>
							</label>
						</div>
						<button class="board-button" type="submit">Save Teams &amp; Scores</button>
					</form>
					<form class="sb-admin-form" method="post" action={data.action_reset} data-gosx-managed="true">
						<input type="hidden" name="csrf_token" value={csrf.token}></input>
						<label class="sb-field">
							<span class="section-index">RESET CONFIRMATION</span>
							<input type="text" name="confirmation" placeholder={data.reset_confirmation}></input>
						</label>
						<button class="board-button board-button--cut" type="submit">Reset Board</button>
					</form>
				</div>
			</section>
		</If>
	</main>
}
