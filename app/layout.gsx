package app

// WeeklyAwardView mirrors the league viewer's active award shape. These are
// last week's honors and intentionally expire from the account badge when the
// following NFL week ends; the permanent history lives in /team's trophy case.
type WeeklyAwardView struct {
	Icon   string
	Title  string
	Label  string
	Detail string
}

// PrimaryNavigation is the single typed information architecture for every
// authenticated/demo navigation surface. Desktop rail, enhanced mobile
// dialog, and static no-JavaScript mobile disclosure all invoke this exact
// component so their groups, order, labels, and role gates cannot drift.
//
// Every link's title attribute (wave-6 audit item 10) repeats its own
// visible label. body:has(.draft-shell) .site-rail:not(:hover,
// :focus-within) (public/styles.css) collapses the rail to its 4rem icon
// column at rest, hiding every navigation-link's text and leaving only its
// two-digit index visible — title gives that collapsed state a native
// hover/focus tooltip naming the destination without touching the
// existing hover/focus expansion rule that already restores the full
// label on approach.
type PrimaryNavigationProps struct {
	SignedIn      bool
	HasSeat       bool
	SeatsOpen     bool
	CanClaimSeat  bool
	Commissioner  bool
	Initials      string
	TeamName      string
	CSRFToken     string
	// PickemHot/TradesHot and their AttentionText counterparts (build item
	// 2, rail-dot leftover) come pre-shaped from
	// data.league.attention.{pickem,trades}_hot/_attention_text
	// (internal/league/service.go attentionMap): PrimaryNavigation is a
	// legacy (non-island) GoSX component, and the Phase 4
	// filter()/startsWith() expression forms only lower for //gosx:island
	// bytecode, never the server-rendered legacy runtime — so the
	// route-prefix match against attention.items happens once in Go, not
	// per render here.
	PickemHot           bool
	PickemAttentionText string
	TradesHot           bool
	TradesAttentionText string
	// IsCoManager (F11b) names a shared seat's non-primary manager beside
	// the team name in every PrimaryNavigation call site (desktop rail,
	// mobile-enhanced dialog, no-JS static disclosure), from
	// data.viewer.is_co_manager (Service.Viewer). Deliberately one-sided:
	// a primary manager never gets a matching "PRIMARY" chip, which the
	// finding calls out as noise for the common case.
	IsCoManager bool
	// DisplayName (J5 F34, 2026-09-04 audit) is data.viewer.name, the
	// rail badge's own fallback when TeamName is empty — a seatless
	// member's .user-name used to bind to TeamName alone, rendering
	// blank beside the initials chip: the one place the chrome could
	// confirm "you are signed in as <name>" said nothing at all.
	DisplayName string
	// DraftComplete (wave 7, item 6) comes from data.league.draft_complete
	// (leagueMap, internal/league/service.go) — the same "one map every
	// page's data function already includes" property PickemHot/TradesHot
	// rely on — and gates the "Draft results" destination in the game-day
	// group below: truthful state, never shown before the draft is
	// actually complete.
	DraftComplete bool
	// RoleCommissioner/RoleManager/RoleNoSeat (J5 F36) are precomputed,
	// mutually exclusive booleans — a strict component's <If cond> only
	// accepts a bare bool field, never a compound expression, so the
	// three-way "commissioner, else seated manager, else no seat" choice
	// is resolved once per call site (Commissioner/HasSeat are already
	// available there) rather than here. A commissioner who also holds a
	// seat reads as "Commissioner": the chrome names the more powerful of
	// the two roles, not both.
	RoleCommissioner bool
	RoleManager      bool
	RoleNoSeat       bool
	HasActiveAwards  bool
	ActiveAwards     []WeeklyAwardView
}

// PrimaryNavigation's sign-out form posts to /auth/logout as a plain,
// unmanaged (data-gosx-managed="false") full-page submission — the same
// shape team/page.gsx's own avatar-upload form uses. POST /auth/logout is a
// raw http.HandlerFunc that always answers a plain 303 to /login with a
// rotated session cookie, never JSON. GoSX's managed-form runtime only
// performs a soft navigation when the parsed JSON result carries a
// "redirect" field (client/runtime/host/navigation.ts); a managed fetch
// instead followed the redirect itself, received HTML it could not parse as
// JSON, and left the browser on the current page with a generic "Action
// completed." toast and no URL change. Opting out lets the browser submit
// the form and follow the 303 natively.
func PrimaryNavigation(props PrimaryNavigationProps) Node {
	return <div class="primary-navigation">
		<nav class="primary-navigation__groups" aria-label="Primary navigation">
			<div class="navigation-group" data-navigation-group="today">
				<p class="navigation-group__label mono">TODAY</p>
				<Link href="/" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Home">
					<span class="navigation-link__index mono">01</span>
					Home
				</Link>
				<If cond={props.HasSeat && props.PickemHot}>
					<Link href="/pickem" class="navigation-link navigation-link--hot" prefetch="intent" data-gosx-view-transition="true" title="Pick'em">
						<span class="navigation-link__index mono">02</span>
						Pick'em
						<span class="visually-hidden">{props.PickemAttentionText}</span>
					</Link>
				</If>
				<If cond={(props.HasSeat && props.PickemHot) == false}>
					<Link href="/pickem" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Pick'em">
						<span class="navigation-link__index mono">02</span>
						Pick'em
					</Link>
				</If>
				<Link href="/matchups" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Matchups">
					<span class="navigation-link__index mono">03</span>
					Matchups
				</Link>
				<Link href="/playoffs" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Playoffs">
					<span class="navigation-link__index mono">04</span>
					Playoffs
				</Link>
			</div>
			<div class="navigation-group" data-navigation-group="my-team">
				{/* F5 disables Team terminal and Big Board with a "Needs a
				    franchise seat" reason for a seatless viewer — but never
				    for a seatless COMMISSIONER (props.Commissioner), who
				    already has intervention access to any team's terminal
				    independent of holding a personal seat (the same
				    props.HasSeat || props.Commissioner gate Trades already
				    uses below). */}
				<If cond={props.HasSeat}>
					<p class="navigation-group__label mono">MY TEAM</p>
				</If>
				<If cond={props.HasSeat == false}>
					<p class="navigation-group__label mono">TEAM</p>
				</If>
				<If cond={props.HasSeat || props.Commissioner}>
					<Link href="/team" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Team terminal">
						<span class="navigation-link__index mono">05</span>
						Team terminal
					</Link>
				</If>
				<If cond={props.HasSeat == false && props.Commissioner == false && props.SeatsOpen && props.CanClaimSeat}>
					<Link href="/join" class="navigation-link navigation-link--hot" prefetch="intent" data-gosx-view-transition="true" title="Join a team">
						<span class="navigation-link__index mono">05</span>
						Join a team
					</Link>
				</If>
				<If cond={props.HasSeat == false && props.Commissioner == false && (props.SeatsOpen == false || props.CanClaimSeat == false)}>
					<div class="navigation-link navigation-link--disabled" aria-disabled="true" title="Team terminal — needs a franchise seat" aria-label="Team terminal — needs a franchise seat">
						<span class="navigation-link__row">
							<span class="navigation-link__index mono">05</span>
							Team terminal
						</span>
						<small class="navigation-link__reason">Needs a franchise seat</small>
					</div>
				</If>
				<If cond={props.HasSeat || props.Commissioner}>
					<Link href="/board" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Big Board">
						<span class="navigation-link__index mono">06</span>
						Big Board
					</Link>
				</If>
				<If cond={props.HasSeat == false && props.Commissioner == false}>
					<div class="navigation-link navigation-link--disabled" aria-disabled="true" title="Big Board — needs a franchise seat" aria-label="Big Board — needs a franchise seat">
						<span class="navigation-link__row">
							<span class="navigation-link__index mono">06</span>
							Big Board
						</span>
						<small class="navigation-link__reason">Needs a franchise seat</small>
					</div>
				</If>
				<If cond={props.HasSeat || props.SignedIn}>
					<Link href="/players" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Player pool">
						<span class="navigation-link__index mono">07</span>
						Player pool
					</Link>
				</If>
				<If cond={(props.HasSeat || props.Commissioner) && props.HasSeat && props.TradesHot}>
					<Link href="/trades" class="navigation-link navigation-link--hot" prefetch="intent" data-gosx-view-transition="true" title="Trades">
						<span class="navigation-link__index mono">08</span>
						Trades
						<span class="visually-hidden">{props.TradesAttentionText}</span>
					</Link>
				</If>
				<If cond={(props.HasSeat || props.Commissioner) && (props.HasSeat && props.TradesHot) == false}>
					<Link href="/trades" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Trades">
						<span class="navigation-link__index mono">08</span>
						Trades
					</Link>
				</If>
			</div>
			<div class="navigation-group" data-navigation-group="game-day">
				<p class="navigation-group__label mono">GAME DAY</p>
				<Link href="/draft" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Draft">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono">09</span></If>
					Draft
				</Link>
				<If cond={props.DraftComplete}>
					<Link href="/draft/results" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Draft results">
						<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono">10</span></If>
						Draft results
					</Link>
				</If>
				<Link href="/blitz" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Preseason Blitz">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>11</If><If cond={props.DraftComplete == false}>10</If></span></If>
					Preseason Blitz
				</Link>
				<Link href="/dfs" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Playoff Blitz">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>12</If><If cond={props.DraftComplete == false}>11</If></span></If>
					Playoff Blitz
				</Link>
				<Link href="/superbowl" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Super Bowl Knockout">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>13</If><If cond={props.DraftComplete == false}>12</If></span></If>
					Super Bowl Knockout
				</Link>
			</div>
			<div class="navigation-group" data-navigation-group="league">
				<p class="navigation-group__label mono">LEAGUE</p>
				<Link href="/wire" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Signal Wire">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>14</If><If cond={props.DraftComplete == false}>13</If></span></If>
					Signal Wire
				</Link>
				<Link href="/activity" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Activity">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>15</If><If cond={props.DraftComplete == false}>14</If></span></If>
					Activity
				</Link>
				<Link href="/locker" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Locker Room">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>16</If><If cond={props.DraftComplete == false}>15</If></span></If>
					Locker Room
				</Link>
				<Link href="/scoring" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Rules & scoring">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>17</If><If cond={props.DraftComplete == false}>16</If></span></If>
					Rules &amp; scoring
				</Link>
				<Link href="/trophies" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="Trophies">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>18</If><If cond={props.DraftComplete == false}>17</If></span></If>
					Trophies
				</Link>
			</div>
			<div class="navigation-group" data-navigation-group="help">
				<p class="navigation-group__label mono">HELP</p>
				<Link href="/guide" class="navigation-link navigation-link--guide" prefetch="intent" data-gosx-view-transition="true" title="Manager guide">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>19</If><If cond={props.DraftComplete == false}>18</If></span></If>
					Manager guide
				</Link>
				<Link href="/help" class="navigation-link navigation-link--guide" prefetch="intent" data-gosx-view-transition="true" title="Help center">
					<If cond={props.HasSeat || props.Commissioner}><span class="navigation-link__index mono"><If cond={props.DraftComplete}>20</If><If cond={props.DraftComplete == false}>19</If></span></If>
					Help center
				</Link>
			</div>
			<If cond={props.Commissioner}>
				<div class="navigation-group" data-navigation-group="commissioner">
					<p class="navigation-group__label mono">COMMISSIONER</p>
					<Link href="/commissioner" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="All leagues">
						<span class="navigation-link__index mono"><If cond={props.DraftComplete}>21</If><If cond={props.DraftComplete == false}>20</If></span>
						All leagues
					</Link>
					<Link href="/admin" class="navigation-link" prefetch="intent" data-gosx-view-transition="true" title="League settings">
						<span class="navigation-link__index mono"><If cond={props.DraftComplete}>22</If><If cond={props.DraftComplete == false}>21</If></span>
						League settings
					</Link>
				</div>
			</If>
		</nav>
		<div class="navigation-account">
			<If cond={props.SignedIn}>
				<div class="user-badge">
					<span class="user-chip mono">{props.Initials}</span>
					<div class="user-identity">
					{/* comb — linden (2026-09-07), J5 F34: TeamName alone
					    left this blank for a seatless member — the one
					    place the chrome could confirm "you are signed
					    in as <name>" said nothing. DisplayName
					    (data.viewer.name) is the fallback; "No franchise
					    yet" covers the (practically unreachable, since a
					    signed-in viewer.name always resolves) case
					    where even that is empty.
					    Coordinator follow-up on J5 F36: a one-word team
					    name ("In Shedeur Time" once rendered "IN / SHED /
					    EUR / TIME") broke mid-word inside the rail's own
					    narrow column — the block wrapped with no line
					    limit at all (.navigation-account .user-name's
					    own overflow-wrap: anywhere, below). maxLines=2 +
					    overflow="ellipsis" clamps it at a real line
					    boundary instead. */}
					<If cond={props.TeamName != ""}>
						<TextBlock as="span" class="user-name" font="600 13px IBM Plex Mono" lineHeight={18} maxLines={2} overflow="ellipsis" text={props.TeamName} />
					</If>
					<If cond={props.TeamName == "" && props.DisplayName != ""}>
						<TextBlock as="span" class="user-name" font="600 13px IBM Plex Mono" lineHeight={18} maxLines={2} overflow="ellipsis" text={props.DisplayName} />
					</If>
					<If cond={props.TeamName == "" && props.DisplayName == ""}>
						<span class="user-name">No franchise yet</span>
					</If>
					<If cond={props.IsCoManager}>
						<span class="user-role-chip mono">CO-MANAGER</span>
					</If>
					{/* J5 F36, coordinator follow-up: the role used to sit
					    inline after the name ("Pale moon · Manager"),
					    sharing the same narrow line and forcing the name
					    to wrap around it. It now sits on its own line
					    under the name, small and muted, with no leading
					    separator — a wrapped/stacked block, not an inline
					    phrase, needs no dot to read as one unit. */}
					<span class="user-role mono">
						<If cond={props.RoleCommissioner}>Commissioner</If>
						<If cond={props.RoleManager}>Manager</If>
						<If cond={props.RoleNoSeat}>No seat</If>
					</span>
					<If cond={props.HasActiveAwards}>
						<div class="user-weekly-awards" aria-label="Last week's awards">
							<Each of={props.ActiveAwards} as="award">
								<a href="/team#trophy-case" data-gosx-link class="user-weekly-award" title={award.Detail} aria-label={award.Label + ": " + award.Detail}>
									<span aria-hidden="true">{award.Icon}</span>
									{award.Title}
								</a>
							</Each>
						</div>
					</If>
					</div>
				</div>
				<Link href="/settings" class="access-link">Notification settings</Link>
				<form method="post" action="/auth/logout" data-gosx-managed="false" data-gosx-native>
					<input type="hidden" name="csrf_token" value={props.CSRFToken}></input>
					<button class="access-link" type="submit">Sign out</button>
				</form>
			</If>
			<If cond={props.SignedIn == false}>
				<div class="user-badge">
					<span class="user-chip mono">{props.Initials}</span>
					<span class="user-name">Rehearsal seat</span>
				</div>
				<a href="/login" data-gosx-link class="access-link">
					<span class="signal-mark" aria-hidden="true"></span>
					Sign in
				</a>
			</If>
		</div>
	</div>
}

// PageActionBarProps is the strict prop boundary PageActionBar (below)
// reads; Layout builds it straight from data.primary_action (any page's
// own Load()-returned data map may set that key — see PageActionBar's own
// doc comment for the full contract Layout imposes on it).
type PageActionBarProps struct {
	Label string
	Href  string
	Kind  string
	Form  string
	Tone  string
}

// PageActionBar is the phone-only thumb-zone slot for a page's single most
// important action (wave 7b mobile-foundation audit, item 11 — larch). A
// page opts in by setting a "primary_action" key on its OWN Load()-
// returned data map; Layout (below) only reads that key and never sets it
// itself. /team is the first page to wire it (elm — internal/league/
// service.go's teamPrimaryAction), gated behind data.primary_action.label:
// a missing "primary_action" key altogether (every other page, still, as
// of this wave), a nil value, and teamPrimaryAction's own explicit "no
// verb yet" map{} all read back with an empty label the same way, so all
// three collapse to the identical "no bar" outcome with no special-casing
// required here — label doubles as the presence flag on purpose, rather
// than a separate boolean field a producer could set inconsistently with
// the rest of the map.
//
// The primary_action contract:
//
//	primary_action: {
//	  label: string             // the control's own visible text — "" (or
//	                              // the key/value absent entirely) means
//	                              // "no primary action on this page," and
//	                              // renders no bar at all
//	  href:  string              // required when kind == "link"; ignored
//	                              // otherwise
//	  kind:  "link" | "submit"   // "link" renders <a data-gosx-link>, a
//	                              // plain same-document navigation; "submit"
//	                              // renders <button type="submit" form="...">
//	  form:  string               // required when kind == "submit": the id
//	                              // of a <form> element ELSEWHERE on the
//	                              // page (this bar renders outside any
//	                              // page-owned <form>, being shared chrome).
//	                              // The HTML form="" attribute is a native,
//	                              // browser-resolved association — it works
//	                              // with a GoSX-managed form exactly like an
//	                              // unmanaged one, and with no JavaScript at
//	                              // all, since the browser (not a script)
//	                              // wires the submit to that form by id.
//	  tone:  "primary" | "neutral" // presentation only, no behavior change
//	}
//
// Fixed, 56px tall with a 44px control inside it (the mobile touch floor —
// see public/styles.css item 1/2), positioned directly above .app-tabbar
// (never stacked under or over it) and env(safe-area-inset-bottom)-aware
// through that same tab bar's own reserved height; public/styles.css's own
// body:has(.page-action-bar) rule grows .site-frame's bottom padding by
// this bar's own height so page content already scrolls clear of it,
// exactly as it already does for .app-tabbar alone. Hidden entirely above
// the phone breakpoint: a mouse/keyboard viewer already has the page's own
// inline call to action in easy reach and needs no thumb-zone duplicate.
func PageActionBar(props PageActionBarProps) Node {
	return <div class={"page-action-bar page-action-bar--" + props.Tone}>
		<If cond={props.Kind == "submit"}>
			<button form={props.Form} type="submit" class="page-action-bar__link">{props.Label}</button>
		</If>
		<If cond={props.Kind != "submit"}>
			<a href={props.Href} data-gosx-link class="page-action-bar__link">{props.Label}</a>
		</If>
	</div>
}

// Layout renders the persistent chrome around every route's <Slot/>.
//
// The rail-head and mobile-navigation-enhanced attention chips (gap-audit
// item 6, wave 4 — linden) are a distinct region from sycamore's own new
// mobile bottom bar elsewhere in this file — see that work for the
// four-slot bar itself. Both chips are gated three ways: has_seat (a
// seatless visitor has no team-scoped task this list could name),
// attention.has_items (an honest empty state renders no chip at all,
// never "0 URGENT"), and demo == false (wave-6 audit item 1: an
// anonymous visitor on a DEMO_MODE deployment gets has_seat: true from
// Viewer's own signed-out branch — internal/league/service.go — purely so
// the rehearsal dashboard has something to show; that visitor has no real
// Action Center to visit, so the chip must key off demo specifically, not
// has_seat alone). data.league.attention is internal/league/
// service.go's leagueMap() addition — see that function's own doc
// comment for why it is league-wide, not per-viewer. Both chips link to
// the Action Center task list so the urgent work is visible after the jump.
func Layout() Node {
	return <div class="app-shell">
		<a class="skip-link" href="#main-content">Skip to league content</a>
		<div class="ambient-grid" aria-hidden="true"></div>
		<div
			class="toast-stack"
			data-gosx-toast-host
			aria-live="polite"
			aria-relevant="additions"
			aria-label="Action notifications"
		></div>
		<If cond={data.viewer.signed_in || data.viewer.demo}>
			<aside
				class="site-rail navigation-surface navigation-surface--desktop"
				data-navigation-surface="desktop"
			>
				<div class="rail-head">
					<a href="/" data-gosx-link class="site-brand" aria-label={data.league.name + " league home"}>
						<span class="brand-badge">{data.league.short_code}</span>
						<span class="brand-copy">
							<TextBlock mode="native" as="strong" font="400 24px Archivo Black" lineHeight={28} maxWidth={200} maxLines={2} overflow="ellipsis" text={data.league.name} />
							<small>{data.league.tagline}</small>
						</span>
					</a>
					{/* This chip is the desktop rail's own copy. The mobile-enhanced
					    bar below renders an identical chip from the same
					    attention fields, so the two never double up on one
					    viewport. */}
					<If cond={data.viewer.has_seat && data.league.attention.has_items && data.viewer.demo == false}>
						<a
							href="/#home-action-center-tasks"
							data-gosx-link
							class="rail-attention-chip"
							aria-label={data.league.attention.chip_label}
						>
							<span class="rail-attention-chip__line">
								<span class="signal-mark" aria-hidden="true"></span>
								ACTION CENTER
							</span>
							<span class="rail-attention-chip__line"><span class="rail-attention-chip__count">{data.league.attention.urgent_count}</span> URGENT</span>
						</a>
					</If>
				</div>
				<PrimaryNavigation
					SignedIn={data.viewer.signed_in}
					HasSeat={data.viewer.has_seat}
					SeatsOpen={data.league.fantasy_seats_open}
					CanClaimSeat={data.viewer.seat_claim_eligible}
					Commissioner={data.viewer.is_commissioner}
					Initials={data.viewer.initials}
					TeamName={data.viewer.team_name}
					DisplayName={data.viewer.name}
					CSRFToken={csrf.token}
					PickemHot={data.league.attention.pickem_hot}
					PickemAttentionText={data.league.attention.pickem_attention_text}
					TradesHot={data.league.attention.trades_hot}
					TradesAttentionText={data.league.attention.trades_attention_text}
					DraftComplete={data.league.draft_complete}
					IsCoManager={data.viewer.is_co_manager}
					RoleCommissioner={data.viewer.is_commissioner}
					RoleManager={data.viewer.is_commissioner == false && data.viewer.has_seat}
					RoleNoSeat={data.viewer.is_commissioner == false && data.viewer.has_seat == false}
					HasActiveAwards={data.viewer.has_active_awards}
					ActiveAwards={data.viewer.active_awards}
				></PrimaryNavigation>
			</aside>
			<header class="mobile-navigation-enhanced" data-navigation-surface="mobile-enhanced-bar">
				<a href="/" data-gosx-link class="mobile-brand" aria-label={data.league.name + " league home"}>
					<span class="brand-badge">{data.league.short_code}</span>
					<TextBlock mode="native" as="strong" font="400 15px Archivo Black" lineHeight={18} maxWidth={160} maxLines={2} overflow="ellipsis" text={data.league.name} />
				</a>
				<If cond={data.viewer.has_seat && data.league.attention.has_items && data.viewer.demo == false}>
					<a
						href="/#home-action-center-tasks"
						data-gosx-link
						class="rail-attention-chip rail-attention-chip--mobile"
						aria-label={data.league.attention.chip_label}
					>
						<span class="signal-mark" aria-hidden="true"></span>
						{data.league.attention.urgent_count} URGENT
					</a>
				</If>
				<button
					type="button"
					class="mobile-navigation-open"
					aria-label="Open league navigation"
					aria-controls="primary-navigation-dialog"
					aria-expanded="false"
					data-gosx-disclosure-target="#primary-navigation-dialog"
				>
					<span aria-hidden="true"></span>
				</button>
			</header>
			<div
				class="mobile-navigation-backdrop"
				data-gosx-disclosure-backdrop="#primary-navigation-dialog"
				hidden
				aria-hidden="true"
			></div>
			<aside
				id="primary-navigation-dialog"
				class="mobile-navigation-dialog"
				data-navigation-surface="mobile-enhanced-dialog"
				data-gosx-disclosure
				data-gosx-disclosure-modal
				hidden
				role="dialog"
				aria-modal="true"
				aria-labelledby="primary-navigation-title"
			>
				<div class="mobile-navigation-dialog__head">
					<div>
						<span class="brand-badge">{data.league.short_code}</span>
						<h2 id="primary-navigation-title">League navigation</h2>
					</div>
					<button
						type="button"
						class="mobile-navigation-close"
						aria-label="Close league navigation"
						data-gosx-disclosure-close="#primary-navigation-dialog"
						data-gosx-disclosure-initial-focus
					>
						<span aria-hidden="true">&#10005;</span>
					</button>
				</div>
				<PrimaryNavigation
					SignedIn={data.viewer.signed_in}
					HasSeat={data.viewer.has_seat}
					SeatsOpen={data.league.fantasy_seats_open}
					CanClaimSeat={data.viewer.seat_claim_eligible}
					Commissioner={data.viewer.is_commissioner}
					Initials={data.viewer.initials}
					TeamName={data.viewer.team_name}
					DisplayName={data.viewer.name}
					CSRFToken={csrf.token}
					PickemHot={data.league.attention.pickem_hot}
					PickemAttentionText={data.league.attention.pickem_attention_text}
					TradesHot={data.league.attention.trades_hot}
					TradesAttentionText={data.league.attention.trades_attention_text}
					DraftComplete={data.league.draft_complete}
					IsCoManager={data.viewer.is_co_manager}
					RoleCommissioner={data.viewer.is_commissioner}
					RoleManager={data.viewer.is_commissioner == false && data.viewer.has_seat}
					RoleNoSeat={data.viewer.is_commissioner == false && data.viewer.has_seat == false}
					HasActiveAwards={data.viewer.has_active_awards}
					ActiveAwards={data.viewer.active_awards}
				></PrimaryNavigation>
			</aside>
			<details class="mobile-navigation-static" data-navigation-surface="mobile-static">
				<summary>
					<span class="mobile-brand">
						<span class="brand-badge">{data.league.short_code}</span>
						<TextBlock mode="native" as="strong" font="400 15px Archivo Black" lineHeight={18} maxWidth={160} maxLines={2} overflow="ellipsis" text={data.league.name} />
					</span>
					<span class="mobile-navigation-static__label mono">MENU</span>
				</summary>
				<PrimaryNavigation
					SignedIn={data.viewer.signed_in}
					HasSeat={data.viewer.has_seat}
					SeatsOpen={data.league.fantasy_seats_open}
					CanClaimSeat={data.viewer.seat_claim_eligible}
					Commissioner={data.viewer.is_commissioner}
					Initials={data.viewer.initials}
					TeamName={data.viewer.team_name}
					DisplayName={data.viewer.name}
					CSRFToken={csrf.token}
					PickemHot={data.league.attention.pickem_hot}
					PickemAttentionText={data.league.attention.pickem_attention_text}
					TradesHot={data.league.attention.trades_hot}
					TradesAttentionText={data.league.attention.trades_attention_text}
					DraftComplete={data.league.draft_complete}
					IsCoManager={data.viewer.is_co_manager}
					RoleCommissioner={data.viewer.is_commissioner}
					RoleManager={data.viewer.is_commissioner == false && data.viewer.has_seat}
					RoleNoSeat={data.viewer.is_commissioner == false && data.viewer.has_seat == false}
					HasActiveAwards={data.viewer.has_active_awards}
					ActiveAwards={data.viewer.active_awards}
				></PrimaryNavigation>
			</details>
			<nav class="app-tabbar" aria-label="Quick navigation" data-navigation-surface="mobile-tabbar">
				// Tab order mirrors the desktop rail's own top groups (Home,
				// Team, Matchups) so a manager's thumb never has to relearn
				// the app; More opens the same navigation dialog the rail's
				// own overflow uses.
				<Link href="/" class="app-tabbar__tab" prefetch="intent" data-gosx-view-transition="true">
					<span class="app-tabbar__icon" data-icon="home" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M3 10.6 12 3.4l9 7.2"></path><path d="M5.6 9.6V20.6h12.8V9.6"></path><path d="M9.8 20.6v-5.4h4.4v5.4"></path></svg></span>
					Home
				</Link>
				<If cond={data.viewer.has_seat || data.viewer.is_commissioner}>
					<Link href="/team" class="app-tabbar__tab" prefetch="intent" data-gosx-view-transition="true">
						<span class="app-tabbar__icon" data-icon="team" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M9 3.6 4.6 6.1l1.9 4.1 2.1-1.1v11.3h6.8V9.1l2.1 1.1 1.9-4.1L15 3.6"></path><path d="M9 3.6a3 3 0 0 0 6 0"></path></svg></span>
						Team
					</Link>
				</If>
				<If cond={data.viewer.has_seat == false && data.viewer.is_commissioner == false && data.league.fantasy_seats_open && data.viewer.seat_claim_eligible}>
					<Link href="/join" class="app-tabbar__tab" prefetch="intent" data-gosx-view-transition="true">
						<span class="app-tabbar__icon" data-icon="team" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M9 3.6 4.6 6.1l1.9 4.1 2.1-1.1v11.3h6.8V9.1l2.1 1.1 1.9-4.1L15 3.6"></path><path d="M9 3.6a3 3 0 0 0 6 0"></path></svg></span>
						Team
					</Link>
				</If>
				<If cond={data.viewer.has_seat == false && data.viewer.is_commissioner == false && (data.league.fantasy_seats_open == false || data.viewer.seat_claim_eligible == false)}>
					<Link href="/team" class="app-tabbar__tab" prefetch="intent" data-gosx-view-transition="true" aria-describedby="app-tabbar-team-reason">
						<span class="app-tabbar__icon" data-icon="team" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M9 3.6 4.6 6.1l1.9 4.1 2.1-1.1v11.3h6.8V9.1l2.1 1.1 1.9-4.1L15 3.6"></path><path d="M9 3.6a3 3 0 0 0 6 0"></path></svg></span>
						Team
					</Link>
					<span id="app-tabbar-team-reason" class="visually-hidden">Needs a franchise seat</span>
				</If>
				<Link href="/matchups" class="app-tabbar__tab" prefetch="intent" data-gosx-view-transition="true">
					<span class="app-tabbar__icon" data-icon="football" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><ellipse cx="12" cy="12" rx="9.2" ry="6" transform="rotate(-45 12 12)"></ellipse><path d="M9.2 14.8 14.8 9.2"></path><path d="M10.6 12.1l1.3 1.3"></path><path d="M12.1 10.6l1.3 1.3"></path></svg></span>
					Matchups
				</Link>
				<button
					type="button"
					class="app-tabbar__tab"
					aria-label="More"
					aria-controls="primary-navigation-dialog"
					aria-expanded="false"
					data-gosx-disclosure-target="#primary-navigation-dialog"
				>
					<span class="app-tabbar__icon" data-icon="more" aria-hidden="true"><svg viewBox="0 0 24 24" fill="currentColor" stroke="none"><circle cx="12" cy="5.2" r="1.7"></circle><circle cx="12" cy="12" r="1.7"></circle><circle cx="12" cy="18.8" r="1.7"></circle></svg></span>
					More
				</button>
			</nav>
		</If>
		<If cond={(data.viewer.signed_in || data.viewer.demo) == false}>
			<header class="minimal-bar">
				<a href="/" data-gosx-link class="site-brand" aria-label={data.league.name + " league home"}>
					<span class="brand-badge">{data.league.short_code}</span>
					<span class="brand-copy">
						<strong>{data.league.name}</strong>
						<small>{data.league.tagline}</small>
					</span>
				</a>
				{/* Decision 9 (J5 F33, wave E): this link used to read "Guide"
				    while PrimaryNavigation's own signed-in copy of the same
				    href="/guide" link reads "Manager guide" — the same page,
				    two names, inside this one file. The public nav now
				    repeats PrimaryNavigation's own name verbatim; see
				    TestPublicPageLinkLabelsMatchTheNavigationMap
				    (navigation_labels_contract_test.go) for the pin that
				    walks the four public pages this decision names. */}
				<nav class="minimal-actions" aria-label="Public navigation">
					<a href="/guide" data-gosx-link class="access-link access-link--guide">Manager guide</a>
					<a href="/login" data-gosx-link class="access-link">
						<span class="signal-mark" aria-hidden="true"></span>
						Sign in
					</a>
				</nav>
			</header>
		</If>
		<If cond={(data.viewer.signed_in || data.viewer.demo) && data.league.latest_announcement.has}>
			<div class="announcement-banner" role="status">
				<span class="announcement-banner__label mono">COMMISSIONER NOTE</span>
				<TextBlock
					as="p"
					class="announcement-banner__body"
					font="400 15px Plus Jakarta Sans"
					lineHeight={22}
					maxLines={3}
					overflow="ellipsis"
					text={data.league.latest_announcement.body}
				/>
				<a href="/#commissioner-notes" data-gosx-link>Read full note</a>
				<span class="announcement-banner__time mono">
					{data.league.latest_announcement.posted_at}
				</span>
			</div>
		</If>
		<div class="site-frame">
			<Slot />
		</div>
		<footer class="site-footer">
			<div>
				<p>
					<strong>{data.league.name}</strong>
					<If cond={data.league.has_footer_line}>
						{"// " + data.league.footer_line}
					</If>
				</p>
				<nav aria-label="Footer">
					<a href="/privacy" data-gosx-link>Privacy</a>
					<a href="/terms" data-gosx-link>Terms</a>
					<a href="/open-source" data-gosx-link>Run your own league →</a>
				</nav>
			</div>
			{/* comb — linden (2026-09-07), J5 F32: this used to print a
			    bare status word ("MATCHUPS SCHEDULED") with no label —
			    a stranger deciding whether the league is worth signing
			    into got a fact with no subject. */}
			<div class="footer-status">
				<span class="footer-status__label">Status</span>
				<If cond={data.league.matchup_footer_live}>
					<span class="live-dot" aria-hidden="true"></span>
				</If>
				{data.league.matchup_footer_label}
			</div>
		</footer>
		<If cond={data.primary_action.label != ""}>
			<PageActionBar
				Label={data.primary_action.label}
				Href={data.primary_action.href}
				Kind={data.primary_action.kind}
				Form={data.primary_action.form}
				Tone={data.primary_action.tone}
			></PageActionBar>
		</If>
	</div>
}
