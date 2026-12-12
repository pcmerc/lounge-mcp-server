package chat

// Skills as files: a folder (zipped) with SKILL.md, whose front matter has
// name and description and whose body is the instructions, plus reference
// files beside it. Text files come in as they are; others are left out and
// listed, since a skill here can't run programs.

import (
	"archive/zip"
	"bytes"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const maxSkillZip = 5 << 20

var skillTextExt = map[string]bool{".md": true, ".txt": true, ".csv": true, ".tsv": true, ".json": true, ".yaml": true, ".yml": true,
	".html": true, ".htm": true, ".xml": true, ".py": true, ".js": true, ".ts": true, ".sh": true, ".sql": true, ".toml": true, ".ini": true, ".rst": true}

var frontRe = regexp.MustCompile(`(?s)^\s*---\s*\n(.*?)\n---\s*\n?(.*)$`)

// ParseSkillMD splits SKILL.md into name, description, title and instructions.
func ParseSkillMD(text string) (Skill, error) {
	m := frontRe.FindStringSubmatch(strings.ReplaceAll(text, "\r\n", "\n"))
	if m == nil {
		return Skill{}, inputErr("SKILL.md should start with front matter (--- name: … description: … ---)")
	}
	sk := Skill{Instructions: strings.TrimSpace(m[2])}
	key := ""
	for _, line := range strings.Split(m[1], "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			key = strings.TrimSpace(strings.ToLower(k))
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch key {
			case "name":
				sk.Name = v
			case "description":
				sk.Description = v
			case "title":
				sk.Title = v
			}
			continue
		}
		if key == "description" && strings.TrimSpace(line) != "" { // a folded description
			sk.Description = strings.TrimSpace(sk.Description + " " + strings.TrimSpace(line))
		}
	}
	sk.Description = strings.TrimSpace(strings.TrimLeft(sk.Description, ">|"))
	sk.Name = strings.Trim(nonSkillName.ReplaceAllString(strings.ToLower(sk.Name), "-"), "-")
	if sk.Title == "" {
		if h := regexp.MustCompile(`(?m)^#\s+(.+)$`).FindStringSubmatch(sk.Instructions); h != nil {
			sk.Title = strings.TrimSpace(h[1])
		}
	}
	return sk, nil
}

var nonSkillName = regexp.MustCompile(`[^a-z0-9-]+`)

// ParseSkillZip reads a skill from a zip; skipped lists files left out.
func ParseSkillZip(data []byte) (sk Skill, skipped []string, err error) {
	if len(data) > maxSkillZip {
		return Skill{}, nil, inputErr("a skill's zip can be up to 5 MB")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Skill{}, nil, inputErr("that isn't a zip file")
	}
	// SKILL.md: at the top, or in a single folder.
	var md *zip.File
	for _, f := range zr.File {
		if strings.EqualFold(path.Base(f.Name), "SKILL.md") && (md == nil || strings.Count(f.Name, "/") < strings.Count(md.Name, "/")) {
			md = f
		}
	}
	if md == nil {
		return Skill{}, nil, inputErr("there's no SKILL.md in that zip")
	}
	root := path.Dir(md.Name)
	read := func(f *zip.File) (string, bool) {
		if f.UncompressedSize64 > 1<<20 {
			return "", false
		}
		rc, err := f.Open()
		if err != nil {
			return "", false
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, 1<<20+1))
		if err != nil || len(b) > 1<<20 || !utf8.Valid(b) {
			return "", false
		}
		return string(b), true
	}
	text, ok := read(md)
	if !ok {
		return Skill{}, nil, inputErr("SKILL.md couldn't be read as text")
	}
	if sk, err = ParseSkillMD(text); err != nil {
		return Skill{}, nil, err
	}
	for i, f := range zr.File {
		if f == md || strings.HasSuffix(f.Name, "/") || i > 200 {
			continue
		}
		rel := f.Name
		if root != "." {
			if !strings.HasPrefix(f.Name, root+"/") {
				continue
			}
			rel = strings.TrimPrefix(f.Name, root+"/")
		}
		if strings.Contains(rel, "..") || strings.HasPrefix(path.Base(rel), ".") {
			continue
		}
		if !skillTextExt[strings.ToLower(path.Ext(rel))] {
			skipped = append(skipped, rel)
			continue
		}
		t, ok := read(f)
		if !ok {
			skipped = append(skipped, rel)
			continue
		}
		sk.Files = append(sk.Files, SkillFile{Name: rel, Text: t})
	}
	sort.Slice(sk.Files, func(i, j int) bool { return sk.Files[i].Name < sk.Files[j].Name })
	return sk, skipped, nil
}

// SkillZip writes a skill as a zip: name/SKILL.md and its files.
func SkillZip(sk Skill) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(sk.Name + "/SKILL.md")
	// Writes to a zip in memory don't fail.
	_, _ = io.WriteString(w, "---\nname: "+sk.Name+"\ndescription: "+strings.ReplaceAll(sk.Description, "\n", " ")+"\ntitle: "+sk.Title+"\n---\n\n"+sk.Instructions+"\n")
	for _, f := range sk.Files {
		name := path.Clean("/" + f.Name)[1:]
		if name == "" || strings.EqualFold(name, "SKILL.md") {
			continue
		}
		w, _ := zw.Create(sk.Name + "/" + name)
		_, _ = io.WriteString(w, f.Text)
	}
	zw.Close()
	return buf.Bytes()
}
