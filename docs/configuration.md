# League configuration reference

`league.json` is the public, operator-owned description of one Gridiron league. It controls league identity, teams, draft meeting, roster shape, membership posture, waivers, trades, and optional postseason rules. It does not contain credentials, invitations, commissioner identities, OAuth secrets, or live league state.

Start with [`config/league.json.example`](../config/league.json.example). The loader accepts strict JSON only: comments and unknown fields are rejected. Restart the application after changing the file.

Validate each instance before creating its ConfigMap or rolling its pod:

```sh
go run ./cmd/leaguecheck --file deploy/local/league.json
go run ./cmd/leaguecheck --file deploy/local/league-b.json --format json
```

`leaguecheck` uses the same strict loader and the seven supported field environment overrides as the application, but it does not start the server or open the league state database. The `--file` path is authoritative: `LEAGUE_FILE`, `GOSX_APP_ROOT`, `DATA_FILE`, and the current working directory cannot redirect it. A successful text report shows the resolved public identity, season, draft meeting and timezone, team count, roster capacity, membership posture, waivers, and trade policy. JSON output is intended for fleet automation. An invalid file exits nonzero before a deployment changes.

Library callers that need an isolated preflight can use `league.LoadConfigFile(path)`. It reads exactly the supplied path, applies strict decoding, preset resolution, and validation, returns nonfatal warnings, and does not read process environment. `league.LoadConfigFileWithEnvOverrides(path)` is the explicit-path variant for tools such as `leaguecheck` that intentionally retain the seven documented field overrides.

## File lookup and precedence

The first existing config wins, in this order:

1. `LEAGUE_FILE`, when set;
2. `./league.json`;
3. `./config/league.json`;
4. `league.json` in the directory containing `DATA_FILE`.

When the configuration library is called directly and no file exists,
`LoadConfig` returns its neutral reference defaults. The normal server boot
has a stricter boundary: `main` runs the boot-state machine before building
that configured application, so a fresh data volume with no `league.json`
serves tokenized `/setup` rather than silently serving the reference league.
A volume with prior setup state or league data but no config fails closed.
To intentionally run the shipped reference demo, select it explicitly with
`LEAGUE_FILE=config/league.json.example`, `DEMO_MODE=true`, and a local
`APP_ENV` such as `development`. In all cases, precedence is built-in
defaults, then the selected JSON file, then the limited environment overrides
listed below. The active source is visible in `/api/health` and commissioner
diagnostics once the configured application is running.

## First-boot setup and boot states

At every start, Gridiron resolves into exactly one of three boot states before it runs any league code:

- **CONFIGURED** — a `league.json` resolves. The application boots normally.
- **SETUP** — no `league.json` resolves, no prior setup completed, and the database holds no members or picks. Gridiron mints a 256-bit setup token, prints it to stdout and the log with the full setup URL, and serves only `/setup`, static assets, `/api/live`, and `/api/health`. Enter the token to start the wizard: league identity, teams and divisions, scoring format, roster, draft meeting, waivers, trades, membership, and the commissioner account, then review and confirm. Every step validates through the same loader `leaguecheck` uses. `/api/health` reports `"state":"setup"`.
- **FAIL_CLOSED** — a prior setup completed (or the database already holds league data), but no `league.json` resolves now. This is a mount failure — the config volume or ConfigMap went missing — not a fresh instance. Every route serves HTTP 503 with an operator message; `/api/health` reports `"state":"fail_closed"`. Restore the file and restart; setup never re-arms.

The setup token is single-session bound: the first correct claim wins, later attempts see a truthful "already claimed" page, and 60 minutes of wizard inactivity mints a fresh token. A container restart during SETUP always prints a new token; non-secret wizard progress survives the restart.

Confirming the wizard's final review step commits atomically: it writes `runtime.env` (`COMMISSIONER_EMAILS`, `IDENTITY_ALIASES`, a generated `SESSION_SECRET`; 0600, beside the state database), mints the membership step's Tier 0 invite links, writes `league.json` beside `DATA_FILE`, then a durable completion marker. `runtime.env` is loaded automatically at boot, beside the state database; a real environment variable of the same name always wins. Set `GRIDIRON_SUPERVISED=1` when a supervisor (for example, a compose `restart:` policy) will restart the container after commit; the process then exits so the supervisor can restart it into CONFIGURED. Without it, the completion page instructs a manual restart and the process keeps serving that page.

`DEMO_MODE` is evaluated only after the boot state is CONFIGURED. Setting
`DEMO_MODE=true` without a resolvable config never bypasses `/setup`; the
reference demo requires the explicit example `LEAGUE_FILE` above.

## Runtime state path

`DATA_FILE` names the legacy JSON state-file anchor, defaulting to
`data/league-state.json`. The authoritative store is SQLite at `league.db`
in the same directory, so the default pair is `data/league-state.json` and
`data/league.db`. When a legacy JSON file is imported successfully, it is
renamed to `league-state.json.imported` and the SQLite database remains the
source of truth. Never set `DATA_FILE` to `league.db`: the importer expects
the `DATA_FILE` path to be JSON and would collide with the database.

## Tier 0: invite-link sign-in

Gridiron never requires an external identity provider. The default sign-in method is a commissioner-distributed, single-use invite link: `/auth/invite/<token>`, valid 7 days by default, revocable, and auditable. A member's first visit to their link signs them in, applies any configured identity alias, binds a pending co-manager invite exactly as a Google sign-in would, and admits them — no email is sent by Gridiron at this tier. An optional `auth` block in `league.json` (see below) can disable Google sign-in, invite-link sign-in, or neither, but never both at once.

## Top-level fields

| Field | Required / allowed value | Meaning |
| --- | --- | --- |
| `version` | exactly `1` | Config schema version. A different version fails startup. |
| `league` | required object | Public identity and calendar settings. |
| `teams` | 4–14 entries, even count | Stable franchise identities and display properties. |
| `draft` | required object | Scheduled meeting, number of rounds, and format label. The schedule never starts the draft; a commissioner starts it intentionally. |
| `season_start_at` | RFC3339 timestamp | Calendar boundary used when deriving the season phase before persisted phase transitions exist. |
| `scoring_format` | `half_ppr`, `ppr`, or `standard` | Selects the base reception rule and provider projection/ADP mode. The complete scoring table is shown at `/scoring`. |
| `copy` | object; strings may be empty | Optional public copy overrides. Empty values use neutral generated copy, except an empty venue omits the venue line. |
| `membership` | optional object | Domain-wide admission posture. Individual runtime invitations and the deployment allowlist remain separate. |
| `roster` | optional object | A named preset or an explicit starter/bench shape, plus optional reserve, IR, and position limits. |
| `waivers` | optional object | Waiver ordering/budget and processing window. An omitted block uses defaults. |
| `trades` | optional object | Trade deadline, veto authority, and review window. An omitted block uses defaults. |
| `postseason` | optional object | Playoff qualification, seeding, byes, round calendar, tie-break order, and consolation behavior. An omitted block leaves postseason disabled. |
| `auth` | optional object | Sign-in tier toggles (invite links, Google). An omitted block enables every tier. |

## `league`

| Field | Rule |
| --- | --- |
| `name` | Required, non-empty public league name. |
| `short_code` | 1–5 characters. |
| `tagline` | Public landing-page supporting copy; may be empty. |
| `mode_label` | Public format label such as `DYNASTY` or `REDRAFT`. It is presentation, not a hidden rules switch. |
| `url` | Canonical public base URL used in application links. |
| `timezone` | Valid IANA timezone such as `America/New_York`. |
| `season` | Integer from 2020 through 2100. |

## `teams[]`

Every team object supports:

| Field | Rule |
| --- | --- |
| `id` | Permanent lowercase key matching `[a-z0-9-]+`; unique across the league. Do not change it after state refers to the team. |
| `name` | 1–40 characters. |
| `abbreviation` | 2–4 characters; unique case-insensitively. |
| `division` | Either set a division on every team or on none. Every named division needs at least two teams. |
| `tone` | Empty for automatic assignment, or one of `blue`, `cyan`, `gold`, `lime`, `magenta`, `orange`, `pink`, `violet`. |

Leagues above 12 teams are valid but emit a player-pool depth warning; `deep-league` is the compact preset intended for that shape.

## `draft`

| Field | Rule |
| --- | --- |
| `at` | RFC3339 timestamp for the draft meeting. It is a reminder/window only; it never starts pick one. |
| `rounds` | 1–30 and exactly equal to the draftable roster total: starters + bench + reserve. IR is excluded because it is an in-season stash, not a draft slot. |
| `pick_clock_seconds` | Optional, 10–600. Default 120. PICK_CLOCK overrides it. |
| `format_label` | Optional public description of the draft format. |

## `copy`

All four fields are strings:

- `hero_kicker`: landing-page kicker; empty derives neutral league-shape copy.
- `footer_line`: site/email footer; empty derives neutral copy.
- `venue_line`: invite venue detail; empty omits the row or clause.
- `invite_blurb`: invite opening paragraph; empty derives neutral invite copy.

## `membership`

`membership.allowed_domain` is either empty or a bare domain such as `example.org`—never an email address and never prefixed with `@`. The runtime exposes one effective posture to admission and public copy.

Public labels and details expose only this posture mode; they never include the configured domain or invitation identities.

- **OPEN AFTER SIGN-IN** — the domain is empty and both `LEAGUE_ALLOWED_EMAILS` and stored invitations are empty. Any authenticated Google account may enter while setup is open.
- **DOMAIN OR INVITE** — a domain is configured. A raw Google email at that domain is admitted; an explicit environment or stored invitation is an additive path. A configured domain with no invitations still rejects outsiders.
- **INVITE-ONLY** — no domain is configured and at least one explicit environment or stored invitation exists. Only invited identities enter.

Existing persisted members remain admitted if a domain or invitation list later changes. Commissioner admission is a narrow authority exception: the canonical identities listed in `COMMISSIONER_EMAILS` and their explicit `IDENTITY_ALIASES` are admitted so a commissioner is not locked out by a colleague-domain gate. The alias does not grant unrelated commissioner or league authorization to other identities.

## `roster`

Choose exactly one base shape:

- `preset`: one of `standard` (15 draft slots), `superflex` (15), `gridiron-house` (17), or `deep-league` (14); or
- `slots` plus `bench`: an explicit shape. Valid starter keys are `QB`, `RB`, `WR`, `TE`, `FLEX`, `SUPERFLEX`, `DST`, `K`, and `P`. Each count is 0–4, at least one starter is required, and `bench` is 0–10.

Do not combine `preset` with `slots` or `bench`. An omitted roster block resolves to `gridiron-house`, so portable new configs should name their intended preset explicitly.

These optional fields may accompany either base shape:

- `reserve`: map of real player positions (`QB`, `RB`, `WR`, `TE`, `DST`, `K`, `P`) to 0–4 draftable reserve slots. Reserve counts toward `draft.rounds`.
- `ir`: 0–10 injury-gated, in-season stash slots. IR does not count toward `draft.rounds`.
- `ir_eligible`: the injury statuses that qualify a player for IR, as a list of codes: `IR` (injured reserve), `O` (out), `D` (doubtful), `Q` (questionable), `PUP` (physically unable to perform), `NFI` (non-football injury), and `SUS` (suspended). Absent means `["IR", "O", "D", "PUP", "NFI", "SUS"]`. A player's status is the more serious of the player-pool designation and the latest weekly NFL injury report. When a player on IR no longer has a listed status, the manager must activate him before his next kickoff or the league drops him.
- `limits`: map of real player positions to a maximum of 1–20 held players across starters, bench, and reserve. IR occupants are exempt. An absent entry is unlimited.

## `waivers`

| Field | Rule |
| --- | --- |
| `mode` | `perf-priority` or `faab`. |
| `season_weight_pct` | 0–100. Controls the season-performance contribution where performance priority is used. |
| `faab_budget` | 1–1000. |
| `clear_days` | 0–7. |
| `process_time` | Local league time in 24-hour `HH:MM` form. |

Under `perf-priority`, the claim order blends two ranks: season standing and
the most recent closed week's points, weighted by `season_weight_pct` (season
weight first, weekly weight the remainder). The worst combined rank claims
first. A team that wins a claim moves to the back of the order for every
claim it wins during the current period. That in-period penalty clears at the
next weekly recompute; it does not clear merely because the run's clock
reads a new day.

## `trades`

| Field | Rule |
| --- | --- |
| `deadline` | RFC3339 timestamp or an empty string for no configured deadline. |
| `veto` | `commissioner`, `vote`, `both`, or `none`. |
| `review_hours` | 1–72. |

## `postseason`

The postseason block is optional. Its rules are read from config, while the
actual final week, standings snapshot, source quality, and timestamps remain
runtime-owned. A bracket is not public merely because these fields are set:
the commissioner must preview the final standings snapshot and then publish
that exact preview.

| Field | Rule |
| --- | --- |
| `teamCount` | 0 (disabled) or 2–8 and no greater than the configured league size. |
| `startWeek` | First playoff week; must be after the final regular-season week once the schedule is known. |
| `roundLengthWeeks` | `1` or `2`; the generated bracket must finish by the final scheduled week. |
| `qualification` | Empty or `top-record`, or `division-winners-wildcards` when divisions are configured. |
| `tiebreakOrder` | Optional standings chain. When omitted, the deterministic chain is `record`, `head-to-head`, `points-for`, `pickem`, `seeded-draw`. |
| `byes` | 0 (derive) or the bracket's required power-of-two padding. Byes are assigned deterministically to the best seeds. |
| `divisionWinnersFirst` | Reserves the first seeds for the best team from each division. |
| `reseed` | Re-seeds advancing teams at each round when true; otherwise preserves the fixed bracket. |
| `consolation` | Creates a consolation bracket from first-round championship losers. |
| `toiletBowl` | Creates the optional inverse-seeded losers bracket for non-playoff teams. |
| `bestOfWorst` | Selects the Best of the Worst side bracket: `""` (off), `"round1-losers"`, or `"non-playoff"`. |
| `bestOfWorstWeeks` | Number of weeks the Best of the Worst bracket runs. Default 2; seeding/progression uses cumulative total points across weeks. |
| `thirdPlace` | When true, semifinal losers play a Week Final 3rd-place H2H game. Default false. |

`postseason.bestOfWorst` selects the Best of the Worst side bracket: `""`
(disabled, the default), `"round1-losers"` (teams that lost their first
championship-bracket round), or `"non-playoff"` (teams that did not qualify
for the championship bracket). `postseason.bestOfWorstWeeks` is the number
of weeks that side bracket runs (default 2); Best of the Worst seeding and
progression use cumulative total points across weeks, not any single week's
score. `postseason.thirdPlace` (default `false`) enables a third-place game:
when true, semifinal losers play Week Final 3rd-place H2H game to decide
third place.

An 8-team Playoffs + Best of the Worst + 3rd Place example:

```json
{
  "postseason": {
    "teamCount": 8,
    "startWeek": 15,
    "roundLengthWeeks": 1,
    "qualification": "top-record",
    "tiebreakOrder": ["record", "head-to-head", "points-for", "pickem", "seeded-draw"],
    "byes": 0,
    "divisionWinnersFirst": false,
    "reseed": true,
    "consolation": false,
    "toiletBowl": false,
    "bestOfWorst": "round1-losers",
    "bestOfWorstWeeks": 2,
    "thirdPlace": true
  }
}
```

Every persisted matchup carries its tie-break explanation and result source
provenance. Partial, stale, degraded, or unavailable scores cannot advance a
published bracket. Manual corrections require the explicit confirmation
phrase, a reason, and an audit entry.

## `auth` (optional)

`auth` toggles which sign-in tiers this instance accepts. It is additive to
the version-1 schema: an existing league.json with no `auth` key keeps
working unchanged, with both fields defaulting to enabled.

| Field | Rule |
| --- | --- |
| `invite_links` | Boolean, default `true`. Tier 0 (commissioner-distributed, single-use invite links). Disabling it requires `google` to stay `true`. |
| `google` | Boolean, default `true`. Tier 3 (Google OAuth). Still separately gated by `GOOGLE_CLIENT_ID`/`GOOGLE_CLIENT_SECRET`; setting this `false` disables Google sign-in even when those credentials are present. |

`auth.invite_links` and `auth.google` cannot both be `false`: a league must
always keep at least one sign-in method reachable. The first-boot setup
wizard writes this block; leaguecheck validates it through the same loader
as every other field.

## Demo mode and closed-by-default boot

Gridiron never opens a league to anonymous visitors by accident. Demo mode
(an open commissioner console, no sign-in required, for local rehearsal
only) requires both conditions at once:

- `DEMO_MODE=true`, exactly; and
- a local `APP_ENV`: empty, `local`, `development`, or `test`.

Every other `APP_ENV` label — `prod`, `staging`, `production`, or any
unrecognized value — refuses demo mode unconditionally and logs the
refusal, even when `DEMO_MODE=true` is set. There is no other default:
an unconfigured deployment (no Google OAuth, no league.json) boots closed,
invite-only, with `IsCommissioner` false for every anonymous visitor. It
does not fall open merely because no sign-in provider is configured.

## Supported environment overrides

Only these seven environment values override public JSON fields:

| Environment variable | Overrides |
| --- | --- |
| `APP_NAME` | `league.name` |
| `DRAFT_TZ` | `league.timezone` |
| `LEAGUE_URL` | `league.url` |
| `SCORING_FORMAT` | `scoring_format` |
| `DRAFT_AT` | `draft.at` |
| `SEASON_START_AT` | `season_start_at` |
| `NFL_SEASON` | `league.season` |

Empty or unset values are no-ops. A non-empty malformed `DRAFT_AT` or
`SEASON_START_AT`, or a nonnumeric/out-of-range `NFL_SEASON`, fails startup
with an error naming the environment variable; Gridiron never silently keeps
the prior JSON/default value after an invalid override.

Other environment variables configure private identity policy, credentials, providers, storage, or runtime behavior; they are not part of the public `league.json` schema. See [`.env.example`](../.env.example) and the README configuration map. This includes the `LIVE_*` regular-season live-scoring variables (`LIVE_PROFILE`, `LIVE_SCORING_ENABLED`, `LIVE_SCOREBOARD_INTERVAL`, `LIVE_BOX_BASELINE`, `LIVE_BOX_FAST`, `LIVE_MAX_INFLIGHT`, `LIVE_DAILY_BUDGET`, `LIVE_REPLAY_FIXTURE`, `LIVE_REPLAY_STEP`, `LIVE_REPLAY_ALLOW_PRODUCTION`; `LIVE_POLL_INTERVAL` is a deprecated alias for `LIVE_SCOREBOARD_INTERVAL`) and `statrelay`'s own `STATRELAY_PROFILE`, `STATRELAY_DAILY_BUDGET`, `STATRELAY_BOX_LIVE_TTL`, and `STATRELAY_SCOREBOARD_TTL` — none override a `league.json` field, so none appear in the table above. `LIVE_PROFILE=free` and `STATRELAY_PROFILE=free` swap in a slower, free-Tank01-tier cadence for every `LIVE_*`/`STATRELAY_*` default at once; any variable set explicitly still wins over the profile. See [Game day](season-operations.md#game-day) and its "Free-live profile" subsection for the states, precedence, status-code rule, kill-switch procedure, and free-tier request arithmetic those variables control.

## Private Commissioner HQ v1 provider

Each league binary can expose its signed, read-only commissioner summary on a
dedicated internal listener. The provider is disabled only when all of
`COMMISSIONER_HQ_LEAGUE_ID`, `COMMISSIONER_HQ_PROVIDER_KEY_ID`,
`COMMISSIONER_HQ_PROVIDER_SECRET`, `COMMISSIONER_HQ_PROVIDER_SECRET_FILE`, and
`COMMISSIONER_HQ_PROVIDER_ADDR` are absent. Setting any one opts in and startup
then requires a complete configuration:

- an explicit `COMMISSIONER_INSTANCE_ID` and `COMMISSIONER_HQ_LEAGUE_ID`;
- `COMMISSIONER_HQ_PROVIDER_KEY_ID` plus exactly one of the provider secret or
  an absolute provider-secret-file path; and
- an optional numeric bind address, defaulting to `:8091`.

Secret-file bytes are read exactly—no newline or whitespace trimming—and are
bounded to 32–4096 bytes by the HMAC credential contract. Never reuse the
legacy `COMMISSIONER_HQ_TOKEN`; it protects a different protocol. A configured
invalid release SHA/build timestamp, incomplete identity, unusable secret, or
failed private bind aborts startup. `/api/health` reports only whether this
provider is configured and listening; it exposes no address, key ID, secret,
or file path.

The v1 path is served only on the private listener. The public application
router, Service, and Ingress must not mount or proxy it. Per-instance internal
Services and restrictive NetworkPolicies belong to the declarative fleet
topology once its HQ-host relationship is explicit; do not compensate with an
allow-all rule on port 8091.

## Commissioner HQ v1 connection registry

The HQ consumer core reads one strict versioned JSON registry from the explicit
absolute `COMMISSIONER_HQ_V1_REGISTRY_FILE` path. If the variable is absent, v1
fleet hosting is disabled. Start with
[`config/commissioner-hq-v1.example.json`](../config/commissioner-hq-v1.example.json).
The registry is operator-owned topology, not league state: it contains stable
connection/league IDs, display metadata, fixed order, reviewed provider and
public origins, capabilities, canonical links, and one environment-variable or
absolute-file secret reference. It must never contain a secret value, email,
member identity, invitation, or raw upstream response.

Loading is bounded and fail-closed for malformed JSON, unknown fields, unsafe
origins/links, duplicate key/order/league identity, unsupported versions, and
more than 64 connections. An enabled connection whose referenced secret is
temporarily missing becomes a safe `misconfigured` row without preventing
other leagues from loading. Disabled hosting and disabled connections validate
safe topology but never read credentials or make provider requests.

The consumer keeps only a process-local last-success cache. Collection uses a
two-second per-provider timeout, three-second aggregate deadline, and at most
eight concurrent provider calls while preserving configured row order. A valid
success is `connected/live` and replaces only that connection's cache. A later
failure retains the exact prior provider snapshot as `stale` for at most 24
hours; after that, facts are `unavailable/not_reported`. Provider data quality
(`healthy`, `degraded`, or `not_reported`) remains independent of transport and
freshness. Restarts intentionally begin with an empty cache.

The source-only retry core fetches exactly one known connection and uses the
same timeout, classification, cache, and attempt-generation rules. The later
commissioner browser API owns session authorization, CSRF, per-commissioner
rate limiting, envelopes, and `Retry-After`; those concerns are deliberately
not guessed inside the identity-free fleet collector.

## Fleet document and generated publication

cmd/fleetgen accepts an explicit fleet.json; it does not discover a fleet from
the current directory or from environment variables. Each league_config_path is
resolved relative to the fleet document, preflighted by the canonical league
loader, and copied byte-for-byte into the generated ConfigMap. The
privacy-safe starting point is config/fleet.json.example, whose
league.json.example reference resolves beside it.

The fleet schema has version, an immutable image in
repository@sha256:<64 lowercase hex> form, a relay statrelay_origin, an
ingress_class, a certificate_issuer, and one or more instances. Every instance
supplies a lowercase id, Kubernetes namespace and resource_prefix, an HTTPS
public_origin, a fleet-relative league_config_path, a positive pvc_storage
quantity, and a required `commissioner_hq` value. `commissioner_hq: null` is a
nonparticipant; an object is a participant and supplies the explicit
`league_id`, nonnegative `order`, safe-token `accent`, safe-token `key_id`, and
boolean `host` fields. Participant `league_id`, `order`, and `key_id` values are
unique across the fleet. If any participant exists exactly one is `host: true`;
with no participants there are no hosts. A fleet definition has no credentials,
Secret values, email addresses, member identities, DNS records, or OAuth client
material.

The participant set is the Commissioner HQ v1 registry. Fleetgen orders registry
connections by their declared order and uses the instance ID as the registry
connection key. The single host is the only browser consumer: it receives the
read-only registry ConfigMap at `/etc/gridiron-hq/registry.json` and the
`COMMISSIONER_HQ_V1_REGISTRY_FILE` setting. Participants receive a private
named 8091 provider port, a dedicated ClusterIP Service, and a NetworkPolicy
that allows provider traffic only from the host namespace label and pod `app`
label. Public Services keep port 80 targeting the named application port 8080,
and public Ingresses route only to that Service port.

Each participant Secret example owns its
`COMMISSIONER_HQ_PROVIDER_SECRET`. The host client Secret example has one
distinct `COMMISSIONER_HQ_V1_SECRET_<INSTANCE>` placeholder per registry
connection; fill each with exactly the corresponding provider Secret value.
These are read-only/scoped HMAC pairs, not legacy bearer tokens, Tank01 keys,
sessions, OAuth credentials, or browser identities. Rotate a provider/client
pair deliberately. The generated registry contains only origins, canonical
capabilities and links, key IDs, and `secret_env` references—never secret
values or provider credentials.

Use fleetgen render --file <fleet.json> --out <directory> only after the
document and every league source validate. The publisher writes a complete
deterministic bundle behind a fixed .fleetgen-owner marker and replaces a
non-empty directory only when that exact marker is already present. Review
operator-checklist.md and each instance's generated Secret example before
provisioning anything. The checklist prints the exact callback
<public_origin>/auth/google/callback for every instance.

fleetgen check --file <fleet.json> --out <directory> compiles the same
in-memory expected publication and is strictly read-only. A clean check
returns zero; drift reports sorted expected-missing, changed, and
unexpected-existing paths. The output is generated and owned; existing
hand-authored production manifests under deploy/k8s/** are not implicitly
adopted by this tooling.

For first installation, author the league and run leaguecheck, render/check and
review the fleet bundle, provision Secrets/DNS/OAuth, then apply in the
reviewed order. For an existing immutable release, build once, pass the instance B
canary gate, and roll the identical recorded image digest through the flagship
and remaining fleet. The shared statrelay is the sole Tank01 key owner.
Generated local-path PVCs are node-local ReadWriteOnce storage; check the
StorageClass reclaim policy and arrange backups separately, without assuming HA
or backups from the bundle.

## Validate before rollout

Use the same checks as the application build:

```bash
scripts/go-check.sh test -run 'Test.*Config'
scripts/go-check.sh test -count=1
scripts/go-check.sh vet
gosx check app/guide/page.gsx
docker build --tag gridiron-2000:local .
```

The canonical Dockerfile compiles the real Go server and generates matching
client assets with the exact GoSX module selected by `go.mod`, using
`GOSX_SKIP_VERSION_CHECK=1 gosx build --dev .`. The standalone
`gosx build --prod .` command is an optional TinyGo/prerender artifact, not
the server image's release build; it needs an explicit valid `LEAGUE_FILE` and
must not be used as a substitute for the Docker build. Startup fails closed on
invalid config. `/guide` projects only public config facts—league name/mode,
team and roster capacity, draft meeting/timezone, membership posture, and
player-pool target math—and never exposes member, invite, seat, pick, or board
state.
