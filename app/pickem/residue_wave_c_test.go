package pickem

import (
	"net/http/httptest"
	"strings"
	"testing"

	"gridiron-2000/internal/league"
)

func TestPickemSlateSummarizesSharedFreezeAndKeepsExceptions(t *testing.T) {
	games := []league.PickemGameRow{
		{ID: "one", Label: "BUF @ MIA", AwayLine: "BUF +3.5", HomeLine: "MIA -3.5", SpreadState: "FROZEN LINE", SpreadLock: "FROZEN THU 7 PM"},
		{ID: "two", Label: "KC @ DEN", AwayLine: "KC +2", HomeLine: "DEN -2", SpreadState: "FROZEN LINE", SpreadLock: "FROZEN THU 7 PM"},
		{ID: "early", Label: "NYJ @ NE", SpreadState: "FROZEN LINE", SpreadLock: "FROZEN WED 1 PM"},
		{ID: "void", Label: "DAL @ PHI", SpreadState: "NO LINE · VOID", MarketUnavailable: true},
	}
	req := httptest.NewRequest("GET", "/pickem?week=1", nil)
	data := preparePickemData(map[string]any{"week": 1, "week_settled": false, "games": games}, req, "")
	html, err := pickemFragmentRender(data, req)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Join(strings.Fields(html), " ")
	for _, want := range []string{"SOME LINES FROZEN · THU 7 PM", "FROZEN WED 1 PM", "NO LINE · VOID", "BUF +3.5", "MIA -3.5"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in slate: %s", want, body)
		}
	}
	if count := strings.Count(body, "THU 7 PM"); count != 1 {
		t.Errorf("shared freeze appears %d times, want once", count)
	}
	if strings.Contains(body, "Line details") {
		t.Error("obsolete line-details disclosure is still rendered")
	}
}

func TestPickemSharedFreezeReflectsKnownRows(t *testing.T) {
	for _, tc := range []struct {
		name  string
		locks []string
		want  string
	}{
		{"all", []string{"FROZEN THU", "FROZEN THU"}, "LINES FROZEN · THU"},
		{"most", []string{"FREEZES THU", "FREEZES THU", "FROZEN WED"}, "MOST LINES FREEZE · THU"},
		{"some and unknown", []string{"FROZEN THU", "FROZEN THU", "", ""}, "SOME LINES FROZEN · THU"},
		{"different", []string{"FROZEN THU", "FROZEN WED"}, ""},
		{"none", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			games := make([]league.PickemGameRow, len(tc.locks))
			for i, lock := range tc.locks {
				games[i].SpreadLock = lock
			}
			_, got := pickemSharedFreeze(games)
			if got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("void is not counted as a frozen line", func(t *testing.T) {
		games := []league.PickemGameRow{
			{SpreadLock: "FROZEN THU", SpreadState: "FROZEN LINE"},
			{SpreadLock: "FROZEN THU", SpreadState: "FROZEN LINE"},
			{SpreadLock: "FROZEN THU", SpreadState: "NO LINE · VOID", MarketUnavailable: true},
		}
		_, got := pickemSharedFreeze(games)
		if got != "MOST LINES FROZEN · THU" {
			t.Fatalf("summary = %q, want a summary that excludes the void line", got)
		}
	})
}
