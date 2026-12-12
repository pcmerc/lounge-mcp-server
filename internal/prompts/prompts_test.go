package prompts

import (
	"errors"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestParseVarsAndDescription(t *testing.T) {
	p, err := Parse("x", "{{- /* Does a thing. */ -}}\n{{.input}} {{if .style}}{{.style}}{{end}}{{range .memory}}{{.Content}}{{end}}")
	if err != nil {
		t.Fatal(err)
	}
	if p.Description != "Does a thing." {
		t.Errorf("description = %q", p.Description)
	}
	if want := []string{"input", "style"}; !reflect.DeepEqual(p.Vars, want) {
		t.Errorf("vars = %v, want %v (Content inside range and reserved memory must be excluded)", p.Vars, want)
	}
	out, err := p.Render(map[string]any{"input": "hi"})
	if err != nil || out != "hi " {
		t.Errorf("render = %q, %v", out, err)
	}
}

func TestLoadRejectsTraversal(t *testing.T) {
	s := NewStore(fstest.MapFS{"ok.txt": {Data: []byte("hi")}})
	if _, err := s.Load("../etc/passwd"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("expected ErrInvalidName, got %v", err)
	}
	if _, err := s.Load("missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}
