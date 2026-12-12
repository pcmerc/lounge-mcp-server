// Package prompts loads Go text/template prompt files from a directory
// (prompts/<name>.txt). Files are re-read on every load, so edits take effect
// without a restart.
//
// An optional first-line comment becomes the prompt's description:
//
//	{{- /* Summarize a passage of text. */ -}}
package prompts

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"text/template/parse"
)

var (
	ErrNotFound    = errors.New("prompt not found")
	ErrInvalidName = errors.New("invalid prompt name")

	nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	descRe = regexp.MustCompile(`^\s*\{\{(?:-\s+)?/\*\s*(.*?)\s*\*/(?:\s+-)?\}\}`)
)

// Reserved template keys filled in by the server rather than by callers.
var Reserved = map[string]bool{"memory": true, "session_id": true}

type Prompt struct {
	Name        string
	Description string
	// Vars are the top-level template fields (e.g. {{.input}}), excluding
	// reserved keys. They become MCP prompt arguments.
	Vars []string
	tmpl *template.Template
	all  []string
}

type Store struct {
	fsys fs.FS
}

func NewStore(fsys fs.FS) *Store { return &Store{fsys: fsys} }

func (s *Store) Load(name string) (*Prompt, error) {
	if !nameRe.MatchString(name) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	b, err := fs.ReadFile(s.fsys, name+".txt")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if err != nil {
		return nil, err
	}
	return Parse(name, string(b))
}

// List returns every parseable prompt. Files that fail to parse are skipped
// and reported in the returned error so one typo doesn't hide the rest.
func (s *Store) List() ([]*Prompt, error) {
	files, err := fs.Glob(s.fsys, "*.txt")
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []*Prompt
	var errs []error
	for _, f := range files {
		p, err := s.Load(strings.TrimSuffix(f, ".txt"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, p)
	}
	return out, errors.Join(errs...)
}

func Parse(name, text string) (*Prompt, error) {
	tmpl, err := template.New(name).Parse(text)
	if err != nil {
		return nil, fmt.Errorf("prompt %s: %w", name, err)
	}
	p := &Prompt{Name: name, tmpl: tmpl}
	if m := descRe.FindStringSubmatch(text); m != nil {
		p.Description = m[1]
	}
	set := map[string]bool{}
	if tmpl.Tree != nil {
		collect(tmpl.Tree.Root, true, set)
	}
	for v := range set {
		p.all = append(p.all, v)
		if !Reserved[v] {
			p.Vars = append(p.Vars, v)
		}
	}
	sort.Strings(p.Vars)
	return p, nil
}

// Render executes the template. Variables the caller didn't supply render as
// empty strings rather than "<no value>".
func (p *Prompt) Render(data map[string]any) (string, error) {
	d := make(map[string]any, len(data)+len(p.all))
	for _, v := range p.all {
		d[v] = ""
	}
	d["memory"] = []any{} // always rangeable, even when the caller omits it
	for k, v := range data {
		d[k] = v
	}
	var sb strings.Builder
	if err := p.tmpl.Execute(&sb, d); err != nil {
		return "", fmt.Errorf("render %s: %w", p.Name, err)
	}
	return sb.String(), nil
}

// collect walks the template tree and records top-level field references.
// Inside range/with blocks the dot changes, so fields there are not top-level.
func collect(n parse.Node, top bool, set map[string]bool) {
	switch x := n.(type) {
	case *parse.ListNode:
		if x == nil {
			return
		}
		for _, c := range x.Nodes {
			collect(c, top, set)
		}
	case *parse.ActionNode:
		collectPipe(x.Pipe, top, set)
	case *parse.IfNode:
		collectPipe(x.Pipe, top, set)
		collect(x.List, top, set)
		if x.ElseList != nil {
			collect(x.ElseList, top, set)
		}
	case *parse.RangeNode:
		collectPipe(x.Pipe, top, set)
		collect(x.List, false, set)
		if x.ElseList != nil {
			collect(x.ElseList, top, set)
		}
	case *parse.WithNode:
		collectPipe(x.Pipe, top, set)
		collect(x.List, false, set)
		if x.ElseList != nil {
			collect(x.ElseList, top, set)
		}
	case *parse.TemplateNode:
		collectPipe(x.Pipe, top, set)
	}
}

func collectPipe(p *parse.PipeNode, top bool, set map[string]bool) {
	if p == nil || !top {
		return
	}
	for _, cmd := range p.Cmds {
		for _, arg := range cmd.Args {
			switch a := arg.(type) {
			case *parse.FieldNode:
				set[a.Ident[0]] = true
			case *parse.PipeNode:
				collectPipe(a, top, set)
			case *parse.ChainNode:
				if pn, ok := a.Node.(*parse.PipeNode); ok {
					collectPipe(pn, top, set)
				}
			}
		}
	}
}
