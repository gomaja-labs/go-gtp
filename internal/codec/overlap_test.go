package codec

import "testing"

func TestOverlap(t *testing.T) {
	buf := make([]byte, 8)
	for l := 0; l <= len(buf); l++ {
		for r := l; r <= len(buf); r++ {
			a, b := buf[2:6], buf[l:r]
			want := l < r && l < 6 && r > 2
			if Overlap(a, b) != want || Overlap(b, a) != want {
				t.Fatalf("[2:6] and [%d:%d]: want overlap %v", l, r, want)
			}
		}
	}
	if Overlap(buf, nil) || Overlap(nil, buf) || Overlap(buf, make([]byte, 8)) {
		t.Fatal("disjoint storage reported as overlapping")
	}
}
