package realtime

import "testing"

func TestAcquireDrainSlotIsBoundedAndCancellable(t *testing.T) {
	s := &Server{drainSlots: make(chan struct{}, 1)}

	slot, ok := s.acquireDrainSlot(make(chan struct{}))
	if !ok || slot == nil {
		t.Fatalf("first slot = (%v, %t), want acquired channel", slot, ok)
	}

	done := make(chan struct{})
	close(done)
	if _, ok := s.acquireDrainSlot(done); ok {
		t.Fatal("second slot acquired while the only slot was in use")
	}

	<-slot
	if _, ok := s.acquireDrainSlot(make(chan struct{})); !ok {
		t.Fatal("slot not reusable after release")
	}

	zero := &Server{}
	if slot, ok := zero.acquireDrainSlot(nil); !ok || slot != nil {
		t.Fatalf("zero-value server slot = (%v, %t), want unbounded", slot, ok)
	}
}
