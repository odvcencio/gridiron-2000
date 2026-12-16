package app

type TeamMarkProps struct {
	Tone           string
	Abbreviation   string
	Name           string
	HasAvatarImage bool
	AvatarImageURL string
}

component TeamMark(props: TeamMarkProps) {
	return <span class={"team-mark tone-" + props.Tone} aria-hidden="true">
		<If cond={props.HasAvatarImage}>
			<img class="avatar-mark__photo" src={props.AvatarImageURL} alt="" loading="lazy" />
		</If>
		<If cond={props.HasAvatarImage == false}>
			{props.Abbreviation}
		</If>
	</span>
}

type MiniMatchupProps struct {
	ID                string
	Href              string
	IsViewer          bool
	ShowLiveIndicator bool
	LiveIndicator     string
	LiveState         string
	Status            string
	Clock             string
	Away              MatchupTeamCard
	Home              MatchupTeamCard
}

func MiniMatchup(props MiniMatchupProps) Node {
	return <article class="mini-matchup" data-live-matchup={props.ID} data-viewer-matchup={props.IsViewer}>
		<a class="mini-matchup__link" href={props.Href} data-gosx-link>
			<div class="mini-matchup__meta">
				<span>
					<span class="live-dot live-dot--bound" aria-hidden="true" data-gosx-live-bind={"matchupIndicator." + props.ID}>{props.LiveIndicator}</span>
					<span data-matchup-status data-gosx-live-bind={"matchupStatus." + props.ID}>{props.Status}</span>
				</span>
				<If cond={props.IsViewer}>
					<span class="mini-matchup__mine mono">YOUR MATCHUP</span>
				</If>
				<span class="mono" data-gosx-live-bind={"matchupLiveState." + props.ID}>{props.LiveState}</span>
				<span class="mono" data-matchup-clock data-gosx-live-bind={"matchupClock." + props.ID}>{props.Clock}</span>
			</div>
			<div class="mini-team">
				<TeamMark {...props.Away}></TeamMark>
				<div>
					<TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={1} overflow="ellipsis" text={props.Away.Name} />
					<TextBlock as="small" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Away.Manager} />
				</div>
				<b class="score" data-score-team={props.Away.ID} data-gosx-live-bind={"scores." + props.Away.ID} data-gosx-live-flash-class="score-flash">{props.Away.Score}</b>
			</div>
			<div class="mini-team">
				<TeamMark {...props.Home}></TeamMark>
				<div>
					<TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={1} overflow="ellipsis" text={props.Home.Name} />
					<TextBlock as="small" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Home.Manager} />
				</div>
				<b class="score" data-score-team={props.Home.ID} data-gosx-live-bind={"scores." + props.Home.ID} data-gosx-live-flash-class="score-flash">{props.Home.Score}</b>
			</div>
		</a>
	</article>
}

// StandingRowProps is the typed spread source for StandingRow (fix,
// registration wave): StandingRow used to declare "props any" and
// re-spread the whole, unmodified props value into strict TeamMark. That
// works for MiniMatchup's TeamMark calls (below) because those spread a
// nested struct *field* (props.Away/props.Home), but spreading "props"
// itself, whole, is different: calling any non-strict ("props any")
// component with a {...} spread first flattens the source struct into a
// map[string]any (route.spreadProps, so the component body can do
// dynamic field access) before "props" is ever bound — and a map can
// never satisfy a strict component's spread boundary afterward
// (strictSpreadProps rejects anything that is not reflect.Struct). This
// was unreachable in this repo's test suite (which never renders the
// .gsx template, only asserts DashboardData's map shape) and in demo
// mode (Viewer never reports signed_in for an anonymous demo visitor),
// so nothing had exercised this render path until the registration
// wave's manual browser verification hit a hard render error here. A
// strict `component` declaration with an explicit prop type sidesteps
// the flattening entirely: StandingRowProps must structurally cover
// StandingTeamCard (page.server.go) since dashboardDivisions' output is
// exactly that shape.
type StandingRowProps struct {
	Rank           string
	Name           string
	Manager        string
	Record         string
	PointsFor      string
	Streak         string
	Tone           string
	Abbreviation   string
	HasAvatarImage bool
	AvatarImageURL string
	IsViewer       bool
}

func StandingRow(props StandingRowProps) Node {
	return <div class="standing-row" data-viewer-team={props.IsViewer}>
		<span class="rank mono">{props.Rank}</span>
		<TeamMark {...props}></TeamMark>
		<div class="standing-team">
			<TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={1} overflow="ellipsis" text={props.Name} />
			<TextBlock as="small" font="400 13px Plus Jakarta Sans" lineHeight={18} maxLines={1} overflow="ellipsis" text={props.Manager} />
		</div>
		<span class="record mono">{props.Record}</span>
		<span class="points mono">{props.PointsFor}</span>
		<span class="streak mono">{props.Streak}</span>
	</div>
}

type ActionCenterActionCard struct {
	ID            string
	Priority      string
	PriorityLabel string
	Label         string
	Detail        string
	Href          string
	DueAt         string
	HasDueAt      bool
	DueLabel      string
	Urgent        bool
	Primary       bool
	NativeNavigation bool
}

type ActionCenterPanelProps struct {
	Stage               string
	IsEntry             bool
	StageLabel          string
	Heading             string
	Summary             string
	HasActions          bool
	ActionCount         int
	Actions             []ActionCenterActionCard
	HasCommissioner     bool
	CommissionerActions []ActionCenterActionCard
	// ArrivalStripShown (J5 F37, coordinator follow-up) renders the
	// first-session arrival strip here, between the masthead header and
	// the task list, rather than as Page()'s own sibling ahead of
	// ActionCenterPanel — TestBrowserMastheadLeadContract measures every
	// route's masthead h1 from #main-content's own top edge and requires
	// them to agree within 16px, and the strip's old position ahead of
	// this component's own <header> pushed home's h1 217px further down
	// than every other route.
	ArrivalStripShown bool
	// WeekLabel, HasUrgent, UrgentCount, UrgentChipLabel: see the doc
	// comment on page.server.go's matching ActionCenterCard fields
	// (Decision 1, J3 F21 / J5 F29, wave E).
	WeekLabel       string
	HasUrgent       bool
	UrgentCount     int
	UrgentChipLabel string
}

func ActionCenterTask(props ActionCenterActionCard) Node {
	return <a
		href={props.Href}
		data-gosx-link
		class={"home-action-center__task home-action-center__task--" + props.Priority}
		data-action-center-task={props.ID}
		data-action-center-priority={props.Priority}
	>
		<span class="home-action-center__task-top">
			<span class="signal-label">{props.PriorityLabel}</span>
			<If cond={props.Primary}>
				<span class="home-action-center__task-marker">PRIMARY</span>
			</If>
			<If cond={props.Urgent}>
				<span class="home-action-center__task-marker home-action-center__task-marker--urgent">URGENT</span>
			</If>
			<If cond={props.HasDueAt}>
				<time class="mono home-action-center__due" dateTime={props.DueAt}>{props.DueLabel}</time>
			</If>
		</span>
		<TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={2} overflow="ellipsis" text={props.Label} />
		<TextBlock as="span" class="home-action-center__task-detail" font="400 15px Plus Jakarta Sans" lineHeight={22} maxLines={3} overflow="ellipsis" text={props.Detail} />
		<span class="home-action-center__task-arrow" aria-hidden="true">→</span>
	</a>
}

func ActionCenterNativeTask(props ActionCenterActionCard) Node {
	return <a
		href={props.Href}
		data-gosx-native
		class={"home-action-center__task home-action-center__task--" + props.Priority}
		data-action-center-task={props.ID}
		data-action-center-priority={props.Priority}
	>
		<span class="home-action-center__task-top">
			<span class="signal-label">{props.PriorityLabel}</span>
			<If cond={props.Primary}>
				<span class="home-action-center__task-marker">PRIMARY</span>
			</If>
			<If cond={props.Urgent}>
				<span class="home-action-center__task-marker home-action-center__task-marker--urgent">URGENT</span>
			</If>
			<If cond={props.HasDueAt}>
				<time class="mono home-action-center__due" dateTime={props.DueAt}>{props.DueLabel}</time>
			</If>
		</span>
		<TextBlock as="strong" font="600 16px Plus Jakarta Sans" lineHeight={22} maxLines={2} overflow="ellipsis" text={props.Label} />
		<TextBlock as="span" class="home-action-center__task-detail" font="400 15px Plus Jakarta Sans" lineHeight={22} maxLines={3} overflow="ellipsis" text={props.Detail} />
		<span class="home-action-center__task-arrow" aria-hidden="true">→</span>
	</a>
}

component ActionCenterPanel(props: ActionCenterPanelProps) {
	return <section class="home-action-center" data-action-center-stage={props.Stage} aria-labelledby="home-action-center-heading">
		{/* Decision 1 (J3 F21, J5 F29, wave E): the h1 used to be the
		    stage's own slogan (for example "TURN PICKS INTO A SEASON."),
		    naming neither the page nor the week — the masthead lead
		    contract (TestBrowserMastheadLeadContract) pins the h1's own
		    vertical offset, not its text, so the h1 now reads "Home ·
		    <week>" and the slogan drops one line to become the lede
		    sentence ahead of the summary. The eyebrow above it keeps its
		    one line (Decision 2: no "00 // " section number, and
		    StageLabel already differs from the new h1's own words, so it
		    stays the masthead's one eyebrow). The urgent chip is new: it
		    repeats app/layout.gsx's rail-attention-chip verbatim (same
		    class, same data.league.attention source) so the desktop
		    header and the rail can never disagree; --masthead-lead/
		    --masthead-title-gap sizing lives on the h1 itself
		    (public/styles.css), so wrapping it changes nothing there. */}
		<header class="home-action-center__header">
			<div>
				<span class="section-index">{props.StageLabel}</span>
				<h1 id="home-action-center-heading">Home · {props.WeekLabel}</h1>
				<If cond={props.IsEntry}><p class="home-action-center__lede">{props.Heading}</p></If>
			</div>
			<span class="home-action-center__status mono">ACTION CENTER</span>
			<If cond={props.HasUrgent}>
				<a
					href="/#home-action-center-tasks"
					data-gosx-link
					class="rail-attention-chip home-action-center__urgent-chip"
					aria-label={props.UrgentChipLabel}
				>
					<span class="rail-attention-chip__count">{props.UrgentCount}</span> URGENT
				</a>
			</If>
		</header>
		<div class="home-action-center__body">
		<If cond={props.HasActions}>
			<div class="home-action-center__tasks" id="home-action-center-tasks" data-action-center-tasks>
				<Each of={props.Actions} as="task">
					<If cond={task.NativeNavigation == false}>
					<ActionCenterTask
						ID={task.ID}
						Priority={task.Priority}
						PriorityLabel={task.PriorityLabel}
						Label={task.Label}
						Detail={task.Detail}
						Href={task.Href}
						DueAt={task.DueAt}
						HasDueAt={task.HasDueAt}
						DueLabel={task.DueLabel}
						Urgent={task.Urgent}
						Primary={task.Primary}
						NativeNavigation={task.NativeNavigation}
					></ActionCenterTask>
					</If>
					<If cond={task.NativeNavigation}>
						<ActionCenterNativeTask
							ID={task.ID}
							Priority={task.Priority}
							PriorityLabel={task.PriorityLabel}
							Label={task.Label}
							Detail={task.Detail}
							Href={task.Href}
							DueAt={task.DueAt}
							HasDueAt={task.HasDueAt}
							DueLabel={task.DueLabel}
							Urgent={task.Urgent}
							Primary={task.Primary}
							NativeNavigation={task.NativeNavigation}
						></ActionCenterNativeTask>
					</If>
				</Each>
			</div>
		</If>
		<If cond={props.HasCommissioner}>
			<aside class="home-action-center__commissioner" data-action-center-commissioner>
				<div>
					<span class="signal-label">COMMISSIONER OVERLAY</span>
					<strong>League controls</strong>
				</div>
				<div class="home-action-center__commissioner-links">
					<Each of={props.CommissionerActions} as="task">
						<If cond={task.NativeNavigation == false}>
						<ActionCenterTask
							ID={task.ID}
							Priority={task.Priority}
							PriorityLabel={task.PriorityLabel}
							Label={task.Label}
							Detail={task.Detail}
							Href={task.Href}
							DueAt={task.DueAt}
							HasDueAt={task.HasDueAt}
							DueLabel={task.DueLabel}
							Urgent={task.Urgent}
							Primary={task.Primary}
							NativeNavigation={task.NativeNavigation}
						></ActionCenterTask>
						</If>
						<If cond={task.NativeNavigation}>
							<ActionCenterNativeTask
								ID={task.ID}
								Priority={task.Priority}
								PriorityLabel={task.PriorityLabel}
								Label={task.Label}
								Detail={task.Detail}
								Href={task.Href}
								DueAt={task.DueAt}
								HasDueAt={task.HasDueAt}
								DueLabel={task.DueLabel}
								Urgent={task.Urgent}
								Primary={task.Primary}
								NativeNavigation={task.NativeNavigation}
							></ActionCenterNativeTask>
						</If>
					</Each>
				</div>
			</aside>
		</If>
		</div>
		{/* First-session guidance follows the current actions, so a live
		    deadline stays visible immediately below the masthead. */}
		<If cond={props.ArrivalStripShown}>
			<section class="score-command arrival-strip" aria-labelledby="home-arrival-heading">
				<header class="section-heading section-heading--split">
					<div>
						<span class="section-index">FIRST SESSION</span>
						<h2 id="home-arrival-heading">Three things before kickoff</h2>
					</div>
					<a href="/arrival-strip/dismiss" data-gosx-native class="access-link" aria-label="Dismiss this strip">Dismiss</a>
				</header>
				<ul class="arrival-strip__list">
					<li><a href="/team" data-gosx-link>Set your lineup →</a></li>
					<li><a href="/players#waivers" data-gosx-link>Check waivers →</a></li>
					<li><a href="/guide" data-gosx-link>Read the rules →</a></li>
				</ul>
			</section>
		</If>
	</section>
}

type TrophyHighlight struct {
	Title string
	Meta string
	Manager string
	ManagerHref string
	HasManager bool
	Value string
	Rule string
	Special bool
	Tier string
}

component TrophyHighlightItem(props: TrophyHighlight) {
	return <li class="pickem-trophy" data-awarded="true" data-special={props.Special} data-tier={props.Tier}>
		<div class="pickem-trophy__body"><strong>{props.Title}</strong><span class="mono">{props.Meta}</span></div>
		<a class="pickem-manager-link" href={props.ManagerHref} data-gosx-link>{props.Manager}</a>
		<span class="scoring-note">{props.Value}</span>
	</li>
}

func Page() Node {
	return <main class="page home-page" id="main-content" data-gosx-revalidate-interval="4s" data-gosx-revalidate-src="/api/league/version">
		<If cond={data.viewer.signed_in == false}>
			<section class="hero-command">
				<div class="hero-command__copy">
					<div class="signal-label">
						<span class="signal-mark" aria-hidden="true"></span>
						LEAGUE SYSTEM // PRIVATE
					</div>
					<p class="hero-kicker">
						{data.league.hero_kicker}
					</p>
					{/* Plain markup, not <TextBlock>: the anonymous/demo hero is the
					    one surface a signed-out visitor must load with ZERO
					    JavaScript (TestHomepageBootstrapAndHubGateOnSignedInAndSeated,
					    page_render_test.go — the bootstrap runtime and the scores-live
					    hub load only once signed_in && has_seat), so bootstrap-mode
					    <TextBlock> is forbidden here. mode="native" was tried and
					    reverted: server/textblock.go's textBlockNativeStyle hardcodes
					    white-space: pre on every native element, and without a
					    maxWidth (this hero has none — it is a fluid-width column, not
					    a fixed one) textlayout.LayoutText never inserts a wrap point,
					    so the browser never wraps it either — a live measurement (a
					    long league name, textflow-wave verification) showed the
					    headline running 1388px wide inside a 375px column and
					    overflowing the whole page. Plain markup's own default
					    white-space: normal already wraps for free, with nothing to
					    clip: there was no CSS truncation here to retire. */}
					<h1 class="display--hero">
						{data.league.name}
						{" "}
						<span>{data.public_entry.headline}</span>
					</h1>
					<p class="entry-status">
						<strong>{data.public_entry.state_label}</strong>
						·
						{data.public_entry.membership_label}
					</p>
					<span class="mono hero-format">{data.league.format_blurb}</span>
					<div class="hero-actions">
						<a href="/login" data-gosx-link class="button button--primary">
							Sign in with Google
							<span aria-hidden="true">→</span>
						</a>
						<a href="/guide" data-gosx-link class="button button--ghost">Read the manager guide</a>
					</div>
					{/* Plain markup, not <TextBlock>: bootstrap mode is forbidden on
					    this signed-out surface (see the h1's own doc comment above),
					    and native mode would flatten <strong> into plain text. No
					    CSS truncation exists on .demo-message to retire either. */}
					<If cond={data.viewer.demo}>
						<p class="demo-message"><strong>REHEARSAL MODE</strong> · All pages open</p>
					</If>
				</div>
				<aside class="draft-transmission" aria-labelledby="draft-event-heading-public">
					<div class="transmission-top">
						<span>Incoming transmission</span>
						<span class="mono">DRAFT EVENT</span>
					</div>
					<div class="chrome-disc" aria-hidden="true">
						<span>{data.league.short_code}</span>
					</div>
					<div class="draft-transmission__body">
						<h2 id="draft-event-heading-public">{data.draft.event_label}</h2>
						<If cond={data.draft.published}>
							<time class="event-date">{data.draft.long_date}</time>
							<div class="event-time">
								<strong>{data.draft.time}</strong>
								<span>{data.draft.timezone}</span>
							</div>
						</If>
						<div class="event-state" role="status">
							<span class="event-state__mark" aria-hidden="true"></span>
							<strong>{data.draft.status_label}</strong>
						</div>
						<If cond={data.draft.published && data.draft.started == false && data.draft.complete == false}><p class="event-note">Commissioner opens the room.</p></If>
					</div>
					<If cond={data.draft.window_reached == false && data.draft.published}>
						<div class="countdown-strip">
							<span>Window in</span>
							<b
								class="mono"
								data-gosx-countdown={data.draft.at}
								data-gosx-countdown-format="dhms"
								data-gosx-countdown-then="revalidate"
							>{data.draft.countdown_label}</b>
						</div>
					</If>
					<If cond={data.draft.window_reached}>
						<div class="countdown-strip">
							<span>Window status</span>
							<b>{data.draft.status_label}</b>
						</div>
					</If>
				</aside>
			</section>
		</If>
		<If cond={data.co_manager_welcome_shown}>
			<p class="flash-message co-manager-welcome" role="status">
				You now co-manage <strong>{data.co_manager_welcome_team_name}</strong> with <strong>{data.co_manager_welcome_primary_first_name}</strong>. You share the roster, the Big Board, and the draft clock.
			</p>
		</If>
		<If cond={data.viewer.signed_in}>
			<ActionCenterPanel {...data.action_center}></ActionCenterPanel>
		</If>
		<If cond={data.viewer.signed_in && data.practice.allowed}>
			<section class="score-command practice-invite-card" aria-labelledby="home-practice-heading">
				<header class="section-heading section-heading--split">
					<div>
						<span class="section-index">DRAFT // PRACTICE</span>
						<h2 id="home-practice-heading">Practice the draft room</h2>
					</div>
				</header>
				<a href={data.practice.href} data-gosx-link class="access-link">Open the practice draft →</a>
			</section>
		</If>
		<If cond={data.viewer.signed_in && data.has_seat && data.announcements_empty == false}>
			<section class="score-command" id="commissioner-notes">
				<header class="section-heading section-heading--split">
					<div>
						<span class="section-index">ANNOUNCEMENTS</span>
						<h2>From the commissioner</h2>
					</div>
				</header>
				<div class="announcement-list">
					<Each of={data.announcements} as="note">
						<article class="announcement-item">
							<p>{note.body}</p>
							<small class="mono">
								{note.posted_by}
								·
								{note.posted_at}
							</small>
						</article>
					</Each>
				</div>
			</section>
		</If>
		<If cond={data.viewer.signed_in && data.has_seat}>
			<section class="home-pulse-grid" aria-label="Your league snapshot">
				<a href="/team" data-gosx-link class="home-pulse-card">
					<span class="section-index">YOUR CLUB</span>
					<strong>{data.home_pulse.team_name}</strong>
					<span class="home-pulse-card__meta mono">
						{data.home_pulse.team_record}
						<If cond={data.home_pulse.has_team_rank}> · #{data.home_pulse.team_rank}</If>
						<If cond={data.home_pulse.has_team_pf}> · {data.home_pulse.team_points_for} PF</If>
					</span>
				</a>
				<a href="/pickem" data-gosx-link class="home-pulse-card" data-pulse-urgent={data.home_pulse.pickem_urgent}>
					<span class="section-index">{data.home_pulse.pickem_title}</span>
					<strong>{data.home_pulse.pickem_status}</strong>
					<span class="home-pulse-card__meta mono">{data.home_pulse.pickem_record}</span>
				</a>
				<a href={data.home_pulse.roster_href} data-gosx-link class="home-pulse-card" data-pulse-urgent={data.home_pulse.has_roster_traffic}>
					<span class="section-index">ROSTER &amp; TRADES</span>
					<strong>{data.home_pulse.roster_label}</strong>
					<span class="home-pulse-card__meta mono">Waivers, claims &amp; trade desk →</span>
				</a>
				<a href={data.home_pulse.locker_href} data-gosx-link class="home-pulse-card">
					<span class="section-index">LOCKER ROOM</span>
					<If cond={data.home_pulse.locker_has_post}>
						<strong>{data.home_pulse.locker_author}</strong>
						<span class="home-pulse-card__meta">{data.home_pulse.locker_snippet}</span>
					</If>
					<If cond={data.home_pulse.locker_has_post == false}>
						<strong>League board</strong>
						<span class="home-pulse-card__meta">{data.home_pulse.locker_snippet}</span>
					</If>
				</a>
			</section>
		<section class="score-command" data-live-root data-gosx-live-src="/api/live/week" data-gosx-live-interval={data.live_interval} data-gosx-live-on="scores:changed roster:changed" data-gosx-live-hub="scores-live">
			<header class="section-heading section-heading--split">
				<div>
					<span class="section-index">THIS WEEK // LIVE SCOREBOARD</span>
					<h2>{data.live.week_label} matchups</h2>
				</div>
				<div class="sync-state" role="status" aria-live="polite">
					<span class="live-dot live-dot--bound" aria-hidden="true" data-gosx-live-bind="liveIndicator">{data.live.live_indicator}</span>
					<span data-live-status data-gosx-live-bind="liveStatus">{data.live.live_status}</span>
				</div>
			</header>
			<If cond={data.featured_empty}>
				<div class="empty-tape">
					<strong>SEASON NOT STARTED</strong>
					<p>
						Matchups appear in NFL week
						{data.season_start_week}.
					</p>
				</div>
			</If>
			<div class="featured-score-grid">
				<Each of={data.featured} as="matchup">
					<MiniMatchup {...matchup}></MiniMatchup>
				</Each>
			</div>
			<div class="score-ticker" aria-label="Matchup scoreboard status">
				<span>SCOREBOARD</span>
				<p>
					<span data-gosx-live-bind="weekLabel">{data.live.week_label}</span> //
					<span data-gosx-live-bind="status">{data.live.status}</span> //
					<span data-gosx-live-bind="refreshLabel">{data.live.refresh_label}</span>
				</p>
				<a href="/matchups" data-gosx-link>All matchups →</a>
			</div>
		</section>
		<div class="dashboard-split">
			<section class="standings-panel">
				<header class="section-heading">
					<span class="section-index">STANDINGS</span>
					<h2>{data.standings_title}</h2>
					<p>{data.standings_note}</p>
				</header>
				<If cond={data.standings_available}>
					<div class="standing-labels mono" aria-hidden="true">
						<span>RK</span>
						<span>CLUB</span>
						<span>W–L</span>
						<span>PF</span>
						<span>FORM</span>
					</div>
					<div class="standings-list">
						<Each of={data.divisions} as="division">
							<div class="division-group">
								<span class="division-heading mono">{division.Name}</span>
								<Each of={division.Teams} as="team">
									<StandingRow {...team}></StandingRow>
								</Each>
							</div>
						</Each>
					</div>
				</If>
				<If cond={data.standings_available == false}>
					<div class="empty-tape">
						<strong>{data.standings_empty_title}</strong>
						<p>{data.standings_note}</p>
					</div>
				</If>
			</section>
			<aside class="activity-panel">
				<div class="activity-panel__header">
					<span class="section-index">LEAGUE ACTIVITY</span>
					<a href="/activity" data-gosx-link class="access-link">All activity →</a>
				</div>
				<h2>Recent league moves</h2>
				<div class="activity-feed">
					<If cond={data.transactions_empty}>
						<div class="empty-tape">
							<strong>NO TRANSACTIONS YET</strong>
							<p>
								The wire opens after the draft.
							</p>
						</div>
					</If>
					<Each of={data.transactions} as="move">
						<div class="activity-item">
							<time class="mono">{move.time}</time>
							<p>
								<strong>{move.team}</strong>
								{move.action}
								<b>{move.player}</b>
							</p>
						</div>
					</Each>
				</div>
			</aside>
		</div>
		</If>
		<If cond={data.viewer.signed_in}>
			<section class="score-command achievement-highlights" aria-labelledby="achievement-highlights-heading">
				<header class="section-heading section-heading--split">
					<div><span class="section-index">LEAGUE HQ // ACHIEVEMENTS</span><h2 id="achievement-highlights-heading">Latest league awards</h2></div>
					<a href="/trophies?view=catalog" data-gosx-link class="access-link">Trophy catalog →</a>
				</header>
				<If cond={data.has_trophy_highlights == false}><p class="scoring-note">No trophies yet. They appear after the first week closes.</p></If>
				<If cond={data.has_trophy_highlights}>
					<p class="scoring-note">Week {data.trophy_highlight_week} highlights</p>
					<If cond={data.has_special_trophy_highlights}>
						<div class="achievement-special-callout">
							<h3><span class="position-chip achievement-special">SPECIAL</span> Special teams stepped up</h3>
							<ul class="pickem-trophies achievement-grid" aria-label="Special teams achievements this week">
								<Each of={data.special_trophy_highlights} as="award"><TrophyHighlightItem {...award}></TrophyHighlightItem></Each>
							</ul>
							<If cond={data.has_special_trophy_more}>
								<a href="/trophies" data-gosx-link class="access-link">+{data.special_trophy_more} more special-teams awards this week →</a>
							</If>
						</div>
					</If>
					<ul class="pickem-trophies achievement-grid" aria-label="Latest league awards">
						<Each of={data.trophy_highlights} as="award"><TrophyHighlightItem {...award}></TrophyHighlightItem></Each>
					</ul>
				</If>
			</section>
		</If>
		<If cond={data.viewer.signed_in && data.playoff_truth.season_phase == "preseason"}>
			<section class="score-command playoff-truth-card playoff-truth-card--compact" aria-labelledby="home-playoff-truth-heading">
				<p id="home-playoff-truth-heading"><span class="position-chip">{data.playoff_truth.status_label}</span> {data.playoff_truth.headline} — bracket truth opens after the regular season. <a href="/playoffs" data-gosx-link class="access-link">Open Playoff Hub →</a> <a href="/matchups" data-gosx-link class="access-link">Open Matchups →</a></p>
			</section>
		</If>
		<If cond={data.viewer.signed_in && data.playoff_truth.season_phase != "preseason"}>
		<section class="score-command playoff-truth-card" aria-labelledby="home-playoff-truth-heading">
			<header class="section-heading section-heading--split">
				<div><span class="section-index">POSTSEASON // SHARED TRUTH</span><h2 id="home-playoff-truth-heading">{data.playoff_truth.headline}</h2></div>
				<span class="position-chip">{data.playoff_truth.status_label}</span>
			</header>
			<p>{data.playoff_truth.detail}</p>
			<If cond={data.playoff_truth.recovery != ""}><p class="scoring-note"><strong>RECOVERY:</strong> {data.playoff_truth.recovery}</p></If>
			<If cond={data.playoff_truth.has_matchups}>
				<div class="pool-stats"><div class="pool-stat"><span>Round</span><b class="mono">{data.playoff_truth.current_round}</b></div><div class="pool-stat"><span>Next matchups</span><b class="mono">{data.playoff_truth.next_matchup_count}</b></div><div class="pool-stat"><span>Final week</span><b class="mono">{data.playoff_truth.final_week}</b></div></div>
			</If>
			<a href="/playoffs" data-gosx-link class="access-link">Open Playoff Hub →</a>
			<a href="/matchups" data-gosx-link class="access-link">Open Matchups and bracket truth →</a>
			<If cond={data.viewer.is_commissioner}><a href="/admin?section=playoffs#admin-playoffs" data-gosx-link class="access-link">Open commissioner controls →</a></If>
		</section>
		</If>
		<If cond={data.viewer.signed_in && data.playoff_dfs_summary.enabled}>
			<section class="score-command playoff-dfs-callout-home" aria-labelledby="home-playoff-dfs-heading">
				<header class="section-heading section-heading--split">
					<div><span class="section-index">{"PLAYOFF BLITZ // " + data.playoff_dfs_summary.slate_label}</span><h2 id="home-playoff-dfs-heading">Postseason DFS</h2></div>
					<span class="position-chip">{"9 SEATS"}</span>
				</header>
				<p>{data.playoff_dfs_summary.filled_count + " of 9 seats filled · Overall " + data.playoff_dfs_summary.overall_points + " pts"}</p>
				<a href="/dfs" data-gosx-link class="access-link">Open Playoff Blitz →</a>
				<a href="/superbowl" data-gosx-link class="access-link">Open Super Bowl Knockout →</a>
			</section>
		</If>
		<If cond={data.viewer.signed_in && data.draft.complete}>
			<section class="score-command draft-results-card" aria-labelledby="home-draft-results-heading">
				<header class="section-heading section-heading--split">
					<div>
						<span class="section-index">DRAFT // COMPLETE</span>
						<h2 id="home-draft-results-heading">Draft results</h2>
					</div>
				</header>
				<If cond={data.draft_first_pick_has}><p>First pick: {data.draft_first_pick_name} · {data.draft_first_pick_label}</p></If>
				<a href="/draft/results" data-gosx-link class="access-link">Open Draft results →</a>
			</section>
		</If>
	</main>
}
