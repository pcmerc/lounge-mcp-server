package chat

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Lists kept as settings by older servers move to records at start-up.
func TestMoveSettingsToRecords(t *testing.T) {
	svc, ctx := newService(t, counting(false))
	st := svc.Store()
	pins, _ := json.Marshal([]Pin{{ReplyRef: ReplyRef{ID: "m1", Excerpt: "hi"}, ConversationID: "c1", At: time.Now()}})
	saved, _ := json.Marshal([]Pin{{ReplyRef: ReplyRef{ID: "m1"}, ConversationID: "c1", At: time.Now()}})
	lib, _ := json.Marshal([]DocRef{{ID: "d1", Name: "faq.md"}})
	sc, _ := json.Marshal(Schedule{ID: "s1", ConversationID: "c1", Bot: "kai", Task: "x", Repeat: "daily", Time: "08:00", TZ: "UTC"})
	key, _ := json.Marshal(E2EKey{UserID: "ann", KeyID: "k1", Public: "p"})
	for name, v := range map[string]string{"pins.c1": string(pins), "saved.ann": string(saved), "library.kai": string(lib),
		"schedule.s1": string(sc), "e2e.key.ann": string(key), "e2e.conv.c1": `{"conversation_id":"c1"}`, "feature.pictures": "false"} {
		if err := st.SetSetting(ctx, name, v); err != nil {
			t.Fatal(err)
		}
	}
	n, err := svc.MoveSettingsToRecords(ctx)
	if err != nil || n != 6 {
		t.Fatalf("moved %d, %v", n, err)
	}
	if p := svc.Pins("c1"); len(p) != 1 || p[0].Excerpt != "hi" {
		t.Fatalf("pins %+v", p)
	}
	if len(svc.Saved("ann")) != 1 || len(svc.Library("kai")) != 1 || len(svc.Schedules("c1")) != 1 || !svc.EncryptedConversation("c1") {
		t.Fatal("something didn't move")
	}
	if k, ok := svc.E2EKeyOf("ann"); !ok || k.KeyID != "k1" {
		t.Fatal("key didn't move")
	}
	vals, _ := st.Settings(ctx)
	if vals["pins.c1"] != "" || vals["feature.pictures"] != "false" {
		t.Fatalf("settings after: %v", vals)
	}
	if n, _ := svc.MoveSettingsToRecords(context.Background()); n != 0 {
		t.Fatal("moved twice")
	}
}
