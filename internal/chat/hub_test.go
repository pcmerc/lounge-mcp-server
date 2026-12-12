package chat

import "testing"

// A subscriber that falls behind is cut off (to catch up), not left
// missing events; others carry on.
func TestHubCutsOffSlowSubscriber(t *testing.T) {
	h := NewHub()
	slow, cancelSlow := h.Subscribe("c")
	defer cancelSlow()
	fast, cancelFast := h.Subscribe("c")
	defer cancelFast()
	for i := 0; i < hubBuffer+1; i++ {
		h.Publish(Event{Type: "typing", ConversationID: "c"})
		<-fast // keeps up
	}
	n := 0
	for range slow { // drains what it had, then the channel is closed
		n++
	}
	if n != hubBuffer {
		t.Fatalf("got %d events before the cut", n)
	}
	h.Publish(Event{Type: "typing", ConversationID: "c"})
	if _, ok := <-fast; !ok {
		t.Fatal("the subscriber that kept up was cut off")
	}
	cancelSlow() // cancelling after the cut is fine
}
