package history

// RevisitHeadroom permits one temporary exception to the normal idle timeout.
// An unknown or inconsistent reading must not weaken the original bound.
func RevisitHeadroom(known bool, total, free uint64) bool {
	return known && total > 0 && free <= total && free >= max(2<<30, total/8)
}
