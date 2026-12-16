package league

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"gridiron-2000/internal/identity"
)

// reconcileIdentityState folds explicitly configured authentication aliases
// into the internal ownership keys. It is deliberately a state migration,
// not a lookup convenience: after a successful pass, every future request,
// notification, and audit row uses the canonical person key.
//
// Admission invites are intentionally excluded. They are policy inputs and
// remain raw provider emails so an alias cannot silently widen or change the
// league login allowlist.
func reconcileIdentityState(state *PersistedState, resolver identity.Resolver) (bool, error) {
	if state == nil || !resolver.Enabled() {
		return false, nil
	}
	before := cloneState(*state)
	if err := reconcileMembers(state, resolver); err != nil {
		return false, err
	}
	if err := reconcileMemberCoInviteSeats(state, resolver); err != nil {
		return false, err
	}
	if err := reconcileCoInvites(state, resolver); err != nil {
		return false, err
	}
	if err := reconcileBoards(state, resolver); err != nil {
		return false, err
	}
	if err := reconcilePickems(state, resolver); err != nil {
		return false, err
	}
	reconcilePickemEnteredAt(state, resolver)
	if err := reconcileBlitzEntries(state, resolver); err != nil {
		return false, err
	}
	if err := reconcilePlayoffDFSEntries(state, resolver); err != nil {
		return false, err
	}
	reconcileSuperBowlKnockout(state, resolver)
	if err := reconcileNotifyPrefs(state, resolver); err != nil {
		return false, err
	}
	for i := range state.Announcements {
		state.Announcements[i].PostedBy = resolver.Resolve(state.Announcements[i].PostedBy)
	}
	reconcileSentLog(state, resolver)
	return !reflect.DeepEqual(before, *state), nil
}

// reconcileMemberCoInviteSeats validates the relationship between the two
// identity-keyed seat collections after Members have been canonicalized but
// before CoInvites are rewritten. Keeping this check at migration time is
// important: reconciling the collections independently can turn a stale
// alias invite for one team into a canonical invite that later overwrites an
// already-seated member for another team during first sign-in.
func reconcileMemberCoInviteSeats(state *PersistedState, resolver identity.Resolver) error {
	for rawEmail, pendingTeamID := range state.CoInvites {
		email := resolver.Resolve(rawEmail)
		member, ok := state.Members[email]
		if !ok || member.TeamID == "" {
			continue
		}
		if member.TeamID != pendingTeamID {
			return fmt.Errorf("identity alias migration: %q already owns team %q but has a pending co-manager invite for team %q", email, member.TeamID, pendingTeamID)
		}
		switch member.Role {
		case "":
			// A primary cannot also become its own co-manager. The same-team
			// invite is stale, and removing the exact raw entry before
			// canonicalization prevents every later sign-in from retrying it.
			delete(state.CoInvites, rawEmail)
		case "co":
			// Keep the duplicate for BindCoManager's idempotent consume path.
			// That path is also the defense when stale state bypasses startup.
		default:
			return fmt.Errorf("identity alias migration: cannot safely consume pending co-manager invite for %q on team %q with member role %q", email, member.TeamID, member.Role)
		}
	}
	return nil
}

type identityMemberRecord struct {
	key      string
	rawEmail string
	member   Member
}

func reconcileMembers(state *PersistedState, resolver identity.Resolver) error {
	groups := make(map[string][]identityMemberRecord, len(state.Members))
	for key, member := range state.Members {
		raw := member.Email
		if strings.TrimSpace(raw) == "" {
			raw = key
		}
		canonical := resolver.Resolve(raw)
		member.Email = canonical
		groups[canonical] = append(groups[canonical], identityMemberRecord{
			key: key, rawEmail: raw, member: member,
		})
	}
	out := make(map[string]Member, len(groups))
	for canonical, records := range groups {
		sort.SliceStable(records, func(i, j int) bool {
			iPreferred := preferredIdentityRecord(records[i], canonical)
			jPreferred := preferredIdentityRecord(records[j], canonical)
			if iPreferred != jPreferred {
				return iPreferred
			}
			return strings.ToLower(strings.TrimSpace(records[i].key)) <
				strings.ToLower(strings.TrimSpace(records[j].key))
		})
		merged := records[0].member
		for _, record := range records[1:] {
			candidate := record.member
			if merged.TeamID != "" && candidate.TeamID != "" &&
				merged.TeamID != candidate.TeamID {
				return fmt.Errorf("identity alias migration: %q has conflicting team seats %q and %q",
					canonical, merged.TeamID, candidate.TeamID)
			}
			if merged.Role != candidate.Role && (merged.Role != "" || candidate.Role != "") {
				return fmt.Errorf("identity alias migration: %q has conflicting member roles %q and %q",
					canonical, merged.Role, candidate.Role)
			}
			if merged.TeamID == "" {
				merged.TeamID = candidate.TeamID
			}
			if merged.Role == "" {
				merged.Role = candidate.Role
			}
			if merged.Name == "" {
				merged.Name = candidate.Name
			}
		}
		merged.Email = canonical
		out[canonical] = merged
	}
	state.Members = out
	return nil
}

func preferredIdentityRecord(record identityMemberRecord, canonical string) bool {
	return normalizeIdentityKey(record.key) == canonical ||
		normalizeIdentityKey(record.rawEmail) == canonical
}

func normalizeIdentityKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func reconcileCoInvites(state *PersistedState, resolver identity.Resolver) error {
	out := make(map[string]string, len(state.CoInvites))
	for raw, teamID := range state.CoInvites {
		email := resolver.Resolve(raw)
		if previous, ok := out[email]; ok && previous != teamID {
			return fmt.Errorf("identity alias migration: pending co-manager %q has conflicting teams %q and %q",
				email, previous, teamID)
		}
		out[email] = teamID
	}
	state.CoInvites = out
	return nil
}

func reconcileBoards(state *PersistedState, resolver identity.Resolver) error {
	groups := make(map[string][]string, len(state.Boards))
	keys := make([]string, 0, len(state.Boards))
	for raw := range state.Boards {
		keys = append(keys, raw)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := resolver.Resolve(keys[i]), resolver.Resolve(keys[j])
		if (normalizeIdentityKey(keys[i]) == left) != (normalizeIdentityKey(keys[j]) == right) {
			return normalizeIdentityKey(keys[i]) == left
		}
		return normalizeIdentityKey(keys[i]) < normalizeIdentityKey(keys[j])
	})
	for _, raw := range keys {
		owner := resolver.Resolve(raw)
		for _, playerID := range state.Boards[raw] {
			if !containsString(groups[owner], playerID) {
				groups[owner] = append(groups[owner], playerID)
			}
		}
	}
	for owner, board := range groups {
		if len(board) > boardLimit {
			return fmt.Errorf("identity alias migration: merged board for %q exceeds %d players",
				owner, boardLimit)
		}
	}
	state.Boards = groups
	return nil
}

func reconcilePickems(state *PersistedState, resolver identity.Resolver) error {
	out := make(map[string]map[string]string, len(state.Pickems))
	for raw, picks := range state.Pickems {
		owner := resolver.Resolve(raw)
		if out[owner] == nil {
			out[owner] = map[string]string{}
		}
		for gameID, team := range picks {
			if previous, ok := out[owner][gameID]; ok && previous != team {
				return fmt.Errorf("identity alias migration: pick'em owner %q has conflicting picks for game %q",
					owner, gameID)
			}
			out[owner][gameID] = team
		}
	}
	state.Pickems = out
	return nil
}

func reconcilePickemEnteredAt(state *PersistedState, resolver identity.Resolver) {
	out := make(map[string]time.Time, len(state.PickemEnteredAt))
	for raw, enteredAt := range state.PickemEnteredAt {
		if enteredAt.IsZero() {
			continue
		}
		owner := resolver.Resolve(raw)
		enteredAt = enteredAt.UTC()
		if previous := out[owner]; previous.IsZero() || enteredAt.Before(previous) {
			out[owner] = enteredAt
		}
	}
	state.PickemEnteredAt = out
}

func reconcileBlitzEntries(state *PersistedState, resolver identity.Resolver) error {
	out := make(map[string]map[string]BlitzEntry, len(state.BlitzEntries))
	for raw, entries := range state.BlitzEntries {
		owner := resolver.Resolve(raw)
		if out[owner] == nil {
			out[owner] = map[string]BlitzEntry{}
		}
		for slate, entry := range entries {
			previous, exists := out[owner][slate]
			if !exists {
				out[owner][slate] = cloneBlitzEntry(entry)
				continue
			}
			if !sameBlitzPlayers(previous, entry) {
				return fmt.Errorf("identity alias migration: Blitz owner %q has conflicting entries for slate %q",
					owner, slate)
			}
			if entry.UpdatedAt.After(previous.UpdatedAt) {
				out[owner][slate] = cloneBlitzEntry(entry)
			}
		}
	}
	state.BlitzEntries = out
	return nil
}

func cloneBlitzEntry(entry BlitzEntry) BlitzEntry {
	entry.Players = append([]string(nil), entry.Players...)
	return entry
}

func sameBlitzPlayers(left, right BlitzEntry) bool {
	return reflect.DeepEqual(left.Players, right.Players)
}

// reconcilePlayoffDFSEntries folds Playoff DFS owners onto their canonical
// identity, the same way reconcileBlitzEntries folds Blitz owners. The
// stored shape is slate -> owner -> entry (the Blitz shape is owner ->
// slate), so the outer loop is over slates here. When two aliases of one
// person both hold an entry for the same slate there is no conflict to
// refuse — the entry with the newer UpdatedAt wins, deterministically:
// slates and raw owner keys are visited in sorted order, so an exact
// UpdatedAt tie keeps the first entry in that order. The winning entry's
// Email is rewritten to the canonical owner, matching its new map key.
func reconcilePlayoffDFSEntries(state *PersistedState, resolver identity.Resolver) error {
	out := make(map[string]map[string]PlayoffDFSEntry, len(state.PlayoffDFSEntries))
	slates := make([]string, 0, len(state.PlayoffDFSEntries))
	for slate := range state.PlayoffDFSEntries {
		slates = append(slates, slate)
	}
	sort.Strings(slates)
	for _, slate := range slates {
		byOwner := state.PlayoffDFSEntries[slate]
		rawOwners := make([]string, 0, len(byOwner))
		for raw := range byOwner {
			rawOwners = append(rawOwners, raw)
		}
		sort.Strings(rawOwners)
		for _, raw := range rawOwners {
			entry := byOwner[raw]
			rawOwner := raw
			if strings.TrimSpace(rawOwner) == "" {
				rawOwner = entry.Email
			}
			owner := resolver.Resolve(rawOwner)
			candidate := clonePlayoffDFSEntry(entry)
			candidate.Email = owner
			if out[slate] == nil {
				out[slate] = map[string]PlayoffDFSEntry{}
			}
			if previous, exists := out[slate][owner]; !exists || candidate.UpdatedAt.After(previous.UpdatedAt) {
				out[slate][owner] = candidate
			}
		}
	}
	state.PlayoffDFSEntries = out
	return nil
}

func clonePlayoffDFSEntry(entry PlayoffDFSEntry) PlayoffDFSEntry {
	slots := make(map[string]string, len(entry.Slots))
	for slot, playerID := range entry.Slots {
		slots[slot] = playerID
	}
	entry.Slots = slots
	return entry
}

func reconcileSuperBowlKnockout(state *PersistedState, resolver identity.Resolver) {
	if state == nil || state.SuperBowlKnockout == nil {
		return
	}
	sb := state.SuperBowlKnockout
	if len(sb.FrozenAllocations) > 0 {
		out := make(map[string]int, len(sb.FrozenAllocations))
		for raw, count := range sb.FrozenAllocations {
			out[resolver.Resolve(raw)] += count
		}
		sb.FrozenAllocations = out
	}
	if len(sb.Squares) > 0 {
		out := make(map[string]string, len(sb.Squares))
		for cell, rawOwner := range sb.Squares {
			if strings.TrimSpace(rawOwner) == "" {
				continue
			}
			out[cell] = resolver.Resolve(rawOwner)
		}
		sb.Squares = out
	}
}

func reconcileNotifyPrefs(state *PersistedState, resolver identity.Resolver) error {
	out := make(map[string]map[string]bool, len(state.NotifyPrefs))
	for raw, prefs := range state.NotifyPrefs {
		email := resolver.Resolve(raw)
		if out[email] == nil {
			out[email] = map[string]bool{}
		}
		for category, enabled := range prefs {
			if previous, ok := out[email][category]; ok && previous != enabled {
				return fmt.Errorf("identity alias migration: notification preference for %q/%q conflicts",
					email, category)
			}
			out[email][category] = enabled
		}
	}
	state.NotifyPrefs = out
	return nil
}

func reconcileSentLog(state *PersistedState, resolver identity.Resolver) {
	out := make(map[string]time.Time, len(state.SentLog))
	for key, sentAt := range state.SentLog {
		canonicalKey := key
		if index := strings.LastIndex(key, ":"); index >= 0 {
			suffix := key[index+1:]
			if canonical := resolver.Resolve(suffix); canonical != suffix {
				canonicalKey = key[:index+1] + canonical
			}
		}
		if previous, ok := out[canonicalKey]; !ok || sentAt.Before(previous) {
			out[canonicalKey] = sentAt
		}
	}
	state.SentLog = out
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func identityStateCollections() []collectionID {
	return []collectionID{
		colMembers,
		colCoInvites,
		colBoards,
		colPickems,
		colBlitzEntries,
		colNotifyPrefs,
		colAnnouncements,
		colSentLog,
		colScalars,
	}
}
