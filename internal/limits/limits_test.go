package limits

import (
	"testing"
	"time"
)

func TestRate(t *testing.T) {
	now := time.Unix(1000, 0)
	r := NewRate(2, 10*time.Second)
	r.Now = func() time.Time { return now }

	if !r.Allow("a") || !r.Allow("a") {
		t.Fatal("de två första ska släppas igenom")
	}
	if r.Allow("a") {
		t.Fatal("den tredje ska nekas")
	}
	if !r.Allow("b") {
		t.Fatal("en annan nyckel har egen gräns")
	}
	now = now.Add(11 * time.Second)
	if !r.Allow("a") {
		t.Fatal("ska släppas igenom när fönstret har passerat")
	}
}

func TestSlots(t *testing.T) {
	s := NewSlots(2)
	if !s.Acquire("a") || !s.Acquire("a") {
		t.Fatal("två platser ska finnas")
	}
	if s.Acquire("a") {
		t.Fatal("tredje platsen ska nekas")
	}
	s.Release("a")
	if !s.Acquire("a") {
		t.Fatal("platsen ska bli ledig efter Release")
	}
}
