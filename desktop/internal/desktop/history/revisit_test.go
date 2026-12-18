package history

import "testing"

func TestRevisitHeadroom(t *testing.T) {
	const gb = uint64(1 << 30)
	for _, tc := range []struct {
		ok          bool
		total, free uint64
		want        bool
	}{
		{true, 8 * gb, 2 * gb, true}, {true, 8 * gb, 2*gb - 1, false}, {true, 32 * gb, 4*gb - 1, false}, {true, 32 * gb, 4 * gb, true}, {false, 32 * gb, 8 * gb, false}, {true, 0, 8 * gb, false}, {true, 8 * gb, 9 * gb, false},
	} {
		if RevisitHeadroom(tc.ok, tc.total, tc.free) != tc.want {
			t.Fatalf("headroom %+v", tc)
		}
	}
}
