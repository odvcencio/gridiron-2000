package admin

import (
	"reflect"
	"strings"
	"testing"

	"gridiron-2000/internal/league"
)

func TestApplyPlayoffPreviewFormOverridesRound1LosersClearsConsolation(t *testing.T) {
	base := league.PlayoffConfig{
		TeamCount:        8,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		Consolation:      true,
	}

	opts, hasOverride, err := applyPlayoffPreviewFormOverrides(base, "round1-losers", "2", "true")
	if err != nil {
		t.Fatalf("applyPlayoffPreviewFormOverrides returned error: %v", err)
	}
	if !hasOverride {
		t.Fatal("hasOverride = false, want true")
	}
	if opts.Consolation {
		t.Error("Consolation = true, want false (round1-losers cannot combine with consolation)")
	}
	if opts.BestOfWorst != "round1-losers" {
		t.Errorf("BestOfWorst = %q, want %q", opts.BestOfWorst, "round1-losers")
	}
	if opts.BestOfWorstWeeks != 2 {
		t.Errorf("BestOfWorstWeeks = %d, want 2", opts.BestOfWorstWeeks)
	}
	if !opts.ThirdPlace {
		t.Error("ThirdPlace = false, want true")
	}
	if err := league.ValidatePostseasonConfig(opts, 8, 2); err != nil {
		t.Errorf("ValidatePostseasonConfig(opts, 8, 2) = %v, want nil", err)
	}
}

func TestApplyPlayoffPreviewFormOverridesNonPlayoffClearsToiletBowl(t *testing.T) {
	base := league.PlayoffConfig{
		TeamCount:        4,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		ToiletBowl:       true,
	}

	opts, hasOverride, err := applyPlayoffPreviewFormOverrides(base, "non-playoff", "", "")
	if err != nil {
		t.Fatalf("applyPlayoffPreviewFormOverrides returned error: %v", err)
	}
	if !hasOverride {
		t.Fatal("hasOverride = false, want true")
	}
	if opts.ToiletBowl {
		t.Error("ToiletBowl = true, want false (non-playoff cannot combine with toiletBowl)")
	}
	if opts.BestOfWorst != "non-playoff" {
		t.Errorf("BestOfWorst = %q, want %q", opts.BestOfWorst, "non-playoff")
	}
	if err := league.ValidatePostseasonConfig(opts, 8, 2); err != nil {
		t.Errorf("ValidatePostseasonConfig(opts, 8, 2) = %v, want nil", err)
	}
}

func TestApplyPlayoffPreviewFormOverridesEmptyInputsPreserveBase(t *testing.T) {
	base := league.PlayoffConfig{
		TeamCount:        8,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		Consolation:      true,
		ThirdPlace:       true,
	}

	opts, hasOverride, err := applyPlayoffPreviewFormOverrides(base, "", "", "")
	if err != nil {
		t.Fatalf("applyPlayoffPreviewFormOverrides returned error: %v", err)
	}
	if hasOverride {
		t.Fatal("hasOverride = true, want false")
	}
	if !reflect.DeepEqual(opts, base) {
		t.Errorf("opts = %+v, want base config untouched %+v", opts, base)
	}
}

func TestApplyPlayoffPreviewFormOverridesInvalidBestOfWorstWeeks(t *testing.T) {
	base := league.PlayoffConfig{
		TeamCount:        8,
		StartWeek:        15,
		RoundLengthWeeks: 1,
	}

	for _, raw := range []string{"0", "-2", "abc"} {
		t.Run(raw, func(t *testing.T) {
			_, _, err := applyPlayoffPreviewFormOverrides(base, "", raw, "")
			if err == nil {
				t.Fatalf("bowWeeksRaw %q: error = nil, want error containing %q", raw, "positive integer")
			}
			if !strings.Contains(err.Error(), "positive integer") {
				t.Errorf("bowWeeksRaw %q: error = %q, want it to contain %q", raw, err.Error(), "positive integer")
			}
		})
	}
}

func TestApplyPlayoffPreviewFormOverridesThirdPlaceFalseClearsExisting(t *testing.T) {
	base := league.PlayoffConfig{
		TeamCount:        8,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		ThirdPlace:       true,
	}

	opts, hasOverride, err := applyPlayoffPreviewFormOverrides(base, "", "", "false")
	if err != nil {
		t.Fatalf("applyPlayoffPreviewFormOverrides returned error: %v", err)
	}
	if !hasOverride {
		t.Fatal("hasOverride = false, want true")
	}
	if opts.ThirdPlace {
		t.Error("ThirdPlace = true, want false")
	}
}
