package testutil

import "time"

// TimeLimit is d, or ten times as much under the race detector, which slows
// the code of a scan down by about that factor.
func TimeLimit(d time.Duration) time.Duration {
	if raceEnabled {
		return 10 * d
	}
	return d
}
