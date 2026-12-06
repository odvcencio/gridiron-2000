package wire

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain gives Wire's package-level league-backed helpers an owned state
// directory. The page render fixture also scopes WIRE_ROOT, but several
// presentation tests call wirePageData and therefore touch league.Default().
func TestMain(m *testing.M) {
	stateDir, err := os.MkdirTemp("", "gridiron-wire-test-state-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create wire test state: %v\n", err)
		os.Exit(1)
	}
	previous, hadPrevious := os.LookupEnv("DATA_FILE")
	// Fail-closed boot (app_build.go's AppConfig.validate, internal/league's
	// IsLocalAppEnv) now treats an unset APP_ENV as production. league.Default()
	// is a process-wide sync.Once singleton, and several tests in this
	// package set DEMO_MODE=true before calling it, so an unset APP_ENV must
	// resolve to a local one before this package's first Default() call.
	previousAppEnv, hadPreviousAppEnv := os.LookupEnv("APP_ENV")
	previousWireRoot, hadPreviousWireRoot := os.LookupEnv("WIRE_ROOT")
	previousOpenStatsRoot, hadPreviousOpenStatsRoot := os.LookupEnv("OPEN_STATS_ROOT")
	if err := os.Setenv("DATA_FILE", filepath.Join(stateDir, "league-state.json")); err != nil {
		_ = os.RemoveAll(stateDir)
		fmt.Fprintf(os.Stderr, "set wire test state: %v\n", err)
		os.Exit(1)
	}
	if previousWireRoot == "" {
		_ = os.Setenv("WIRE_ROOT", filepath.Join(stateDir, "signal-wire"))
	}
	if previousOpenStatsRoot == "" {
		_ = os.Setenv("OPEN_STATS_ROOT", filepath.Join(stateDir, "open-stats"))
	}
	if previousAppEnv == "" {
		if err := os.Setenv("APP_ENV", "test"); err != nil {
			_ = os.RemoveAll(stateDir)
			fmt.Fprintf(os.Stderr, "set wire test app env: %v\n", err)
			os.Exit(1)
		}
	}
	status := m.Run()
	_ = os.RemoveAll(stateDir)
	if hadPrevious {
		_ = os.Setenv("DATA_FILE", previous)
	} else {
		_ = os.Unsetenv("DATA_FILE")
	}
	if hadPreviousAppEnv {
		_ = os.Setenv("APP_ENV", previousAppEnv)
	} else {
		_ = os.Unsetenv("APP_ENV")
	}
	if hadPreviousWireRoot {
		_ = os.Setenv("WIRE_ROOT", previousWireRoot)
	} else {
		_ = os.Unsetenv("WIRE_ROOT")
	}
	if hadPreviousOpenStatsRoot {
		_ = os.Setenv("OPEN_STATS_ROOT", previousOpenStatsRoot)
	} else {
		_ = os.Unsetenv("OPEN_STATS_ROOT")
	}
	os.Exit(status)
}
