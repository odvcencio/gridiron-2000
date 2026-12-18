package matchups

type TeamMarkProps struct {
	Tone                string
	Abbreviation        string
	Name                string
	HasAvatarImage      bool
	AvatarImageURL      string
	AvatarImageLargeURL string
	Href                string
}

func TeamMarkBody(props TeamMarkProps) Node {
	return <span class={"team-mark team-mark--large tone-" + props.Tone} aria-hidden="true">
		<If cond={props.HasAvatarImage}>
			<img class="avatar-mark__photo" src={props.AvatarImageURL} alt={props.Name} loading="lazy" />
		</If>
		<If cond={props.HasAvatarImage == false}>
			{props.Abbreviation}
		</If>
	</span>
}

func TeamMark(props TeamMarkProps) Node {
	return <>
		<If cond={props.HasAvatarImage && props.AvatarImageLargeURL != ""}>
			<a class="team-mark-link team-mark-link--image" href={props.AvatarImageLargeURL} target="_blank" rel="noopener" aria-label={"View larger " + props.Name + " image"}>
				<TeamMarkBody {...props}></TeamMarkBody>
			</a>
		</If>
		<If cond={props.HasAvatarImage == false || props.AvatarImageLargeURL == ""}>
			<a class="team-mark-link" href={props.Href} data-gosx-link aria-label={"Open " + props.Name + " team page"}>
				<TeamMarkBody {...props}></TeamMarkBody>
			</a>
		</If>
	</>
}

// ProjectionValue is the source weekly forecast, paired with the same kind
// of focusable explanation the actual score cells use. The bind is kept on
// the source value rather than the live rest-of-game estimate. Actual scores
// never replace missing forecasts. Source refreshes may revise a forecast.
type ProjectionValueProps struct {
	ClassName string
	Value     string
	Bind      string
	TipID     string
	Coverage string
	CoverageBind string
	Note string
	NoteBind string
	// Breakdown is the projection's stat-by-stat ledger (projected stat x
	// league value = points), shown under the total the way the points
	// tooltip shows its own. Empty for team totals and for a player whose
	// source carries no projected stat line.
	Breakdown string
}

func ProjectionValue(props ProjectionValueProps) Node {
	return <button type="button" class={props.ClassName + " projection-value"} aria-describedby={"projection-tip-" + props.TipID}>
		<span class="projection-value__number" data-gosx-live-bind={props.Bind}>{props.Value}</span>
		<If cond={props.CoverageBind != ""}><small class="projection-value__coverage mono" data-gosx-live-bind={props.CoverageBind}>{props.Coverage}</small></If>
		<span class="projection-tip" id={"projection-tip-" + props.TipID} role="tooltip">
			<span class="projection-tip__heading">ORIGINAL PROJECTION</span>
			<span class="projection-tip__value" data-gosx-live-bind={props.Bind}>{props.Value}</span>
			<If cond={props.Breakdown != ""}><span class="points-tip__rows projection-tip__rows">{props.Breakdown}</span></If>
			<If cond={props.NoteBind != ""}><span class="projection-tip__note" data-gosx-live-bind={props.NoteBind}>{props.Note}</span></If>
			<If cond={props.NoteBind == ""}><span class="projection-tip__note">Weekly source forecast · independent of actual score.</span></If>
		</span>
	</button>
}

// StarterProgress pairs each team's live win chance with its game-progress
// ring. This is a read-only graphic, not an expandable menu.
func StarterProgress(props StarterProgressData) Node {
	return <section class="starter-progress" aria-label={props.AriaLabel}>
		<div class="starter-progress__teams">
			<Each of={props.Teams} as="team">
				<article class="starter-progress__team" data-team={team.TeamID}>
					<header class="starter-progress__team-head">
						<span class="starter-progress__team-side mono">{team.SideLabel}</span>
						{/* Plain markup, not <TextBlock mode="native">, for the reason
						    app/page.gsx's own hero already documents:
						    server/textblock.go's textBlockNativeStyle hardcodes
						    white-space: pre on every native element, and without a
						    maxWidth textlayout.LayoutText never inserts a wrap point,
						    so the browser never wraps either. This column is fluid
						    (145px at 390px, wider at desktop), so there is no honest
						    maxWidth to give it — and a live measurement found
						    "Bradley Finion y Los Delfines del Norte" rendering 257px
						    wide inside a 145px cell and scrolling the whole of
						    /matchups sideways by 75px at phone width. The two-line
						    clamp the TextBlock was asking for now lives in CSS
						    (.starter-progress__team-name), where it works without a
						    measurement pass. */}
						<If cond={team.TeamHref != ""}><a class="starter-progress__team-name" href={team.TeamHref} data-gosx-link>{team.TeamName}</a></If>
						<If cond={team.TeamHref == ""}><span class="starter-progress__team-name">{team.TeamName}</span></If>
					</header>
					<div class="starter-progress__visual">
						<span class="starter-progress__ring">
							<span aria-hidden="true">
								<Each of={team.Segments} as="segment">
									{/* The arc explains itself on hover AND on focus: a
									    tabindex makes it reachable by keyboard, and on a
									    phone a tap focuses it — a hover-only tip would be
									    unreachable on the device most of this league
									    uses, the same rule the starter score tooltip
									    already follows. */}
									<span class="starter-progress__piece" data-piece={segment.Index} data-active={segment.Active}>
										{/* The arc itself cannot be a hover target: every
										    piece is a full-size circle whose colour comes
										    from a conic-gradient, so all ten overlap and a
										    hover anywhere on the ring would resolve to
										    whichever piece is last in the DOM. This dot is
										    the real target — a small box carried around
										    the ring by the same rotation trick the
										    quarters use, so it sits ON this piece's arc
										    and nowhere else. */}
										{/* Hover-only, and deliberately not focusable: the
										    whole ring already sits inside aria-hidden with
										    its own visually-hidden live summary, and a
										    focusable child inside an aria-hidden subtree is
										    a defect, not a feature. Nothing is lost — every
										    player and score in the ring is also in the
										    starter table directly below, which is reachable
										    by keyboard and read by a screen reader. */}
										<span class="starter-progress__hit"><span class="starter-progress__hit-dot"></span></span>
										<span class="starter-progress__quarters"><span class="starter-progress__quarter" data-gosx-live-bind={"starterProgressQ1." + segment.BindKey}>{segment.Q1}</span><span class="starter-progress__quarter" data-gosx-live-bind={"starterProgressQ2." + segment.BindKey}>{segment.Q2}</span><span class="starter-progress__quarter" data-gosx-live-bind={"starterProgressQ3." + segment.BindKey}>{segment.Q3}</span><span class="starter-progress__quarter" data-gosx-live-bind={"starterProgressQ4." + segment.BindKey}>{segment.Q4}</span></span>
									</span>
								</Each>
							</span>
							<span class="starter-progress__center"><b data-gosx-live-bind={"winProbRing." + team.TeamID}>{team.WinChance}</b><span data-gosx-live-bind={"winProbCaption." + team.TeamID}>{team.WinCaption}</span></span>
						</span>
						{/* The tips sit OUTSIDE the ring: the ring clips to its circle
						    to contain its rotated piece boxes, so a panel inside it was
						    chopped on three sides. They are all anchored in the same
						    place above the ring and revealed one at a time by the
						    matching arc's own hit dot, which also means the panel never
						    covers the arc a manager is pointing at. */}
						<span class="starter-progress__tips" aria-hidden="true">
							<Each of={team.Segments} as="segment">
								<span class="starter-progress__tip" data-piece={segment.Index}>
									<span class="starter-progress__tip-slot mono">{segment.Label}</span>
									<span class="starter-progress__tip-detail" data-gosx-live-bind={"starterProgressDetail." + segment.BindKey}>{segment.Detail}</span>
								</span>
							</Each>
						</span>
						<small class="starter-progress__completion mono" aria-hidden="true"><span data-gosx-live-bind={"starterProgressComplete." + team.BindID}>{team.Complete}</span> complete</small>
						<span class="visually-hidden" data-gosx-live-bind={"starterProgressSummary." + team.BindID}>{team.Summary}</span>
					</div>
				</article>
			</Each>
		</div>
	</section>
}

// WeekBrowserProps carries the season-schedule week-paging state
// MatchupsData already computes. The rendered nav keeps the exact
// pickem-weeknav class the page carried before Task 11b, with no
// additional class alongside it: mobile_touch_contract_test.go hard-codes
// both the literal <nav class="pickem-weeknav" ...> opening tag and the
// .site-frame #main-content .pickem-weeknav > a[data-gosx-link] selector,
// so an extra class token here would break the exact-string match. The
// existing .pickem-weeknav rule (flex, wrap, gap) already gives this nav
// the layout it needs; .pickem-weeknav .board-button narrows only the
// button height.
type WeekBrowserProps struct {
	HasPrevious  bool
	PreviousHref string
	Options      []map[string]any
	HasNext      bool
	NextHref     string
	IsCurrent    bool
	CurrentHref  string
}

func WeekBrowser(props WeekBrowserProps) Node {
	return <nav class="pickem-weeknav" aria-label="Matchup week navigation">
		<If cond={props.HasPrevious}>
			<a href={props.PreviousHref} data-gosx-link data-gosx-prefetch="intent" class="board-button" aria-label="Previous week" rel="prev">◀</a>
		</If>
		<form method="get" action="/matchups" class="lineup-week-form">
			<label class="visually-hidden" for="matchups-week-select">Select matchup week</label>
			<select id="matchups-week-select" name="week" class="board-button" aria-label="Select matchup week">
				<Each of={props.Options} as="wk">
					<option value={wk.value} selected={wk.selected}>{wk.label}</option>
				</Each>
			</select>
			<button class="board-button" type="submit">Go</button>
		</form>
		<If cond={props.HasNext}>
			<a href={props.NextHref} data-gosx-link data-gosx-prefetch="intent" class="board-button" aria-label="Next week" rel="next">▶</a>
		</If>
		<If cond={props.IsCurrent == false}>
			<a href={props.CurrentHref} data-gosx-link data-gosx-prefetch="intent" class="access-link">Back to current week</a>
		</If>
	</nav>
}

// StarterCell is one lineup slot's single side, shared by FeaturedMatchup's
// and Scorebug's matchup-pairs lists. props.Right marks the "theirs" cell
// of a pair; page.gsx composes the nine-column slot-row layout (four per
// side plus the shared slot-label column) from the plain data-right
// attribute in public/styles.css (round-2 review of commit 133d1d7,
// finding 5), rather than a precomputed class string.
//
// The name renders twice — starter-cell__name-full (the live-bound
// PlayerName) and starter-cell__name-short (the server-abbreviated
// PlayerNameShort, page.server.go's mobileShortName) — with CSS toggling
// which one is visible per breakpoint (item 4, round-2 fidelity pass):
// Both name variants are live-bound so a lineup edit keeps the visible
// starter in sync with the current matchup estimate at every width.
//
// starter-cell__name-short's own TextBlock carries mode="native" (found
// during the 2026-09-07 matchup redesign's own verification pass): the
// default "bootstrap" runtime sets this element's display to flow-root
// via an inline style the instant it enhances the block, which — being
// an inline style — outranks this file's own .starter-cell__name-short
// { display: none } desktop rule no matter its selector specificity,
// showing BOTH names stacked at every width instead of only the one the
// current breakpoint calls for. native mode still gets the server-
// planned maxLines clamp (the only refinement this short, pre-abbreviated
// label ever needs) without the runtime ever touching its display.
//
// role="cell" (gap-audit item 7, wave 4 — linden) marks each of this
// component's four direct children — .matchup-ledger, .starter-cell__state,
// .starter-cell__proj, .starter-cell__pts — as one ARIA table cell apiece
// (the PROJ cell, A2 of the 2026-09-07 matchup redesign, is the newest of
// the four). That works without any wrapper element because .starter-cell
// itself has display: contents (public/styles.css), which already removes
// it from both the visual box tree and the accessibility tree, promoting
// these four children to be the actual grid items .slot-row lays out — the
// same fact the CSS comment beside .starter-cell documents for layout
// purposes. The enclosing .slot-row (FeaturedMatchup/Scorebug below)
// carries role="row" and this cell count matches its header row's own
// role="columnheader" cells exactly (four per side, plus the shared slot
// label) at every breakpoint: .starter-cell__state is display: none below
// the mobile breakpoint, and the mobile header row narrows in step with
// it (public/styles.css), so an assistive-technology user is never told
// about a header/cell column that is not actually visible.
func StarterCell(props StarterCellData) Node {
	return <div class="starter-cell" data-right={props.Right}>
		<details class="matchup-ledger" role="cell">
			<summary class="starter-cell__name">
				<strong>
					<span class="starter-cell__name-full" data-gosx-live-bind={"starterPlayerName." + props.LiveKey}>{props.PlayerName}</span>
					<TextBlock as="span" class="starter-cell__name-short" data-gosx-live-bind={"starterPlayerNameShort." + props.LiveKey} font="700 15px Plus Jakarta Sans" lineHeight={18} maxLines={2} overflow="ellipsis" mode="native" text={props.PlayerNameShort} />
				</strong>
				<small><span data-gosx-live-bind={"starterPosition." + props.LiveKey}>{props.Position}</span> · <span data-gosx-live-bind={"starterNFLTeam." + props.LiveKey}>{props.NFLTeam}</span><span class="injury-chip" title={props.InjuryLabel} data-gosx-live-bind={"starterInjury." + props.LiveKey}>{props.Injury}</span><span class="visually-hidden" data-gosx-live-bind={"starterInjuryLabel." + props.LiveKey}>{props.InjuryLabel}</span><span class="starter-cell__state-text"> · <span data-gosx-live-bind={"starterGameState." + props.LiveKey}>{props.GameState}</span></span><span class="possession-chip" data-gosx-live-bind={"starterPossession." + props.LiveKey}>{props.Possession}</span></small>
				<span class="starter-cell__game-score" aria-label="NFL game score" data-gosx-live-bind={"starterGameScore." + props.LiveKey}>{props.GameScore}</span>
			</summary>
			<div class="matchup-ledger__body">
				<p class="matchup-ledger__hint">Configured starters only. Bench, reserve, and IR are excluded.</p>
				<span data-gosx-live-bind={"starterProvenanceText." + props.LiveKey}>{props.ProvenanceText}</span><span data-gosx-live-bind={"starterJoinStateText." + props.LiveKey}>{props.JoinStateText}</span><span data-gosx-live-bind={"starterSourceText." + props.LiveKey}>{props.SourceText}</span>
				<small class="matchup-ledger__detail" data-gosx-live-bind={"starterDetail." + props.LiveKey}>{props.Detail}</small>
			</div>
		</details>
		<span class={"state starter-cell__state " + props.StateClass} role="cell" data-gosx-live-bind={"starterGameState." + props.LiveKey}>{props.GameState}</span>
		<span class="proj starter-cell__proj" role="cell">
			<ProjectionValue ClassName="projection-cell" Value={props.Proj} Bind={"starterOriginalProj." + props.LiveKey} TipID={props.LiveKey} Breakdown={props.ProjBreakdown}></ProjectionValue>
		</span>
		{/* The score explains itself on hover AND on focus (2026-09-10).
		    Focus matters as much as hover here: a tabindex makes the cell
		    reachable by keyboard and, on a phone, a tap focuses it — a
		    hover-only tooltip would be unreachable on the device most of
		    this league uses. The explanation is a live-bound text node
		    rather than a title attribute for the same reason the score is:
		    the poll patches text, so a title would freeze at its
		    render-time value and drift from the number beside it during a
		    game. :empty hides it until there is something to explain. */}
		<b class="pts starter-cell__pts" role="cell" tabindex="0" aria-describedby={"pts-tip-" + props.LiveKey}>
			<span class="score-value" data-gosx-live-bind={"starterPoints." + props.LiveKey} data-gosx-live-flash-class="score-flash">{props.Points}</span>
			<span class="points-tip" id={"pts-tip-" + props.LiveKey} role="tooltip">
				<span class="points-tip__rows" data-gosx-live-bind={"starterBreakdown." + props.LiveKey}>{props.Breakdown}</span>
				<span class="points-tip__total"><span class="points-tip__total-label" data-gosx-live-bind={"starterBreakdownLabel." + props.LiveKey}>{props.BreakdownLabel}</span><span data-gosx-live-bind={"starterBreakdownTotal." + props.LiveKey}>{props.BreakdownTotal}</span></span>
			</span>
		</b>
	</div>
}

// FeaturedMatchup is the summary-first "my matchup" card (A6): score,
// projection, team wheels, then every configured starter slot by
// slot, mine and theirs side by side. IsViewer selects the labels ("Your
// team"/"Opponent" versus "Featured"/"Versus" when the week has no seated
// viewer matchup to show).
func FeaturedMatchup(props FeaturedMatchupData) Node {
	return <section class="my-matchup card" data-live-matchup={props.ID}>
		<header class="my-matchup__summary">
			<div class="my-matchup__team">
				<TeamMark {...props.Mine}></TeamMark>
				<div>
					<span class="section-index"><If cond={props.IsViewer}>Your team</If><If cond={props.IsViewer == false}>Featured</If> <If cond={props.MineIsHome}><span class="side-chip side-chip--home">HOME</span></If><If cond={props.MineIsHome == false}><span class="side-chip">AWAY</span></If></span>
					<a class="matchup-team-link" href={props.Mine.Href} data-gosx-link><TextBlock as="strong" class="display" font="400 15px Archivo Black" lineHeight={18} maxLines={2} overflow="ellipsis" text={props.Mine.Name} /></a>
					<small class="muted matchup-team-line"><TextBlock as="span" class="matchup-team-line__manager" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Mine.Manager} /><span class="matchup-team-line__meta"> · {props.Mine.Record}</span></small>
				</div>
			</div>
			<div class={"my-matchup__score " + props.StateClass}>
				<span class="my-matchup__phase-label mono muted">{props.PhaseLabel}</span>
				<div class="my-matchup__totals">
					<b class="score score--large mono my-matchup__score-value" data-score-team={props.Mine.ID} data-gosx-live-bind={"scores." + props.Mine.ID} data-gosx-live-flash-class="score-flash">{props.Mine.Score}</b>
					<ProjectionValue ClassName="my-matchup__proj-value mono" Value={props.Mine.Projected} Bind={"originalProjected." + props.Mine.ID} TipID={props.Mine.ID} Coverage={props.Mine.ProjectionCoverage} CoverageBind={"originalProjectionCoverage." + props.Mine.ID} Note={props.Mine.ProjectionNote} NoteBind={"originalProjectionNote." + props.Mine.ID}></ProjectionValue>
					<span class="muted">–</span>
					<b class="score score--large mono my-matchup__score-value" data-score-team={props.Theirs.ID} data-gosx-live-bind={"scores." + props.Theirs.ID} data-gosx-live-flash-class="score-flash">{props.Theirs.Score}</b>
					<ProjectionValue ClassName="my-matchup__proj-value mono" Value={props.Theirs.Projected} Bind={"originalProjected." + props.Theirs.ID} TipID={props.Theirs.ID} Coverage={props.Theirs.ProjectionCoverage} CoverageBind={"originalProjectionCoverage." + props.Theirs.ID} Note={props.Theirs.ProjectionNote} NoteBind={"originalProjectionNote." + props.Theirs.ID}></ProjectionValue>
				</div>
				<small class="my-matchup__proj-sub mono muted">original proj <span data-gosx-live-bind={"originalProjected." + props.Mine.ID}>{props.Mine.Projected}</span> – <span data-gosx-live-bind={"originalProjected." + props.Theirs.ID}>{props.Theirs.Projected}</span></small>
				<span class="visually-hidden" data-gosx-live-bind={"stillToPlaySentence." + props.ID}>{props.StillToPlaySentence}</span><span class="visually-hidden" data-gosx-live-bind={"stillToPlay." + props.ID}>{props.StillToPlay}</span><span class="visually-hidden" data-gosx-live-bind={"stillToPlayTotal." + props.ID}>{props.StillToPlayTotal}</span>
				<span class={"state-chip " + props.StateClass}><span class="live-dot live-dot--bound" aria-hidden="true" data-gosx-live-bind={"matchupIndicator." + props.ID}>{props.LiveIndicator}</span><span data-gosx-live-bind={"matchupLiveStateLabel." + props.ID}>{props.LiveState}</span></span>
			</div>
			<div class="my-matchup__team my-matchup__team--opponent">
				<div>
					<span class="section-index muted"><If cond={props.IsViewer}>Opponent</If><If cond={props.IsViewer == false}>Versus</If> <If cond={props.MineIsHome}><span class="side-chip">AWAY</span></If><If cond={props.MineIsHome == false}><span class="side-chip side-chip--home">HOME</span></If></span>
					<a class="matchup-team-link" href={props.Theirs.Href} data-gosx-link><TextBlock as="strong" class="display" font="400 15px Archivo Black" lineHeight={18} maxLines={2} overflow="ellipsis" text={props.Theirs.Name} /></a>
					<small class="muted matchup-team-line"><TextBlock as="span" class="matchup-team-line__manager" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Theirs.Manager} /><span class="matchup-team-line__meta"> · {props.Theirs.Record}</span></small>
				</div>
				<TeamMark {...props.Theirs}></TeamMark>
			</div>
		</header>
		{/* The starter wheels are the summary header's sibling, not part of
		    .my-matchup__score, so the phone-width stylesheet rule can order
		    them after the lineup comparison (score-first fold contract,
		    wave 7b ash item 1) while wider screens keep them under the score. */}
		<StarterProgress {...props.StarterProgress}></StarterProgress>
		<div class="matchup-pairs-table" role="table" aria-label={"Starting lineup comparison: " + props.Mine.Name + " versus " + props.Theirs.Name}>
		<div class="slot-row slot-row--head slot-row--head-desktop" role="row">
			<span class="section-index" role="columnheader" aria-label={props.Mine.Name + " starter"}>Starter</span><span class="section-index" role="columnheader" aria-label={props.Mine.Name + " game"}>Game</span><span class="section-index" role="columnheader" aria-label={props.Mine.Name + " projected points"}>Proj</span><span class="section-index" role="columnheader" aria-label={props.Mine.Name + " points"}>Pts</span><span class="section-index slot-row__slot-head" role="columnheader">Slot</span><span class="section-index" role="columnheader" aria-label={props.Theirs.Name + " points"}>Pts</span><span class="section-index" role="columnheader" aria-label={props.Theirs.Name + " projected points"}>Proj</span><span class="section-index" role="columnheader" aria-label={props.Theirs.Name + " game"}>Game</span><span class="section-index right" role="columnheader" aria-label={props.Theirs.Name + " starter"}>Starter</span>
		</div>
		<div class="slot-row slot-row--head slot-row--head-mobile" role="row">
			<span class="section-index" role="columnheader" aria-label={props.Mine.Name + " starter"}><If cond={props.IsViewer}>You</If><If cond={props.IsViewer == false}>Featured</If></span><span class="section-index right" role="columnheader" aria-label={props.Theirs.Name + " starter"}><If cond={props.IsViewer}>Opponent</If><If cond={props.IsViewer == false}>Versus</If></span>
		</div>
		<ul class="matchup-pairs" role="rowgroup">
			<Each of={props.Pairs} as="pair">
				<li class="matchup-pair slot-row" role="row">
					<StarterCell {...pair.Mine}></StarterCell>
					<span class="slot-row__slot" role="cell">{pair.Slot}</span>
					<StarterCell {...pair.Theirs}></StarterCell>
				</li>
			</Each>
		</ul>
		<div class="matchup-pairs-totals" role="row">
			<span class="matchup-pairs-totals__side" role="cell">PROJ <ProjectionValue ClassName="matchup-pairs-totals__projection mono" Value={props.Mine.Projected} Bind={"originalProjected." + props.Mine.ID} TipID={"total-" + props.Mine.ID} Coverage={props.Mine.ProjectionCoverage} CoverageBind={"originalProjectionCoverage." + props.Mine.ID} Note={props.Mine.ProjectionNote} NoteBind={"originalProjectionNote." + props.Mine.ID}></ProjectionValue> · PTS <b data-gosx-live-bind={"scores." + props.Mine.ID}>{props.Mine.Score}</b></span>
			<span class="matchup-pairs-totals__label" role="cell">Starters total</span>
			<span class="matchup-pairs-totals__side matchup-pairs-totals__side--right" role="cell">PROJ <ProjectionValue ClassName="matchup-pairs-totals__projection mono" Value={props.Theirs.Projected} Bind={"originalProjected." + props.Theirs.ID} TipID={"total-" + props.Theirs.ID} Coverage={props.Theirs.ProjectionCoverage} CoverageBind={"originalProjectionCoverage." + props.Theirs.ID} Note={props.Theirs.ProjectionNote} NoteBind={"originalProjectionNote." + props.Theirs.ID}></ProjectionValue> · PTS <b data-gosx-live-bind={"scores." + props.Theirs.ID}>{props.Theirs.Score}</b></span>
		</div>
		</div>
		<details class="matchup-benches" open>
			<summary>Bench</summary>
			<div class="matchup-benches__body">
				<div class="matchup-benches__side">
					<span class="section-index">{props.Mine.Name}</span>
					<p class="matchup-benches__total mono" data-gosx-live-bind={"benchTotal." + props.Mine.ID}>{props.MineBenchSummary.TotalLine}</p>
					<p class="matchup-benches__left mono" data-gosx-live-bind={"benchLeft." + props.Mine.ID}>{props.MineBenchSummary.LeftLine}</p>
					<ul class="matchup-benches__list">
						<Each of={props.MineBench} as="player">
							<li><TextBlock as="span" class="matchup-benches__name" font="600 14px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={player.PlayerName} /><span class="matchup-benches__meta muted">{player.Position} · {player.NFLTeam}</span><span class="matchup-benches__beat" data-gosx-live-bind={"benchBeat." + player.LiveKey}>{player.BeatText}</span><span class="matchup-benches__value mono" data-phase={player.Phase}><span class="matchup-benches__label" data-gosx-live-bind={"benchLabel." + player.LiveKey}>{player.Label}</span> <b data-gosx-live-bind={"benchValue." + player.LiveKey}>{player.Value}</b></span></li>
						</Each>
					</ul>
				</div>
				<div class="matchup-benches__side">
					<span class="section-index">{props.Theirs.Name}</span>
					<p class="matchup-benches__total mono" data-gosx-live-bind={"benchTotal." + props.Theirs.ID}>{props.TheirsBenchSummary.TotalLine}</p>
					<p class="matchup-benches__left mono" data-gosx-live-bind={"benchLeft." + props.Theirs.ID}>{props.TheirsBenchSummary.LeftLine}</p>
					<ul class="matchup-benches__list">
						<Each of={props.TheirsBench} as="player">
							<li><TextBlock as="span" class="matchup-benches__name" font="600 14px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={player.PlayerName} /><span class="matchup-benches__meta muted">{player.Position} · {player.NFLTeam}</span><span class="matchup-benches__beat" data-gosx-live-bind={"benchBeat." + player.LiveKey}>{player.BeatText}</span><span class="matchup-benches__value mono" data-phase={player.Phase}><span class="matchup-benches__label" data-gosx-live-bind={"benchLabel." + player.LiveKey}>{player.Label}</span> <b data-gosx-live-bind={"benchValue." + player.LiveKey}>{player.Value}</b></span></li>
						</Each>
					</ul>
				</div>
			</div>
		</details>
		<footer class="my-matchup__foot">
			<span class="mono muted">Points update as plays land · tap a starter for the box score</span>
			<If cond={props.IsViewer && props.HasNextWeek}>
				<a class="board-button" href={props.NextLineupHref} data-gosx-link>Set lineup for Week {props.NextWeek} →</a>
			</If>
		</footer>
	</section>
}

// Scorebug is one compact "around the league" matchup card: a summary a
// manager can expand to see both sides' starters, one slot per row, the
// same shape FeaturedMatchup renders for the viewer's own matchup. Its
// .mini team rows are copied from MiniMatchup (app/page.gsx:32-58) and
// then diverge (a state-chip instead of a bare live-dot, a projection
// line, a record, and — A1 of the 2026-09-07 matchup redesign — the same
// team-owned progress/win-chance wheels), so the team-row markup remains
// local while the wheel component is shared with FeaturedMatchup.
//
// The role="table" wrapper and its visually-hidden column-header row
// (gap-audit item 7, wave 4 — linden) match FeaturedMatchup's own fix
// below, minus the visible "Starter/Game/Pts" header text: Scorebug never
// showed a visible header row for this nine-column comparison (unlike
// FeaturedMatchup), and this fix keeps that unchanged for sighted users
// while still giving a screen reader the same qualified column headers.
// Neither side here is the viewer's own team (this card is "around the
// league"), so headers name the actual teams (Away/Home) rather than
// "Your"/"Opponent" — matchupsPageScorebugs (page.server.go) builds
// pair.Mine from the same "away" entry TeamMark renders first above and
// pair.Theirs from "home", the identical left-to-right order this
// summary already uses.
func Scorebug(props ScorebugData) Node {
	return <details class="scorebug card" data-live-matchup={props.ID} data-phase={props.StateClass}>
		<summary class="scorebug__summary">
			<div class="scorebug__meta">
				<span class={"state-chip " + props.StateClass}><span class="live-dot live-dot--bound" aria-hidden="true" data-gosx-live-bind={"matchupIndicator." + props.ID}>{props.LiveIndicator}</span><span data-gosx-live-bind={"matchupLiveStateLabel." + props.ID}>{props.LiveState}</span></span>
				<span class="scorebug__phase-label mono muted">{props.PhaseLabel}</span>
				<a class="scorebug__focus" href={props.FocusHref} data-gosx-link aria-label={"Open " + props.Away.Name + " versus " + props.Home.Name + " at full size"}>Full view →</a>
			</div>
			<div class="mini">
				<TeamMark {...props.Away}></TeamMark>
				<div><a class="matchup-team-link" href={props.Away.Href} data-gosx-link><TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={1} overflow="ellipsis" text={props.Away.Name} /></a><small class="muted matchup-team-line"><span class="side-chip">AWAY</span><TextBlock as="span" class="matchup-team-line__manager" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Away.Manager} /><span class="matchup-team-line__meta"> · {props.Away.Record}</span></small></div>
				<div class="mini__score">
					<b class="pts score scorebug__score-value" data-score-team={props.Away.ID} data-gosx-live-bind={"scores." + props.Away.ID} data-gosx-live-flash-class="score-flash">{props.Away.Score}</b>
					<ProjectionValue ClassName="pts proj scorebug__proj-value mono" Value={props.ProjectedAway} Bind={"originalProjected." + props.Away.ID} TipID={props.Away.ID} Coverage={props.ProjectedAwayCoverage} CoverageBind={"originalProjectionCoverage." + props.Away.ID} Note={props.ProjectedAwayNote} NoteBind={"originalProjectionNote." + props.Away.ID}></ProjectionValue>
				</div>
			</div>
			<div class="mini">
				<TeamMark {...props.Home}></TeamMark>
				<div><a class="matchup-team-link" href={props.Home.Href} data-gosx-link><TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={1} overflow="ellipsis" text={props.Home.Name} /></a><small class="muted matchup-team-line"><span class="side-chip side-chip--home">HOME</span><TextBlock as="span" class="matchup-team-line__manager" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Home.Manager} /><span class="matchup-team-line__meta"> · {props.Home.Record}</span></small></div>
				<div class="mini__score">
					<b class="pts score scorebug__score-value" data-score-team={props.Home.ID} data-gosx-live-bind={"scores." + props.Home.ID} data-gosx-live-flash-class="score-flash">{props.Home.Score}</b>
					<ProjectionValue ClassName="pts proj scorebug__proj-value mono" Value={props.ProjectedHome} Bind={"originalProjected." + props.Home.ID} TipID={props.Home.ID} Coverage={props.ProjectedHomeCoverage} CoverageBind={"originalProjectionCoverage." + props.Home.ID} Note={props.ProjectedHomeNote} NoteBind={"originalProjectionNote." + props.Home.ID}></ProjectionValue>
				</div>
			</div>
			<StarterProgress {...props.StarterProgress}></StarterProgress>
			<span class="visually-hidden" data-gosx-live-bind={"matchupStatus." + props.ID}>{props.Status}</span>
			<span class="visually-hidden" data-gosx-live-bind={"matchupClock." + props.ID}>{props.Clock}</span>
		</summary>
		<div class="matchup-pairs-table" role="table" aria-label={"Starting lineup comparison: " + props.Away.Name + " versus " + props.Home.Name}>
		<div class="slot-row slot-row--head visually-hidden" role="row">
			<span class="section-index" role="columnheader" aria-label={props.Away.Name + " starter"}>Starter</span><span class="section-index" role="columnheader" aria-label={props.Away.Name + " game"}>Game</span><span class="section-index" role="columnheader" aria-label={props.Away.Name + " projected points"}>Proj</span><span class="section-index" role="columnheader" aria-label={props.Away.Name + " points"}>Pts</span><span class="section-index" role="columnheader">Slot</span><span class="section-index" role="columnheader" aria-label={props.Home.Name + " points"}>Pts</span><span class="section-index" role="columnheader" aria-label={props.Home.Name + " projected points"}>Proj</span><span class="section-index" role="columnheader" aria-label={props.Home.Name + " game"}>Game</span><span class="section-index right" role="columnheader" aria-label={props.Home.Name + " starter"}>Starter</span>
		</div>
		<ul class="matchup-pairs" role="rowgroup">
			<Each of={props.Pairs} as="pair">
				<li class="matchup-pair slot-row" role="row">
					<StarterCell {...pair.Mine}></StarterCell>
					<span class="slot-row__slot" role="cell">{pair.Slot}</span>
					<StarterCell {...pair.Theirs}></StarterCell>
				</li>
			</Each>
		</ul>
		</div>
	</details>
}

// Page's status line (below) is one composed sentence for assistive tech
// (AT) — state, source phrase, ledger stamp, games-final count, in the
// mockup's own order. wave-6 item 8: the raw bookkeeping spans a poll
// MatchupStatusBlock keeps game state, final count, and the checked clock
// visible. Feed provenance and projection guidance live in a disclosure.
// Page() positions the block before scheduled games and after the score
// card on game day; both positions retain the same live bindings.
func MatchupStatusBlock() Node {
	return <>
		<p class="matchup-status-line" role="status" aria-live="polite">
			<span class="state-chip" data-live-state={data.status_line.live_state}><span class="live-dot live-dot--bound" aria-hidden="true" data-gosx-live-bind="liveIndicator">{data.live.live_indicator}</span><b data-gosx-live-bind="liveStateLabel">{data.status_line.live_state_label}</b></span>
			{/* F3 (J4 console gap-audit): a forced close can finalize a week
			    while its real NFL games are not final — every score risking
			    0.0 from a missed player-stat join — and this line used to
			    read exactly like an honest FINAL. This badge is a plain
			    static element (no data-gosx-live-bind): the week is final,
			    so live polling has already stopped, and the badge's truth
			    must not depend on a poll that will never run again. */}
			<If cond={data.status_line.closed_early}>
				<span class="state-chip state-chip--closed-early">CLOSED EARLY</span>
			</If>
			<span class="mono muted matchup-status-line__games" data-gosx-live-bind="gamesFinal">{data.status_line.games_final}</span>
			<span class="mono muted matchup-status-line__freshness">Checked <span data-gosx-live-bind="checkedAt">{data.status_line.checked_at}</span></span>
		</p>
		<details class="matchup-status-details">
			<summary>Scoring details</summary>
			<span class="mono matchup-status-line__source" data-gosx-live-bind="sourceLine">{data.status_line.source_line}</span>
			<If cond={data.status_line.live_state != "LEDGER"}>
				<span class="mono muted matchup-status-line__ledger">Weekly ledger (nflverse) · <span data-gosx-live-bind="statsUpdatedAt">{data.status_line.stats_updated_at}</span></span>
			</If>
			<span class="mono muted"><span data-gosx-live-bind="liveStatus">{data.live.live_status}</span> · <span data-gosx-live-bind="refreshLabel">{data.live.refresh_label}</span></span>
			<span class="mono muted matchup-status-line__projection" data-gosx-live-bind="projectionNote">{data.live.projection_note}</span>
			<If cond={data.projection_help_href != ""}><a class="access-link matchup-status-line__projection-help" href={data.projection_help_href} data-gosx-link>Read projection guidance →</a></If>
			<If cond={data.projection_help_href == ""}><a class="access-link matchup-status-line__projection-help" href="/help/lineups-locks-matchups-and-scoring" data-gosx-link>Read projection guidance →</a></If>
		</details>
		<If cond={data.status_line.closed_early}>
			<p class="matchup-week-notice matchup-week-notice--warning" role="status">Week {data.week} closed early: {data.status_line.games_final} at close. Scores may not reflect the final box score.</p>
		</If>
		<If cond={data.has_week_notice}><p class="matchup-week-notice" role="status">{data.week_notice}</p></If>
	</>
}

// MatchupScoreBlock is the featured-card-plus-around-the-league layout —
// the page's actual score content, split out of Page() (item 1, wave 7b)
// for the same before/after-MatchupStatusBlock reason that function's own
// doc comment gives.
func MatchupScoreBlock() Node {
	return <div class="matchup-layout">
		<If cond={data.my_matchup.HasMatchup}><FeaturedMatchup {...data.my_matchup}></FeaturedMatchup></If>
		<If cond={data.matchups_empty}><section class="my-matchup card"><div class="empty-tape"><strong>NO MATCHUPS YET</strong><p>{data.league.season_open_line}</p><a href="/draft" data-gosx-link class="button button--compact">Open the draft room →</a></div></section></If>
		<aside class="around-league">
			<header class="around-league__head"><span class="section-index">Around the league</span><span class="mono muted">{data.other_count_label}</span></header>
			<div class="matchup-grid"><Each of={data.other_matchups} as="other"><Scorebug {...other}></Scorebug></Each></div>
			<If cond={data.playoff_truth.show_on_matchups}>
				<section class="score-command playoff-truth-card card" aria-labelledby="matchups-playoff-truth-heading">
					<header class="section-heading section-heading--split"><div><span class="section-index">POSTSEASON // BRACKET</span><h2 id="matchups-playoff-truth-heading">{data.playoff_truth.headline}</h2></div><span class="position-chip">{data.playoff_truth.status_label}</span></header>
					<p>{data.playoff_truth.detail}</p>
					<If cond={data.playoff_truth.seeded_through_label != ""}><p class="scoring-note mono">{data.playoff_truth.source_label} · {data.playoff_truth.seeded_through_label}</p></If>
					<If cond={data.playoff_truth.recovery != ""}><p class="demo-message"><strong>RECOVERY:</strong> {data.playoff_truth.recovery}</p></If>
					<If cond={data.playoff_truth.has_matchups}><div class="activity-feed"><Each of={data.playoff_truth.matchups} as="matchup"><div class="activity-item"><p><strong>{matchup.round_label} · WEEK {matchup.week}</strong> <If cond={matchup.final == false && matchup.bye == false && matchup.live_state_label != ""}><span class="mono">({matchup.live_state_label})</span> </If>{matchup.home_team_name} {matchup.home_score_text} — {matchup.away_team_name} {matchup.away_score_text}</p><small>{matchup.tie_break_explanation}</small></div></Each></div></If>
					<a href="/playoffs" data-gosx-link class="access-link">Open Playoff Hub →</a>
					<a href="/help/commissioner-operations" data-gosx-link class="access-link">Read postseason and recovery help →</a>
				</section>
			</If>
			<If cond={data.has_best_of_worst_week}>
				<section class="score-command playoff-bow-card card" id="matchups-best-of-worst" aria-labelledby="matchups-bow-heading">
					<header class="section-heading section-heading--split">
						<div><span class="section-index">{"BEST OF THE WORST // " + data.best_of_worst_week.weeks_label}</span><h2 id="matchups-bow-heading">{data.best_of_worst_week.mode_label}</h2></div>
						<If cond={data.best_of_worst_week.is_final}><span class="position-chip">FINAL</span></If>
						<If cond={data.best_of_worst_week.is_final == false}><span class="position-chip">LIVE RACE</span></If>
					</header>
					<p class="scoring-note">Not head-to-head · cumulative fantasy points across {data.best_of_worst_week.weeks_label}.</p>
					<div class="activity-feed">
						<Each of={data.best_of_worst_week.standings} as="row">
							<div class="activity-item">
								<p><strong>{"#" + row.rank}</strong> {row.team_name} <b class="mono">{row.total_text + " pts"}</b></p>
								<small class="mono">{"Seed #" + row.original_seed + " · Best week " + row.best_week_text + " · Gap " + row.gap_text}</small>
							</div>
						</Each>
					</div>
					<a href="/playoffs#best-of-worst" data-gosx-link class="access-link">Full Best of the Worst standings →</a>
				</section>
			</If>
		</aside>
	</div>
}

func Page() Node {
	return <main class="page matchups-page" id="main-content" data-live-root data-gosx-live-src={data.live_src} data-gosx-live-interval={data.live_interval} data-gosx-live-on="scores:changed roster:changed" data-gosx-live-hub="scores-live" data-gosx-revalidate-interval="4s" data-gosx-revalidate-src="/api/league/matchups-version">
		<header class="matchups-masthead">
			<div class="matchups-masthead__title">
				<h1 class="display"><span data-gosx-live-bind="weekLabel">{data.live.week_label}</span> <span class="matchups-masthead__word">MATCHUPS</span></h1>
				<If cond={data.live.slate_line != ""}><p class="matchups-masthead__sub mono" data-gosx-live-bind="slateLine">{data.live.slate_line}</p></If>
				<p class="matchups-masthead__state mono"><span data-gosx-live-bind="headlineTop">{data.live.headline_top}</span> <span data-gosx-live-bind="headlineBottom">{data.live.headline_bottom}</span> · <span data-gosx-live-bind="status">{data.live.status}</span></p>
			</div>
			<If cond={data.has_weeks}><WeekBrowser HasPrevious={data.has_previous_week} PreviousHref={data.previous_week_href} Options={data.week_options} HasNext={data.has_next_week} NextHref={data.next_week_href} IsCurrent={data.is_current_week} CurrentHref={data.current_week_href}></WeekBrowser></If>
			{/* The featured card is showing a matchup this viewer did not
			    arrive at by default ("?m=", 2026-09-09), so the page owes
			    them one plain way back to their own. */}
			<If cond={data.focus_active}><a class="matchups-masthead__back access-link" href={data.focus_clear_href} data-gosx-link>{data.focus_clear_label}</a></If>
		</header>
		<If cond={data.is_game_day}>
			<MatchupScoreBlock></MatchupScoreBlock>
			<MatchupStatusBlock></MatchupStatusBlock>
		</If>
		<If cond={data.is_game_day == false}>
			<MatchupStatusBlock></MatchupStatusBlock>
			<MatchupScoreBlock></MatchupScoreBlock>
		</If>
	</main>
}
