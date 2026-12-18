package playoffs

type PlayoffMatchupCardProps struct {
	Matchup map[string]any
}

func PlayoffMatchupCard(props PlayoffMatchupCardProps) Node {
	return <article class="playoff-matchup" data-final={props.Matchup.final} data-bye={props.Matchup.bye}>
		<a href={props.Matchup.matchup_href} data-gosx-link>
			<div class="playoff-matchup__meta">
				<span>{props.Matchup.round_label}</span>
				<span>Week {props.Matchup.week}</span>
				<If cond={props.Matchup.final}>
					<span>Final</span>
				</If>
				<If cond={props.Matchup.final == false && props.Matchup.bye == false && props.Matchup.live_state_label != ""}>
					<span class="playoff-matchup__state" data-live={props.Matchup.is_live}>{props.Matchup.live_state_label}</span>
				</If>
				<If cond={props.Matchup.bye}>
					<span>Bye</span>
				</If>
			</div>
			<div class="playoff-matchup__team">
				<span class="playoff-matchup__seed">{props.Matchup.home_seed}</span>
				<strong>{props.Matchup.home.name}</strong>
				<If cond={props.Matchup.home.record != ""}>
					<span class="playoff-matchup__record mono">{props.Matchup.home.record}</span>
				</If>
				<If cond={props.Matchup.is_live_bound}>
					<span class="mono" data-gosx-live-bind={"scores." + props.Matchup.home_team_id} data-gosx-live-flash-class="score-flash">{props.Matchup.home_score_text}</span>
				</If>
				<If cond={props.Matchup.is_live_bound == false}>
					<span class="mono">{props.Matchup.home_score_text}</span>
				</If>
			</div>
			<div class="playoff-matchup__team">
				<span class="playoff-matchup__seed">{props.Matchup.away_seed}</span>
				<strong>{props.Matchup.away.name}</strong>
				<If cond={props.Matchup.away.record != ""}>
					<span class="playoff-matchup__record mono">{props.Matchup.away.record}</span>
				</If>
				<If cond={props.Matchup.is_live_bound}>
					<span class="mono" data-gosx-live-bind={"scores." + props.Matchup.away_team_id} data-gosx-live-flash-class="score-flash">{props.Matchup.away_score_text}</span>
				</If>
				<If cond={props.Matchup.is_live_bound == false}>
					<span class="mono">{props.Matchup.away_score_text}</span>
				</If>
			</div>
			<If cond={props.Matchup.winner_name != ""}>
				<p class="playoff-matchup__winner">Winner: {props.Matchup.winner_name}</p>
			</If>
			<If cond={props.Matchup.tie_break_explanation != ""}>
				<p class="playoff-matchup__tiebreak">{props.Matchup.tie_break_explanation}</p>
			</If>
		</a>
	</article>
}

type PlayoffRoundProps struct {
	Round map[string]any
}

func PlayoffRound(props PlayoffRoundProps) Node {
	return <section class="playoff-round">
		<h3>{props.Round.round_label}</h3>
		<p class="mono">Week {props.Round.week}</p>
		<div class="playoff-round__matchups">
			<Each of={props.Round.matchups} as="matchup">
				<PlayoffMatchupCard Matchup={matchup} />
			</Each>
		</div>
	</section>
}

func Page() Node {
	return <main class="page playoffs-page" id="main-content" data-live-root data-gosx-live-src={data.live_src} data-gosx-live-interval={data.live_interval} data-gosx-live-on="scores:changed roster:changed" data-gosx-live-hub="scores-live" data-gosx-revalidate-interval="4s" data-gosx-revalidate-src="/api/league/version">
		<header class="playoffs-hero blitz-masthead">
			<div class="playoffs-hero__copy">
				<span class="signal-label">
					<span class="signal-mark" aria-hidden="true"></span>
					PLAYOFFS
				</span>
				<h1>Playoffs</h1>
				<p class="page-subhead">{data.playoff_truth.headline}</p>
				<p>{data.playoff_truth.detail}</p>
				<div class="playoffs-hero__meta">
					<span>{data.playoff_truth.status_label}</span>
					<If cond={data.playoff_truth.active_round_label != ""}>
						<span>{data.playoff_truth.active_round_label} · Week {data.playoff_truth.active_week}</span>
					</If>
					<If cond={data.playoff_truth.seeded_through_label != ""}>
						<span>{data.playoff_truth.seeded_through_label}</span>
					</If>
				</div>
			</div>
			<div class="playoffs-podium">
				<If cond={data.has_champion}>
					<div class="playoffs-podium__card playoffs-podium__card--champion">
						<span>Champion</span>
						<strong>{data.champion.name}</strong>
						<span>{data.champion.abbreviation}</span>
						<span>Runner-up: {data.runner_up.name}</span>
					</div>
				</If>
				<If cond={data.has_third_place_winner}>
					<div class="playoffs-podium__card">
						<span>3rd Place</span>
						<strong>{data.third_place_winner.name}</strong>
					</div>
				</If>
				<If cond={data.has_best_of_worst_winner}>
					<div class="playoffs-podium__card">
						<span>Best of the Worst</span>
						<strong>{data.best_of_worst_winner.name}</strong>
					</div>
				</If>
			</div>
		</header>

		<If cond={data.is_projected}>
			<section class="playoff-projected" id="projected-playoff-picture">
				<div class="playoff-projected__banner">
					<strong>PROJECTED PLAYOFF PICTURE · NOT YET PUBLISHED</strong>
				</div>
				<span class="section-index">Projected picture</span>
				<h2>Projected Playoff Picture</h2>
				<p>{data.projected_picture.status_label}</p>
				<p>{data.projected_picture.format_summary}</p>
				<If cond={data.projected_picture.is_default_preview}>
					<p>Default preview based on the current standings.</p>
				</If>
				<p class="mono">Playoffs start Week {data.projected_picture.start_week}</p>
				<ol class="playoff-seeds">
					<Each of={data.projected_picture.seeds} as="seed">
						<li class="playoff-seed">
							<span class="playoff-seed__rank">{seed.seed}</span>
							<strong>{seed.team.name}</strong>
							<span>{seed.team.abbreviation}</span>
							<span class="mono">{seed.record}</span>
							<span class="mono">{seed.points}</span>
							<span>{seed.tiebreak}</span>
						</li>
					</Each>
				</ol>
				<h3>Projected Quarterfinals</h3>
				<div class="playoff-bracket-grid playoff-quarterfinals">
					<Each of={data.projected_picture.quarterfinals} as="quarterfinal">
						<article class="playoff-matchup" data-bye={quarterfinal.bye}>
							<div class="playoff-matchup__meta">
								<span>Week {quarterfinal.week}</span>
								<If cond={quarterfinal.bye}>
									<span>Bye</span>
								</If>
							</div>
							<div class="playoff-matchup__team">
								<span class="playoff-matchup__seed">{quarterfinal.home_seed}</span>
								<strong>{quarterfinal.home.name}</strong>
							</div>
							<div class="playoff-matchup__team">
								<span class="playoff-matchup__seed">{quarterfinal.away_seed}</span>
								<strong>{quarterfinal.away.name}</strong>
							</div>
						</article>
					</Each>
				</div>
			</section>
		</If>

		<If cond={data.has_published_bracket}>
			<section class="playoff-bracket" id="championship-bracket">
				<span class="section-index">Championship bracket</span>
				<h2>Championship Bracket</h2>
				<p>{data.playoff_truth.status_label}</p>
				<If cond={data.playoff_truth.upcoming_rounds_note != ""}>
					<p class="playoff-upcoming-note">{data.playoff_truth.upcoming_rounds_note}</p>
				</If>
				<div class="playoff-bracket-grid">
					<Each of={data.championship_rounds} as="round">
						<PlayoffRound Round={round} />
					</Each>
				</div>
			</section>

			<If cond={data.has_third_place}>
				<section class="playoff-third-place" id="third-place">
					<span class="section-index">Semifinal losers</span>
					<h2>Semifinal Losers 3rd Place Game</h2>
					<PlayoffMatchupCard Matchup={data.third_place_matchup} />
				</section>
			</If>

			<If cond={data.has_best_of_worst}>
				<section class="playoff-bow" id="best-of-worst">
					<span class="section-index">Best of the Worst</span>
					<h2>Best of the Worst</h2>
					<p>{data.best_of_worst.mode_label}</p>
					<p>{"Not head-to-head · Most cumulative points over " + data.best_of_worst.weeks_label}</p>
					<If cond={data.best_of_worst.is_live}>
						<p class="playoff-bow__live">Live · Week {data.best_of_worst.live_week}</p>
					</If>
					<If cond={data.best_of_worst.is_final}>
						<p class="playoff-bow__final">Final</p>
					</If>
					<If cond={data.best_of_worst.winner_name != ""}>
						<p>Winner: {data.best_of_worst.winner_name}</p>
					</If>
					<div class="playoff-bow-table-wrap">
						<table class="playoff-bow-table">
							<thead>
								<tr>
									<th>Rank</th>
									<th>Seed / Team</th>
									<th>Weeks</th>
									<th>Best Week</th>
									<th>Total</th>
									<th>Gap</th>
								</tr>
							</thead>
							<tbody>
								<Each of={data.best_of_worst.standings} as="standing">
									<tr data-winner={standing.is_winner}>
										<td class="mono">{standing.rank}</td>
										<td>
											<span class="mono">{standing.original_seed}</span>
											<strong>{standing.team_name}</strong>
											<span>{standing.abbreviation}</span>
											<If cond={standing.is_winner}>
												<span class="playoff-bow__winner">Winner</span>
											</If>
										</td>
										<Each of={standing.week_cells} as="cell">
											<td data-final={cell.is_final} data-live={cell.is_live}>
												<span>Week {cell.week}</span>
												<span class="mono">{cell.points_text}</span>
											</td>
										</Each>
										<td class="mono">{standing.best_week_text}</td>
										<td class="mono">{standing.total_text}</td>
										<td class="mono">{standing.gap_text}</td>
									</tr>
								</Each>
							</tbody>
						</table>
					</div>
				</section>
			</If>

			<If cond={data.has_upcoming_bow}>
				<section class="playoff-bow playoff-bow--upcoming" id="best-of-worst-upcoming">
					<span class="section-index">Best of the Worst</span>
					<h2>Best of the Worst</h2>
					<p>{data.playoff_truth.upcoming_bow_note}</p>
				</section>
			</If>

			<If cond={data.has_consolation}>
				<section class="playoff-bracket playoff-consolation" id="consolation-bracket">
					<span class="section-index">Consolation bracket</span>
					<h2>Consolation Bracket</h2>
					<div class="playoff-bracket-grid">
						<Each of={data.consolation_rounds} as="round">
							<PlayoffRound Round={round} />
						</Each>
					</div>
				</section>
			</If>

			<If cond={data.has_toilet_bowl}>
				<section class="playoff-bracket playoff-toilet" id="toilet-bowl">
					<span class="section-index">Toilet Bowl</span>
					<h2>Toilet Bowl</h2>
					<div class="playoff-bracket-grid">
						<Each of={data.toilet_bowl_rounds} as="round">
							<PlayoffRound Round={round} />
						</Each>
					</div>
				</section>
			</If>
		</If>

		<section class="playoff-dfs-callout" id="playoff-dfs-promo">
			<span class="section-index">Playoff DFS</span>
			<h2>Playoff Blitz</h2>
			<p>{"Every signed-in league member gets seats through Wild Card, Divisional, Conference & Super Bowl"}</p>
			<If cond={data.playoff_dfs_callout.slate_label != ""}>
				<p>{data.playoff_dfs_callout.slate_label}</p>
			</If>
			<If cond={data.playoff_dfs_callout.status_reason != ""}>
				<p>{data.playoff_dfs_callout.status_reason}</p>
			</If>
			<div class="playoff-dfs-callout__meta">
				<span><strong class="mono">{data.playoff_dfs_callout.filled_count}</strong> of your Playoff Blitz seats filled</span>
				<span><strong class="mono">{data.playoff_dfs_callout.overall_points}</strong> overall points</span>
				<If cond={data.playoff_dfs_callout.can_edit}>
					<span>You can edit your Playoff Blitz entry.</span>
				</If>
			</div>
			<a href="/dfs" data-gosx-link class="button button--compact">Open Playoff Blitz →</a>
		</section>

		<section class="playoff-dfs-callout" id="playoff-superbowl-promo">
			<span class="section-index">Super Bowl Knockout</span>
			<h2>Super Bowl Squares</h2>
			<p>{"100 squares distributed across all members: 20% Pick'em Weeks Won, 5% Pick'em Total Wins, 25% Fantasy Regular Season, 25% Fantasy Playoffs, and 25% Playoff Blitz."}</p>
			<a href="/superbowl" data-gosx-link class="button button--compact">Open Super Bowl Knockout →</a>
		</section>
	</main>
}
