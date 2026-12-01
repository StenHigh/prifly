//go:build qualification

package runtime

import "testing"

// Exercise the complete persistent history on one Run, beyond a repeat's
// largest supported automatic series. Each affirmative answer has a distinct
// request digest, admitted Attempt, and ledger record.
func TestOwnerAttempt101Consents(t *testing.T) {
	t.Parallel()
	checkOwnerSeries(t, 1, 101)
}
