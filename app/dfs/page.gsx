package dfs

type DfsSlotRowProps struct {
	Slot              map[string]any
	ClearAction       string
	CSRF              string
	Slate             string
	Pos               string
	Query             string
	ReturnTargetField string
	ReturnTarget      string
}

func DfsSlotRow(props DfsSlotRowProps) Node {
	return <article class="dfs-slot-row board-row" data-filled={props.Slot.filled} data-locked={props.Slot.locked}>
		<div class="dfs-slot-head">
			<strong>{props.Slot.label}</strong>
			<If cond={props.Slot.slot_position != ""}>
				<span class="position-chip">{props.Slot.slot_position}</span>
			</If>
			<If cond={props.Slot.slot_position == ""}>
				<span class="position-chip">{props.Slot.position}</span>
			</If>
		</div>
		<If cond={props.Slot.filled}>
			<details class="stat-tip">
				<summary class="pool-player pool-player--photo stat-tip__summary">
					<If cond={props.Slot.has_headshot}>
						<img class="player-headshot" src={props.Slot.headshot} alt="" loading="lazy" />
					</If>
					<span class="pool-player__text">
						<strong>{props.Slot.name}</strong>
						<small>{props.Slot.detail}</small>
					</span>
				</summary>
				<div class="stat-tip__panel">
					<div class="stat-tip__head">
						<strong>{props.Slot.name}</strong>
						<span class="mono">{props.Slot.jersey}</span>
						<span class="mono stat-tip__team">{props.Slot.nfl_team}</span>
					</div>
					<If cond={props.Slot.has_breakdown}>
						<div class="stat-tip__rows">
							<Each of={props.Slot.breakdown} as="row">
								<div class="stat-tip__row" data-scored={row.scored}>
									<span>{row.label}</span>
									<span class="mono">{row.calc}</span>
									<b class="mono">{row.points}</b>
								</div>
							</Each>
							<div class="stat-tip__total">
								<span>Recorded score</span>
								<b class="mono">{props.Slot.breakdown_total}</b>
							</div>
						</div>
					</If>
					<If cond={props.Slot.has_breakdown == false}>
						<p class="stat-tip__empty">No recorded scoring stats yet.</p>
					</If>
				</div>
			</details>
			<If cond={props.Slot.has_injury}>
				<span class="position-chip">{props.Slot.injury}</span>
			</If>
			<b class="mono">{props.Slot.points}</b>
		</If>
		<If cond={props.Slot.filled == false}>
			<strong>Empty slot</strong>
			<If cond={props.Slot.detail != ""}>
				<small>{props.Slot.detail}</small>
			</If>
		</If>
		<div class="board-controls">
			<If cond={props.Slot.locked}>
				<b class="mono">LOCKED</b>
			</If>
			<If cond={props.Slot.locked == false}>
				<If cond={props.Slot.can_clear}>
					<form method="post" action={props.ClearAction} data-gosx-managed="true">
						<input type="hidden" name="csrf_token" value={props.CSRF}></input>
						<input type="hidden" name="slate" value={props.Slate}></input>
						<input type="hidden" name="slot" value={props.Slot.slot_id}></input>
						<input type="hidden" name="pos" value={props.Pos}></input>
						<input type="hidden" name="q" value={props.Query}></input>
						<input type="hidden" name={props.ReturnTargetField} value={props.ReturnTarget}></input>
						<button class="board-button board-button--cut" type="submit" aria-label={"Clear " + props.Slot.label}>Clear</button>
					</form>
				</If>
				<If cond={props.Slot.can_edit}>
					<a href={"/dfs?slate=" + props.Slate + "&slot=" + props.Slot.slot_id + "#dfs-pool"} data-gosx-link class="board-button">Pick</a>
				</If>
			</If>
		</div>
	</article>
}

type DfsPoolRowProps struct {
	Player            map[string]any
	AddAction         string
	CSRF              string
	Slate             string
	Slot              string
	Pos               string
	Query             string
	ReturnTargetField string
	ReturnTarget      string
}

func DfsPoolRow(props DfsPoolRowProps) Node {
	return <article class="pool-row" data-player-position={props.Player.position}>
		<span class="pool-rank mono">{props.Player.rank}</span>
		<details class="stat-tip">
			<summary class="pool-player pool-player--photo stat-tip__summary">
				<If cond={props.Player.has_headshot}>
					<img class="player-headshot" src={props.Player.headshot} alt="" loading="lazy" />
				</If>
				<span class="pool-player__text">
					<strong>{props.Player.name}</strong>
					<If cond={props.Player.has_injury}>
						<span class="position-chip">{props.Player.injury}</span>
					</If>
					<If cond={props.Player.locked}>
						<span class="tag-locked">LOCKED</span>
					</If>
					<small>{props.Player.detail}</small>
					<If cond={props.Player.opponent != ""}>
						<small class="mono">{props.Player.opponent}</small>
					</If>
				</span>
			</summary>
			<div class="stat-tip__panel">
				<div class="stat-tip__head">
					<strong>{props.Player.name}</strong>
					<span class="mono">{props.Player.jersey}</span>
					<span class="mono stat-tip__team">{props.Player.nfl_team}</span>
				</div>
				<If cond={props.Player.has_breakdown}>
					<div class="stat-tip__rows">
						<Each of={props.Player.breakdown} as="row">
							<div class="stat-tip__row" data-scored={row.scored}>
								<span>{row.label}</span>
								<span class="mono">{row.calc}</span>
								<b class="mono">{row.points}</b>
							</div>
						</Each>
						<div class="stat-tip__total">
							<span>Projection</span>
							<b class="mono">{props.Player.breakdown_total}</b>
						</div>
					</div>
				</If>
				<If cond={props.Player.has_breakdown == false}>
					<p class="stat-tip__empty">No projection detail for this position.</p>
				</If>
			</div>
		</details>
		<span class="position-chip">{props.Player.position}</span>
		<b class="mono">{props.Player.projection}</b>
		<form method="post" action={props.AddAction} data-gosx-managed="true">
			<input type="hidden" name="csrf_token" value={props.CSRF}></input>
			<input type="hidden" name="slate" value={props.Slate}></input>
			<input type="hidden" name="slot" value={props.Slot}></input>
			<input type="hidden" name="pos" value={props.Pos}></input>
			<input type="hidden" name="q" value={props.Query}></input>
			<input type="hidden" name="player_id" value={props.Player.id}></input>
			<input type="hidden" name={props.ReturnTargetField} value={props.ReturnTarget}></input>
			<If cond={props.Player.can_add}>
				<button class="draft-button" type="submit">Add</button>
			</If>
			<If cond={props.Player.can_add == false}>
				<If cond={props.Player.locked}>
					<button class="draft-button" type="button" disabled="disabled" title="Locked after kickoff" aria-label={"Locked: " + props.Player.name + " game has kicked off"}>Locked</button>
				</If>
				<If cond={props.Player.locked == false}>
					<If cond={props.Player.used}>
						<button class="draft-button" type="button" disabled="disabled" title="Already in your lineup" aria-label={props.Player.name + " is already in your lineup"}>In Lineup</button>
					</If>
					<If cond={props.Player.used == false}>
						<If cond={props.Player.exceeds_team_cap}>
							<button class="draft-button" type="button" disabled="disabled" title="Team stack cap reached" aria-label={"Stack cap reached for " + props.Player.name}>Stack Cap</button>
						</If>
						<If cond={props.Player.exceeds_team_cap == false}>
							<button class="draft-button" type="button" disabled="disabled" title="Not eligible for this slot" aria-label={props.Player.name + " is unavailable for this slot"}>Unavailable</button>
						</If>
					</If>
				</If>
			</If>
		</form>
	</article>
}

type DfsGameRowProps struct {
	Game map[string]any
}

func DfsGameRow(props DfsGameRowProps) Node {
	return <article class="pickem-row">
		<small class="mono">{props.Game.kickoff_display}</small>
		<strong>{props.Game.label}</strong>
		<If cond={props.Game.scores_present}>
			<span class="mono">{props.Game.away_score} - {props.Game.home_score}</span>
		</If>
		<div class="pickem-status">
			<b class="mono">{props.Game.status}</b>
			<If cond={props.Game.final}>
				<span class="position-chip">FINAL</span>
			</If>
			<If cond={props.Game.locked}>
				<span class="position-chip">LOCKED</span>
			</If>
		</div>
	</article>
}

type DfsLeaderRowProps struct {
	Entry map[string]any
}

func DfsLeaderRow(props DfsLeaderRowProps) Node {
	return <article class="board-row" data-viewer={props.Entry.is_viewer}>
		<span class="pool-rank mono">{props.Entry.rank}</span>
		<div class="pool-player">
			<strong>{props.Entry.name}</strong>
			<If cond={props.Entry.team != ""}>
				<span class="position-chip">{props.Entry.team}</span>
			</If>
			<If cond={props.Entry.is_viewer}>
				<span class="position-chip">You</span>
			</If>
			<small>{props.Entry.filled_count} filled</small>
		</div>
		<b class="mono">{props.Entry.total}</b>
		<div class="blitz-chip-row">
			<Each of={props.Entry.players} as="chip">
				<details class="stat-tip">
					<summary class="pool-player stat-tip__summary">
						<If cond={chip.revealed}>
							<small class="mono">{chip.slot}</small>
							<small class="mono">{chip.position}</small>
							<span>{chip.name}</span>
						</If>
						<If cond={chip.revealed == false}>
							<small class="mono">{chip.slot}</small>
							<span>Hidden until kickoff</span>
						</If>
						<b class="mono">{chip.points}</b>
					</summary>
					<div class="stat-tip__panel">
						<div class="stat-tip__head">
							<If cond={chip.revealed}>
								<strong>{chip.name}</strong>
								<span class="mono stat-tip__team">{chip.nfl_team}</span>
							</If>
							<If cond={chip.revealed == false}>
								<strong>Hidden until kickoff</strong>
							</If>
						</div>
						<If cond={chip.has_breakdown}>
							<div class="stat-tip__rows">
								<Each of={chip.breakdown} as="row">
									<div class="stat-tip__row" data-scored={row.scored}>
										<span>{row.label}</span>
										<span class="mono">{row.calc}</span>
										<b class="mono">{row.points}</b>
									</div>
								</Each>
								<div class="stat-tip__total">
									<span>Recorded score</span>
									<b class="mono">{chip.breakdown_total}</b>
								</div>
							</div>
						</If>
						<If cond={chip.has_breakdown == false}>
							<p class="stat-tip__empty">Locks at kickoff.</p>
						</If>
					</div>
				</details>
			</Each>
		</div>
	</article>
}

func Page() Node {
	return <main class="page dfs-page" id="main-content" data-gosx-revalidate-interval="4s" data-gosx-revalidate-src="/api/league/version">
		<section class="dfs-hero draft-masthead">
			<div class="draft-masthead__copy">
				<span class="signal-label">
					<span class="signal-mark" aria-hidden="true"></span>
					POSTSEASON // PLAYOFF BLITZ
				</span>
				<h1>Playoff Blitz</h1>
				<p class="page-subhead">Nine seats · Four rounds · Wild Card through Super Bowl · Open to all signed-in league members</p>
			</div>
			<div class="draft-clock-panel">
				<span>{data.slate_label}</span>
				<strong class="mono">{data.filled_count} / 9 filled</strong>
				<div class="draft-clock-meta">
					<span class="position-chip">Max {data.max_per_team} per team</span>
				</div>
			</div>
		</section>
		<nav class="dfs-slate-tabs" aria-label="Playoff rounds">
			<Each of={data.slates} as="s">
				<a href={"/dfs?slate=" + s.id} data-gosx-link class="dfs-slate-tab" aria-current={s.selected}>
					<strong>{s.label}</strong>
					<span class="mono">{s.game_count} games</span>
					<If cond={s.closed}>
						<span class="position-chip">Closed</span>
					</If>
					<If cond={s.archived}>
						<span class="position-chip">Archived</span>
					</If>
				</a>
			</Each>
		</nav>
		<div class="notice-stack" aria-live="polite">
			<If cond={data.has_notice}>
				<p class="flash-message">{data.notice}</p>
			</If>
			<If cond={data.has_dfs_error}>
				<p class="error-message">{data.dfs_error}</p>
			</If>
			<If cond={data.status_reason != ""}>
				<p class="demo-message">
					<strong>PLAYOFF BLITZ STATUS:</strong>
					{data.status_reason}
				</p>
			</If>
			<If cond={data.feed_offline}>
				<p class="demo-message">
					<strong>PLAYOFF SCORES NOT OPEN:</strong>
					live playoff scores are not available yet. Schedules and live scores stay empty until it is.
				</p>
			</If>
			<If cond={data.slate_closed}>
				<p class="demo-message">
					<strong>SLATE CLOSED:</strong>
					every game in this slate is final. Slots are locked and the round leaderboard is frozen.
				</p>
			</If>
			<If cond={data.archived}>
				<p class="demo-message">
					<strong>PLAYOFF BLITZ ARCHIVED:</strong>
					this round is final. Final standings are in the Overall Standings below.
				</p>
			</If>
		</div>
		<section class="player-pool" id="dfs-entry">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">01 ENTRY BUILDER</span>
					<h2>Build your lineup</h2>
				</div>
				<span class="mono">{data.filled_count} of 9 filled</span>
			</div>
			<p class="stat-tip__empty">Nine seats: QB, RB1, RB2, WR1, WR2, TE, FLEX, K, DST. Max {data.max_per_team} players per NFL team in one lineup.</p>
			<If cond={data.slots_empty}>
				<div class="empty-tape">
					<strong>NO PLAYERS ENTERED</strong>
					<p>Pick a player for each empty seat from the pool below.</p>
				</div>
			</If>
			<If cond={data.slots_full}>
				<div class="empty-tape">
					<strong>LINEUP COMPLETE</strong>
					<p>All nine seats are filled. You can still swap an unlocked player from the pool.</p>
				</div>
			</If>
			<div class="dfs-slots-grid">
				<Each of={data.slots} as="slot">
					<DfsSlotRow
						Slot={slot}
						ClearAction={actionPath("dfs-clear-slot")}
						CSRF={csrf.token}
						Slate={data.selected_slate}
						Pos={data.pos_filter}
						Query={data.search_query}
						ReturnTargetField={data.dfs_return_target_field}
						ReturnTarget={data.dfs_return_target}
					 />
				</Each>
			</div>
		</section>
		<section class="player-pool dfs-pool" id="dfs-pool">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">02 PLAYER POOL</span>
					<h2>Player pool</h2>
				</div>
				<If cond={data.target_slot != ""}>
					<span>Adding to <strong>{data.target_slot}</strong></span>
				</If>
			</div>
			<div class="dfs-pos-filters pool-toolbar">
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=ALL#dfs-pool"} data-gosx-link class="position-chip">ALL</a>
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=QB#dfs-pool"} data-gosx-link class="position-chip">QB</a>
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=RB#dfs-pool"} data-gosx-link class="position-chip">RB</a>
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=WR#dfs-pool"} data-gosx-link class="position-chip">WR</a>
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=TE#dfs-pool"} data-gosx-link class="position-chip">TE</a>
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=K#dfs-pool"} data-gosx-link class="position-chip">K</a>
				<a href={"/dfs?slate=" + data.selected_slate + "&pos=DST#dfs-pool"} data-gosx-link class="position-chip">DST</a>
			</div>
			<form method="get" action="/dfs" class="pool-search-bar">
				<input type="hidden" name="slate" value={data.selected_slate}></input>
				<input type="hidden" name="slot" value={data.target_slot}></input>
				<input type="hidden" name="pos" value={data.pos_filter}></input>
				<label class="mono" for="dfs-search">SEARCH</label>
				<input id="dfs-search" name="q" type="search" value={data.search_query} placeholder="Search player, team, or position" autocomplete="off" />
				<button class="draft-button" type="submit">Search</button>
			</form>
			<If cond={data.pool_empty}>
				<div class="empty-tape">
					<strong>NO PLAYERS AVAILABLE</strong>
					<p>No players match this slate, position, or search. Try another filter.</p>
				</div>
			</If>
			<div class="pool-list pool-list--tall">
				<Each of={data.pool} as="p">
					<DfsPoolRow
						Player={p}
						AddAction={actionPath("dfs-set-slot")}
						CSRF={csrf.token}
						Slate={data.selected_slate}
						Slot={data.target_slot}
						Pos={data.pos_filter}
						Query={data.search_query}
						ReturnTargetField={data.dfs_return_target_field}
						ReturnTarget={data.dfs_return_target}
					 />
				</Each>
			</div>
		</section>
		<section class="player-pool" id="dfs-games">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">03 SLATE GAMES</span>
					<h2>{data.slate_label} games</h2>
				</div>
			</div>
			<If cond={data.games_empty}>
				<div class="empty-tape">
					<strong>NO GAMES YET</strong>
					<p>The {data.slate_label} schedule is not published yet.</p>
				</div>
			</If>
			<div class="dfs-games-grid">
				<Each of={data.games} as="game">
					<DfsGameRow Game={game} />
				</Each>
			</div>
		</section>
		<section class="player-pool dfs-leaderboard" id="dfs-leaderboard">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">04 ROUND LEADERBOARD</span>
					<h2>Round leaderboard</h2>
				</div>
				<span>{data.slate_label}</span>
			</div>
			<If cond={data.leaderboard_empty}>
				<div class="empty-tape">
					<strong>NO ENTRIES YET</strong>
					<p>No lineup has been saved for this round yet.</p>
				</div>
			</If>
			<div class="pool-list">
				<Each of={data.leaderboard} as="entry">
					<DfsLeaderRow Entry={entry} />
				</Each>
			</div>
		</section>
		<section class="player-pool" id="dfs-overall">
			<div class="pool-toolbar">
				<div>
					<span class="section-index">05 FOUR-ROUND RACE</span>
					<h2>Overall Standings</h2>
				</div>
				<If cond={data.my_overall_total != ""}>
					<span>Your overall total: <strong class="mono">{data.my_overall_total}</strong></span>
				</If>
			</div>
			<p class="stat-tip__empty">Every round counts: Wild Card, Divisional, Conference Championship, and Super Bowl totals add up to one champion.</p>
			<If cond={data.is_champion}>
				<div class="dfs-champion-banner">
					<strong>Playoff Blitz Champion</strong>
					<p>You won the four-round race.</p>
					<If cond={data.champion_email != ""}>
						<p class="mono">{data.champion_email}</p>
					</If>
				</div>
			</If>
			<If cond={data.overall_standings_empty}>
				<div class="empty-tape">
					<strong>NO OVERALL STANDINGS YET</strong>
					<p>Standings appear once a lineup is saved in any round.</p>
				</div>
			</If>
			<div class="dfs-overall-wrap">
				<table class="dfs-overall-table">
					<thead>
						<tr>
							<th>Rank</th>
							<th>Member</th>
							<th>WC</th>
							<th>DIV</th>
							<th>CONF</th>
							<th>SB</th>
							<th>Rounds</th>
							<th>Total</th>
						</tr>
					</thead>
					<tbody>
						<Each of={data.overall_standings} as="standing">
							<tr data-viewer={standing.is_viewer} data-champion={standing.is_champion}>
								<td class="mono">{standing.rank}</td>
								<td>
									<strong>{standing.name}</strong>
									<If cond={standing.team != ""}>
										<span class="position-chip">{standing.team}</span>
									</If>
									<If cond={standing.is_viewer}>
										<span class="position-chip">You</span>
									</If>
									<If cond={standing.is_champion}>
										<span class="position-chip">Champion</span>
									</If>
								</td>
								<td class="mono">{standing.wc_total}</td>
								<td class="mono">{standing.div_total}</td>
								<td class="mono">{standing.conf_total}</td>
								<td class="mono">{standing.sb_total}</td>
								<td class="mono">{standing.rounds_entered}</td>
								<td class="mono"><strong>{standing.total}</strong></td>
							</tr>
						</Each>
					</tbody>
				</table>
			</div>
			<If cond={data.my_entry_total != ""}>
				<p>Your current round score: <strong class="mono">{data.my_entry_total}</strong></p>
			</If>
		</section>
	</main>
}
