package help

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

// TopicView exposes the template-safe projection shared by the index and topic routes.
// Keeping the projection here prevents GoSX from relying on Go struct field names.
func TopicView(topic Topic) map[string]any {
	return map[string]any{
		"id": topic.ID, "title": topic.Title, "summary": topic.Summary,
		"category": topic.Category, "action_route": topic.ActionRoute,
		// action_label (J5 F19, 2026-09-04 audit): names the destination
		// ("Go to the league home →") instead of the "Open owning
		// action" schema-field placeholder page.gsx used to render.
		"action_label": ActionRouteLabel(topic.ActionRoute),
		"keywords":     strings.Join(topic.Keywords, ", "), "synonyms": strings.Join(topic.Synonyms, ", "),
		"introduced_version": topic.IntroducedVersion, "last_verified_sha": topic.LastVerifiedSHA,
		"actor": topic.Actor, "prerequisites": topic.Prerequisites, "supported": topic.Supported,
		"states": topic.States, "deadline": topic.Deadline, "steps": topic.Steps,
		"privacy": topic.Privacy, "consequence": topic.Consequence, "reversibility": topic.Reversibility,
		"result": topic.Result, "failure": topic.Failure, "recovery": topic.Recovery,
		"runtime_source": topic.RuntimeSource, "example": topic.Example,
	}
}

func runtimeProjection() map[string]any {
	svc := league.Default()
	cfg := svc.Config()
	// now (Help hero residue, wave E): reads the service clock, the same
	// harness-adjustable clock the commissioner console's own top line
	// reads (SeasonPhase, DraftDatePublished), not the bare wall clock —
	// the same seam F13/F29 already fixed elsewhere. A stale bare-clock
	// read here could show PRESEASON after the harness (or a real
	// mid-season deploy) had already moved on.
	now := svc.Now()
	phase := strings.ToUpper(strings.ReplaceAll(svc.SeasonPhase(now), "-", " "))
	mode := strings.ToUpper(strings.TrimSpace(cfg.ModeLabel))
	if mode == "" {
		mode = "CONFIGURED"
	}
	zone := cfg.Timezone
	location, err := time.LoadLocation(zone)
	if err != nil {
		location = time.UTC
	}
	// DefaultConfig ships a neutral 400+-day-out placeholder draft instant
	// (2099-01-01, config.go's placeholderDraftAt), which the 2026-09-01
	// audit found rendered here as a live "Next draft meeting" fact. Apply
	// the same DraftDatePublished guard draftSummaryForState already uses
	// for / and /guide.
	draftAt := svc.DraftAt()
	draftComplete := svc.DraftComplete()
	// draftLabel/draftAtLabel (Help hero residue, wave E): after the
	// draft, this card kept reading "Next draft meeting · Mon, Sep 7 ·
	// 4:30 PM EDT" as a future promise for a meeting that already
	// happened. A completed draft reads "Draft complete" instead, still
	// with the same meeting date when one was published.
	draftLabel := "Next draft meeting"
	draftAtLabel := "Not published yet — the commissioner sets it"
	if league.DraftDatePublished(now, draftAt) {
		draftAtLabel = draftAt.In(location).Format("Mon, Jan 2, 2006 · 3:04 PM MST")
	}
	if draftComplete {
		draftLabel = "Draft complete"
	}
	return map[string]any{
		"league_name": cfg.Name, "mode": mode, "phase": phase, "timezone": league.FriendlyTimezoneLabel(zone),
		"draft_label":    draftLabel,
		"draft_at":       draftAtLabel,
		"draft_complete": draftComplete,
		"runtime_note":   "Rules, dates, deadlines, capabilities, and freshness remain owned by the current league runtime. " + postseasonHelpNote(cfg.Postseason),
	}
}

func postseasonHelpNote(cfg league.PlayoffConfig) string {
	if cfg.BestOfWorst == "round1-losers" && cfg.TeamCount > 0 {
		weeks := cfg.BestOfWorstWeeks
		if weeks <= 0 {
			weeks = 2
		}
		note := fmt.Sprintf("Top %d teams start playoffs in Week %d. Round 1 losers play Best of the Worst (most cumulative points over %d weeks, not head-to-head).", cfg.TeamCount, cfg.StartWeek, weeks)
		if cfg.ThirdPlace {
			note += " Semifinal losers play for 3rd place."
		}
		return note + " Open Playoffs for the bracket and standings."
	}
	if cfg.BestOfWorst == "non-playoff" && cfg.TeamCount > 0 {
		weeks := cfg.BestOfWorstWeeks
		if weeks <= 0 {
			weeks = 2
		}
		note := fmt.Sprintf("Top %d teams start playoffs in Week %d, while non-playoff teams compete in Best of the Worst (most cumulative points over %d weeks, not head-to-head).", cfg.TeamCount, cfg.StartWeek, weeks)
		if cfg.ThirdPlace {
			note += " Semifinal losers play for 3rd place."
		}
		return note + " Open Playoffs for the bracket and standings."
	}
	if cfg.TeamCount == 8 && cfg.StartWeek == 15 && cfg.RoundLengthWeeks == 1 &&
		cfg.Qualification == "top-record" && cfg.Byes == 0 && !cfg.DivisionWinnersFirst &&
		cfg.Reseed && cfg.Consolation && !cfg.ToiletBowl &&
		slices.Equal(cfg.TiebreakOrder, []string{"record", "head-to-head", "points-for", "pickem", "seeded-draw"}) {
		return "All 8 teams qualify by record. Ties use head-to-head, points for, Pick'em, then seeded draw. Week 15 has quarterfinals. Week 16 has reseeded championship semifinals and losers-bracket semifinals. Week 17 has the championship and losers-bracket final. There are no byes or toilet bowl."
	}
	if cfg.TeamCount > 0 {
		return fmt.Sprintf("This league's playoff rules start in Week %d with %d teams; Playoffs shows the published bracket.", cfg.StartWeek, cfg.TeamCount)
	}
	return "No postseason format is configured."
}

func checklistView(items []ChecklistItem) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, map[string]any{
			"id": item.ID, "role": item.Role, "title": item.Title, "detail": item.Detail,
			"predicate": item.Predicate, "action_route": item.ActionRoute, "applicable": item.Applicable,
			// action_label (J6 F35, 2026-09-04 audit): every checklist
			// item used to end with the identical link text "Open
			// help/action ->" — a screen-reader user listing links on
			// the page heard the same name roughly twenty times. Reuse
			// ActionRouteLabel, the same destination-naming fix J5 F19
			// already gave the topic page's own primary action.
			"action_label": ActionRouteLabel(item.ActionRoute),
		})
	}
	return out
}

// waiverModeNote states this league's own configured waiver claim rule in
// plain words (J6 F8, 2026-09-04 audit): the corpus's waivers topic serves
// every league and cannot hardcode one mode, but the search result a
// manager actually reads must not name a system — FAAB — this league does
// not run. Rendered on the search result before "FAAB" can appear.
func waiverModeNote() string {
	cfg := league.Default().Config()
	if strings.EqualFold(strings.TrimSpace(cfg.Waivers.Mode), "faab") {
		return "This league runs FAAB waivers: each team bids from a shared budget, and the highest bid wins."
	}
	return "This league does not use FAAB. Waiver claims are ordered by season and weekly performance rank."
}

// glossaryView projects GlossaryEntry structs into the lowercase map keys
// app/help/page.gsx reads (term, aliases, definition, topic_id). Passing the
// struct slice straight through left every field and every /help/<id> link
// blank (F1: 75 empty glossary cards, 75 dead "/help/" links).
func glossaryView(entries []GlossaryEntry) []map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		out = append(out, map[string]any{
			"term": entry.Term, "aliases": strings.Join(entry.Aliases, ", "),
			"definition": entry.Definition, "topic_id": entry.TopicID,
		})
	}
	return out
}

// migrationView projects MigrationMapping structs into the lowercase map
// keys app/help/page.gsx reads (canonical, incoming_aliases, difference,
// next_action). Passing the struct slice straight through left the nine
// concept-transition rows blank (F2).
func migrationView(mappings []MigrationMapping) []map[string]any {
	out := make([]map[string]any, 0, len(mappings))
	for _, mapping := range mappings {
		out = append(out, map[string]any{
			"canonical": mapping.Canonical, "incoming_aliases": strings.Join(mapping.IncomingAliases, ", "),
			"difference": mapping.Difference, "next_action": mapping.NextAction,
		})
	}
	return out
}

func helpIndexData(ctx *route.RouteContext) map[string]any {
	data := league.Default().StaticPageData(ctx.Request)
	query := strings.TrimSpace(ctx.Query("q"))
	runtime := runtimeProjection()
	phase := strings.ToLower(runtime["phase"].(string))
	mode := strings.ToLower(runtime["mode"].(string))
	viewer, _ := data["viewer"].(map[string]any)
	entry := league.Default().PublicEntryDataForViewer(ctx.Request, viewer)
	checklist := checklistProjectionForViewer(viewer, entry, mode, phase)
	if query == "" {
		query = ""
	}
	topics := make([]map[string]any, 0, len(TopicCorpus()))
	for _, item := range TopicCorpus() {
		topics = append(topics, TopicView(item))
	}
	results := Search(query)
	searchResults := make([]map[string]any, 0, len(results))
	for _, result := range results {
		view := TopicView(result.Topic)
		// The relevance score used to leak straight into the rendered
		// result card ("players * score 1000") — an internal ranking
		// number, not something a manager asked for (J6 F23, 2026-09-04
		// audit). Kept out of the template data entirely now.
		view["has_runtime_note"] = false
		view["runtime_note"] = ""
		if result.Topic.ID == "players-free-agents-waivers-and-faab" {
			view["has_runtime_note"] = true
			view["runtime_note"] = waiverModeNote()
		}
		searchResults = append(searchResults, view)
	}
	categoryViews := make([]map[string]any, 0, len(categories))
	for _, category := range Categories() {
		cards := make([]map[string]any, 0)
		for _, item := range TopicCorpus() {
			if item.Category == category.ID {
				cards = append(cards, TopicView(item))
			}
		}
		categoryViews = append(categoryViews, map[string]any{"id": category.ID, "title": category.Title, "order": category.Order, "topics": cards})
	}
	data["query"] = query
	data["has_query"] = query != ""
	data["has_results"] = len(searchResults) > 0
	data["categories"] = categoryViews
	data["topics"] = topics
	data["search_results"] = searchResults
	data["runtime"] = runtime
	data["corpus_version"] = CorpusVersion
	data["source_sha"] = VerifiedSourceSHA
	data["source_sha_short"] = ShortSHA(VerifiedSourceSHA)
	data["checklist"] = checklistView(checklist.Items)
	data["commissioner_checklist"] = checklistView(checklist.CommissionerItems)
	data["checklist_role_label"] = checklist.RoleLabel
	data["checklist_heading"] = checklist.Heading
	data["checklist_empty_message"] = checklist.EmptyMessage
	data["has_checklist"] = checklist.HasChecklist
	data["has_commissioner"] = checklist.HasCommissioner
	data["migration"] = migrationView(MigrationMappings())
	data["glossary"] = glossaryView(Glossary())
	return data
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			return helpIndexData(ctx), nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: "Help center · " + runtimeProjection()["league_name"].(string)},
				Description: "Task-first Gridiron help, migration concepts, glossary, and state recovery.",
			}, nil
		},
	}); err != nil {
		log.Fatal(err)
	}
}
