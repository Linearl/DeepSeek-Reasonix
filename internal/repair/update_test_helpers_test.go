package repair

import "testing"

// stubRepairExecutable swaps the package-level repairExecutable lookup for the
// duration of one test and restores the previous function via t.Cleanup — the
// same replace/restore lifecycle as the inline save/restore it replaces.
func stubRepairExecutable(t *testing.T, path string) {
	original := repairExecutable
	repairExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { repairExecutable = original })
}

// overwritePendingUpdateForTest simulates an uncooperative on-disk rewrite.
// Production code can only create a new immutable pending transaction.
func overwritePendingUpdateForTest(tx *UpdateTransaction) error {
	return writePendingUpdate(tx, false)
}
