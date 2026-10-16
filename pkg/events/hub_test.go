package events

import (
	"testing"
	"time"
)

func TestHubFansOutAndUnsubscribes(t *testing.T) {
	hub := NewHub()
	a, stopA := hub.Subscribe(10)
	b, stopB := hub.Subscribe(10)
	hub.Publish(Event{Type: "one"})
	for _, ch := range []<-chan Event{a, b} {
		if e := <-ch; e.Type != "one" || e.At.IsZero() {
			t.Fatalf("event = %+v", e)
		}
	}
	stopA()
	stopA()
	if _, open := <-a; open {
		t.Fatal("the channel stayed open after unsubscribing")
	}
	hub.Publish(Event{Type: "two"})
	if e := <-b; e.Type != "two" {
		t.Fatalf("event = %+v", e)
	}
	if hub.Subscribers() != 1 {
		t.Fatalf("subscribers = %d", hub.Subscribers())
	}
	stopB()
}

func TestHubNeverBlocksOnSlowSubscribers(t *testing.T) {
	hub := NewHub()
	slow, stop := hub.Subscribe(1)
	defer stop()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			hub.Publish(Event{Type: "e"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked")
	}
	if len(slow) != 1 {
		t.Fatalf("buffered %d events", len(slow))
	}
	hub.Close()
	var nilHub *Hub
	nilHub.Publish(Event{})
}
