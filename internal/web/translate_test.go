package web

import (
	"strings"
	"testing"
)

func TestTranslation(t *testing.T) {
	r := newRig(t)
	ann := r.signup(t, "ann")
	bo := r.signup(t, "bo")
	cy := r.signup(t, "cy")
	room := ann.must("createRoom", map[string]any{"title": "Mix", "visibility": "private", "users": []string{"bo"}})
	id := room["id"].(string)
	sent := bo.must("send", map[string]any{"conversation_id": id, "content": "Hola, ¿cómo estás? Nos vemos mañana en la oficina con el equipo.", "reply": false})
	msg := sent["message"].(map[string]any)["id"].(string)
	if _, e := ann.rpc("translateMessage", map[string]any{"conversation_id": id, "message_id": msg, "lang": "en"}); e == nil {
		t.Fatal("translated with no model set")
	}
	if _, e := bo.rpc("adminSaveTranslation", map[string]any{"backend": "echo"}); e == nil {
		t.Fatal("a person set the translation model")
	}
	ann.must("adminSaveTranslation", map[string]any{"backend": "echo"})
	tr := ann.must("translateMessage", map[string]any{"conversation_id": id, "message_id": msg, "lang": "en"})
	if !strings.Contains(tr["text"].(string), "Hola") || tr["from"] != "es" {
		t.Fatalf("%v", tr)
	}
	// Already in that language: no model call.
	if same := ann.must("translateMessage", map[string]any{"conversation_id": id, "message_id": msg, "lang": "es"}); same["same"] != true {
		t.Fatalf("%v", same)
	}
	// Not in the room: refused.
	if _, e := cy.rpc("translateMessage", map[string]any{"conversation_id": id, "message_id": msg, "lang": "en"}); e == nil {
		t.Fatal("someone outside the room translated its message")
	}
	if d := bo.must("translateText", map[string]any{"text": "See you tomorrow", "lang": "fr"}); !strings.Contains(d["text"].(string), "See you tomorrow") {
		t.Fatalf("%v", d)
	}
	if _, e := bo.rpc("translateText", map[string]any{"text": strings.Repeat("x", 9000), "lang": "fr"}); e == nil {
		t.Fatal("a huge draft accepted")
	}
	p := bo.must("savePrefs", map[string]any{"language": "de", "auto_translate": true})
	if p["language"] != "de" {
		t.Fatal(p)
	}
	if _, e := bo.rpc("savePrefs", map[string]any{"language": "xx"}); e == nil {
		t.Fatal("unknown language accepted")
	}
	b := bo.must("bootstrap", nil)
	if b["prefs"].(map[string]any)["language"] != "de" || b["translation"].(map[string]any)["on"] != true {
		t.Fatal("bootstrap")
	}
}
