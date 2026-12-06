package league

import (
	"sync"
	"time"
)

var tzLocationCache sync.Map

// cachedLoadLocation memoizes time.LoadLocation by IANA timezone name so hot
// read paths (fingerprints, waivers, Pick'em slates) do not re-parse embedded
// tzdata on every invocation. Errors are not cached so transient/test cases
// behave identically to time.LoadLocation.
func cachedLoadLocation(name string) (*time.Location, error) {
	if cached, ok := tzLocationCache.Load(name); ok {
		return cached.(*time.Location), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || loc == nil {
		return loc, err
	}
	actual, _ := tzLocationCache.LoadOrStore(name, loc)
	return actual.(*time.Location), nil
}
