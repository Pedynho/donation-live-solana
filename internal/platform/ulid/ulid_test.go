package ulid

import (
	"testing"
	"time"
)

func TestSortableAndUnique(t *testing.T) {
	a := New(time.UnixMilli(1000))
	b := New(time.UnixMilli(2000))
	if len(a) != 26 || len(b) != 26 {
		t.Fatalf("bad length %q %q", a, b)
	}
	if !(a < b) {
		t.Fatalf("not sortable: %s >= %s", a, b)
	}
	if New(time.UnixMilli(1000)) == a {
		t.Fatal("ids should differ")
	}
}
