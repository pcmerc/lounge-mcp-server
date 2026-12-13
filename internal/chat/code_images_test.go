package chat

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mcpserver/internal/media"
	"mcpserver/internal/sandbox"
)

func TestCodeImagesNormalize(t *testing.T) {
	// Settings saved before the list: their one image becomes the list.
	c := CodeConfig{Image: "golang:1.20"}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Image != "golang:1.20" || len(c.Images) != 1 || c.Images[0].Name != "golang:1.20" || c.Images[0].Image != "golang:1.20" || c.Images[0].Groups != nil {
		t.Fatalf("old settings: %+v", c)
	}
	c = CodeConfig{Image: "python:3.12", Images: []CodeImage{
		{Name: "  Go\n 1.20 ", Image: " golang:1.20 "},
		{Image: ""}, // an empty row
		{Name: "Python", Image: "python:3.12", Groups: []string{"g1", " g1", "", "g2"}},
	}}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Image != "python:3.12" || len(c.Images) != 2 || c.Images[0].Name != "Go 1.20" || c.Images[0].Image != "golang:1.20" ||
		strings.Join(c.Images[1].Groups, ",") != "g1,g2" {
		t.Fatalf("list: %+v", c)
	}
	// A default that isn't listed: the first one.
	c = CodeConfig{Image: "gone:1", Images: []CodeImage{{Image: "a:1"}, {Image: "b:1"}}}
	if err := c.Normalize(); err != nil || c.Image != "a:1" || c.Images[0].Name != "a:1" {
		t.Fatalf("default: %+v %v", c, err)
	}
	c = CodeConfig{Images: []CodeImage{{Name: strings.Repeat("é", 100), Image: "a:1"}}}
	if err := c.Normalize(); err != nil || len([]rune(c.Images[0].Name)) != maxCodeImageName {
		t.Fatalf("long name: %q %v", c.Images[0].Name, err)
	}
	many := make([]CodeImage, maxCodeImages+1)
	for i := range many {
		many[i].Image = "img:" + strings.Repeat("x", i+1)
	}
	for _, bad := range []CodeConfig{
		{Images: []CodeImage{{Image: "Bad Image"}}},
		{Images: []CodeImage{{Image: "x; rm -rf /"}}},
		{Images: []CodeImage{{Image: "--privileged"}}},
		{Images: []CodeImage{{Image: "a:1"}, {Image: "a:1"}}},
		{Images: many},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted %+v", bad.Images)
		}
	}
}

func TestCodeImagesAccess(t *testing.T) {
	svc, ctx := newService(t, &scripted{})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []User{{ID: "u1", DisplayName: "Ann"}, {ID: "u2", DisplayName: "Bo"}} {
		if _, err := svc.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	ds, err := svc.SaveGroup(ctx, Group{Name: "data science", Members: []string{"u2"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Who: "everyone", Image: "jupyter:1", Images: []CodeImage{
		{Name: "Go", Image: "golang:1.20"},
		{Name: "Jupyter", Image: "jupyter:1", Groups: []string{ds.ID}},
		{Name: "Python", Image: "python:3.12"},
	}}); err != nil {
		t.Fatal(err)
	}
	names := func(l []CodeImage) string {
		var out []string
		for _, im := range l {
			out = append(out, im.Image)
		}
		return strings.Join(out, ",")
	}
	cfg := svc.CodeConfig()
	if got := names(svc.CodeImagesFor("u1", false)); got != "golang:1.20,python:3.12" {
		t.Fatalf("u1: %s", got)
	}
	if got := names(svc.CodeImagesFor("u2", false)); got != "golang:1.20,jupyter:1,python:3.12" {
		t.Fatalf("u2: %s", got)
	}
	if got := names(svc.CodeImagesFor("u1", true)); got != "golang:1.20,jupyter:1,python:3.12" {
		t.Fatalf("admin: %s", got)
	}
	// The default when it's yours, else your first.
	if d := DefaultCodeImage(cfg, svc.CodeImagesFor("u2", false)); d != "jupyter:1" {
		t.Fatalf("u2 default: %s", d)
	}
	if d := DefaultCodeImage(cfg, svc.CodeImagesFor("u1", false)); d != "golang:1.20" {
		t.Fatalf("u1 default: %s", d)
	}
	for _, tc := range []struct {
		user, want, got string
		admin, ok       bool
	}{
		{"u1", "", "golang:1.20", false, true},
		{"u1", "python:3.12", "python:3.12", false, true},
		{"u1", "jupyter:1", "", false, false},     // another group's
		{"u1", "alpine:latest", "", false, false}, // not listed: not even admins
		{"u1", "alpine:latest", "", true, false},
		{"u1", "jupyter:1", "jupyter:1", true, true},
		{"u2", "jupyter:1", "jupyter:1", false, true},
	} {
		got, err := svc.pickCodeImage(cfg, tc.user, tc.admin, tc.want)
		if (err == nil) != tc.ok || got != tc.got {
			t.Errorf("%s (admin %v) picking %q: %q %v", tc.user, tc.admin, tc.want, got, err)
		}
	}
	// Someone may start sessions but no image is open to them.
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Who: "everyone", Images: []CodeImage{{Image: "jupyter:1", Groups: []string{ds.ID}}}}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}})
	if _, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", ConversationID: conv.ID}); err == nil || !strings.Contains(err.Error(), "no image") {
		t.Fatalf("started with no image of theirs: %v", err)
	}
	if _, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", ConversationID: conv.ID, Image: "jupyter:1"}); err == nil {
		t.Fatal("started in another group's image")
	}
	if _, ok := svc.CodeSessionOf(conv.ID); ok {
		t.Fatal("a session was made")
	}
}

// TestCodeChangeImage starts a session in one image and moves it to
// another, in Docker: the workspace stays, the new image's tools are there.
// LOUNGE_TEST_IMAGE needs python3 (e.g. python:3.12-alpine);
// LOUNGE_TEST_IMAGE2 is any other image with sh (e.g. alpine:3).
func TestCodeChangeImage(t *testing.T) {
	ep, image, image2 := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE"), os.Getenv("LOUNGE_TEST_IMAGE2")
	if ep == "" || image == "" || image2 == "" {
		t.Skip("set LOUNGE_TEST_DOCKER, LOUNGE_TEST_IMAGE and LOUNGE_TEST_IMAGE2 to test against Docker")
	}
	svc, ctx := newService(t, &scripted{})
	m, _ := media.New(t.TempDir())
	svc.EnableImages(m)
	if _, err := svc.SetFeatures(ctx, map[string]bool{FeatureCode: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(ctx, User{ID: "u1", DisplayName: "Ann"}); err != nil {
		t.Fatal(err)
	}
	g, err := svc.SaveGroup(ctx, Group{Name: "others"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 30, Images: []CodeImage{
		{Name: "One", Image: image}, {Name: "Two", Image: image2}, {Name: "Theirs", Image: "busybox:1", Groups: []string{g.ID}},
	}}); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.CreateConversation(ctx, NewConversation{Users: []Participant{{ID: "u1", Name: "Ann"}}})
	cs, err := svc.StartCode(ctx, StartCodeParams{UserID: "u1", UserName: "Ann", ConversationID: conv.ID, Image: image2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.DeleteCode(context.Background(), conv.ID); err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("svc.DeleteCode: %v", err)
		}
	})
	if cs.Image != image2 {
		t.Fatalf("started in %s", cs.Image)
	}
	wait := func(cond func(CodeSession) bool) CodeSession {
		t.Helper()
		deadline := time.Now().Add(3 * time.Minute)
		for {
			cs, _ := svc.CodeSessionOf(conv.ID)
			svc.code.mu.Lock()
			busy := svc.code.changing[cs.ID]
			svc.code.mu.Unlock()
			if !busy && cond(cs) {
				return cs
			}
			if time.Now().After(deadline) {
				evs, _ := svc.CodeEvents(cs, 0, 0)
				t.Fatalf("waited: %+v %+v", cs, evs)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	cs = wait(func(cs CodeSession) bool { return cs.Status != "starting" })
	if _, err := svc.SetCodeMode(ctx, conv.ID, CodeAuto, "Ann"); err != nil {
		t.Fatal(err)
	}
	ev, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "echo kept > notes.txt && mkdir -p /tmp/x && echo gone > /tmp/x/f && cat /etc/os-release | head -1", 0)
	if err != nil || *ev.Exit != 0 {
		t.Fatalf("first image: %+v %v", ev, err)
	}
	old := cs.ContainerID
	// Who may pick what is checked again here.
	for _, bad := range []string{"", image2, "busybox:1", "busybox:latest"} {
		if _, err := svc.ChangeCodeImage(ctx, conv.ID, "u1", "Ann", false, bad); err == nil {
			t.Errorf("changed to %q", bad)
		}
	}
	if _, err := svc.ChangeCodeImage(ctx, conv.ID, "u1", "Ann", false, image); err != nil {
		t.Fatal(err)
	}
	cs = wait(func(cs CodeSession) bool { return cs.Status != "starting" })
	if cs.Status != "running" || cs.Image != image || cs.ContainerID == old || cs.Error != "" {
		evs, _ := svc.CodeEvents(cs, 0, 0)
		t.Fatalf("after the change: %+v %+v", cs, evs)
	}
	cl, _ := sandbox.Dial(ep, "")
	if exists, _, _ := cl.Running(ctx, old); exists {
		t.Fatal("the old container is left")
	}
	ev, err = svc.CodeRun(ctx, conv.ID, "Ann", false, "cat notes.txt; ls /tmp/x 2>&1; id -u; python3 -c 'print(6*7)'", 0)
	if err != nil || !strings.Contains(ev.Output, "kept") || !strings.Contains(ev.Output, "No such file") || !strings.Contains(ev.Output, "1000") ||
		!strings.Contains(ev.Output, "42") {
		t.Fatalf("workspace after the change: %+v %v", ev, err)
	}
	// An image that won't start: back to the one it had, same workspace.
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 30, Images: []CodeImage{
		{Name: "One", Image: image}, {Name: "Missing", Image: "lounge-no-such-image:never"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeCodeImage(ctx, conv.ID, "u1", "Ann", false, "lounge-no-such-image:never"); err != nil {
		t.Fatal(err)
	}
	cs = wait(func(cs CodeSession) bool { return cs.Status != "starting" })
	if cs.Status != "running" || cs.Image != image {
		t.Fatalf("after a failed change: %+v", cs)
	}
	evs, _ := svc.CodeEvents(cs, 0, 0)
	if last := evs[len(evs)-1].Text; !strings.Contains(last, "Couldn't change the image") || !strings.Contains(last, "still runs in "+image) {
		t.Fatalf("last note: %q", last)
	}
	if ev, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat notes.txt", 0); err != nil || !strings.Contains(ev.Output, "kept") {
		t.Fatalf("after a failed change: %+v %v", ev, err)
	}
	// Paused sessions change too, and run afterwards.
	if err := svc.StopCode(ctx, conv.ID, "Ann"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 30, Images: []CodeImage{
		{Name: "One", Image: image}, {Name: "Two", Image: image2},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeCodeImage(ctx, conv.ID, "u1", "Ann", false, image2); err != nil {
		t.Fatal(err)
	}
	cs = wait(func(cs CodeSession) bool { return cs.Status != "starting" })
	if cs.Status != "running" || cs.Image != image2 {
		t.Fatalf("from paused: %+v", cs)
	}
	// Changing the default later doesn't move existing sessions.
	if _, err := svc.SaveCodeConfig(ctx, CodeConfig{Endpoint: ep, Who: "everyone", MemoryMB: 256, CPUs: 1, CommandSec: 30, Image: image, Images: []CodeImage{
		{Name: "One", Image: image},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.StopCode(ctx, conv.ID, "Ann"); err != nil {
		t.Fatal(err)
	}
	if spec := svc.codeSpec(cs, svc.CodeConfig()); spec.Image != image2 {
		t.Fatalf("spec image: %s", spec.Image)
	}
	if ev, err := svc.CodeRun(ctx, conv.ID, "Ann", false, "cat notes.txt", 0); err != nil || !strings.Contains(ev.Output, "kept") {
		t.Fatalf("resumed: %+v %v", ev, err)
	}
}
