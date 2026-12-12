package web

import "testing"

func TestActionLimits(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	room := ann.must("createRoom", map[string]any{"title": "R", "visibility": "private"})
	id := room["id"].(string)
	mid := ann.must("send", map[string]any{"conversation_id": id, "content": "hi"})["message"].(map[string]any)["id"]
	n := 0
	for i := 0; i < actionLimits["pinMessage"].max+5; i++ {
		if _, e := ann.rpc("pinMessage", map[string]any{"conversation_id": id, "message_id": mid, "on": i%2 == 0}); e != nil {
			if e.Code != codeTooMany {
				t.Fatalf("unexpected error %v", e)
			}
			n++
		}
	}
	if n != 5 {
		t.Fatalf("%d calls refused, want 5", n)
	}
	// Other actions, and other people, aren't affected.
	ann.must("saveMessage", map[string]any{"conversation_id": id, "message_id": mid, "on": true})
	bo := r.signup(t, "bo")
	bo.must("listSaved", nil)
}
