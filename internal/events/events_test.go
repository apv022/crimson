package events

import "testing"

func TestResume(t *testing.T) {
	h := NewHub()
	a := h.Publish(Event{Type: "run"})
	h.Publish(Event{Type: "log"})
	s, back := h.Subscribe(a)
	defer s.Cancel()
	if len(back) != 1 || back[0].Type != "log" {
		t.Fatalf("backlog %+v", back)
	}
	s2, back := h.Subscribe(1)
	defer s2.Cancel()
	if len(back) != 1 || back[0].Type != "reset" {
		t.Fatalf("stale id: %+v", back)
	}
	h.Publish(Event{Type: "progress"})
	if e := <-s.C; e.Type != "progress" {
		t.Fatalf("got %+v", e)
	}
}
