package connectors

// Searching and reading, app by app. Every id a bot gives is checked
// against the app's own id format before it's used in an address.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"mcpserver/internal/docs"
)

const maxResults = 8

var (
	driveIDRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{8,200}$`)
	graphIDRe   = regexp.MustCompile(`^[A-Za-z0-9!_.-]{4,300}$`)
	jiraKeyRe   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,30}-[0-9]{1,9}$`)
	digitsRe    = regexp.MustCompile(`^[0-9]{1,20}$`)
	siteIDRe    = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
	ghNameRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	glPathRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+){1,20}$`)
	filePathBad = regexp.MustCompile(`(^|/)\.\.?(/|$)|^/|//|[\x00-\x1f\\]`)
)

var errBadID = errors.New("that isn't an id this app gave (search first, and use an id from the results)")

// Search looks for query in the app.
func (c *Client) Search(ctx context.Context, query string) ([]Item, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 300 {
		return nil, errors.New("search for a few words (up to 300 characters)")
	}
	switch c.P.ID {
	case "google":
		return c.driveSearch(ctx, query)
	case "microsoft":
		return c.graphSearch(ctx, query)
	case "atlassian":
		return c.atlassianSearch(ctx, query)
	case "github":
		return c.githubSearch(ctx, query)
	case "gitlab":
		return c.gitlabSearch(ctx, query)
	}
	return nil, errors.New("unknown app")
}

// Read reads one item by the id Search gave.
func (c *Client) Read(ctx context.Context, id string) (Doc, error) {
	if len(id) > 600 {
		return Doc{}, errBadID
	}
	switch c.P.ID {
	case "google":
		return c.driveRead(ctx, id)
	case "microsoft":
		return c.graphRead(ctx, id)
	case "atlassian":
		return c.atlassianRead(ctx, id)
	case "github":
		return c.githubRead(ctx, id)
	case "gitlab":
		return c.gitlabRead(ctx, id)
	}
	return Doc{}, errors.New("unknown app")
}

// toText turns a downloaded file into text.
func toText(ctx context.Context, name string, data []byte) (string, error) {
	r, err := docs.Extract(ctx, name, data)
	if err != nil {
		return "", fmt.Errorf("couldn't read %s as text: %v", name, err)
	}
	return r.Text, nil
}

// ---------------------------------------------------------------- Google Drive

func (c *Client) driveSearch(ctx context.Context, q string) ([]Item, error) {
	esc := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(q)
	v := url.Values{"q": {"fullText contains '" + esc + "' and trashed = false"}, "pageSize": {strconv.Itoa(maxResults)},
		"fields": {"files(id,name,mimeType,webViewLink,modifiedTime)"}, "supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"}}
	var r struct {
		Files []struct{ ID, Name, MimeType, WebViewLink, ModifiedTime string } `json:"files"`
	}
	if err := c.getJSON(ctx, "/drive/v3/files?"+v.Encode(), &r); err != nil {
		return nil, err
	}
	out := []Item{}
	for _, f := range r.Files {
		out = append(out, Item{ID: f.ID, Title: f.Name, Kind: driveKind(f.MimeType), URL: f.WebViewLink, Modified: f.ModifiedTime})
	}
	return out, nil
}

func driveKind(m string) string {
	switch m {
	case "application/vnd.google-apps.document":
		return "Google Doc"
	case "application/vnd.google-apps.spreadsheet":
		return "Google Sheet"
	case "application/vnd.google-apps.presentation":
		return "Google Slides"
	case "application/vnd.google-apps.folder":
		return "folder"
	}
	return "file"
}

func (c *Client) driveRead(ctx context.Context, id string) (Doc, error) {
	if !driveIDRe.MatchString(id) {
		return Doc{}, errBadID
	}
	var f struct{ ID, Name, MimeType, WebViewLink string }
	base := "/drive/v3/files/" + url.PathEscape(id)
	if err := c.getJSON(ctx, base+"?supportsAllDrives=true&fields=id,name,mimeType,webViewLink", &f); err != nil {
		return Doc{}, err
	}
	d := Doc{Title: f.Name, URL: f.WebViewLink}
	export := map[string]string{"application/vnd.google-apps.document": "text/plain", "application/vnd.google-apps.spreadsheet": "text/csv",
		"application/vnd.google-apps.presentation": "text/plain"}
	if m, ok := export[f.MimeType]; ok {
		b, _, err := c.get(ctx, base+"/export?mimeType="+url.QueryEscape(m), "*/*", maxFile)
		if err != nil {
			return Doc{}, err
		}
		d.Text = string(b)
		return d, nil
	}
	if strings.HasPrefix(f.MimeType, "application/vnd.google-apps.") {
		return Doc{}, fmt.Errorf("%s is a %s, which can't be read as text", f.Name, driveKind(f.MimeType))
	}
	b, _, err := c.get(ctx, base+"?alt=media&supportsAllDrives=true", "*/*", maxFile)
	if err != nil {
		return Doc{}, err
	}
	d.Text, err = toText(ctx, f.Name, b)
	return d, err
}

// ---------------------------------------------------------------- Microsoft 365

func (c *Client) graphSearch(ctx context.Context, q string) ([]Item, error) {
	req := map[string]any{"requests": []any{map[string]any{"entityTypes": []string{"driveItem"}, "query": map[string]string{"queryString": q}, "size": maxResults}}}
	body, _ := json.Marshal(req)
	// (A POST, but only a search: Graph has no GET for searching SharePoint.)
	b, _, err := c.do(ctx, "POST", "/search/query", body, "", maxJSON)
	if err != nil {
		return nil, err
	}
	var r struct {
		Value []struct {
			HitsContainers []struct {
				Hits []struct {
					Resource struct {
						ID, Name, WebURL     string
						LastModifiedDateTime string `json:"lastModifiedDateTime"`
						ParentReference      struct {
							DriveID string `json:"driveId"`
						} `json:"parentReference"`
					} `json:"resource"`
				} `json:"hits"`
			} `json:"hitsContainers"`
		} `json:"value"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	out := []Item{}
	for _, v := range r.Value {
		for _, hc := range v.HitsContainers {
			for _, h := range hc.Hits {
				res := h.Resource
				if res.ParentReference.DriveID == "" || res.ID == "" {
					continue
				}
				out = append(out, Item{ID: res.ParentReference.DriveID + "|" + res.ID, Title: res.Name, Kind: "file", URL: res.WebURL, Modified: res.LastModifiedDateTime})
			}
		}
	}
	return out, nil
}

func (c *Client) graphRead(ctx context.Context, id string) (Doc, error) {
	drive, item, ok := strings.Cut(id, "|")
	if !ok || !graphIDRe.MatchString(drive) || !graphIDRe.MatchString(item) {
		return Doc{}, errBadID
	}
	base := "/drives/" + url.PathEscape(drive) + "/items/" + url.PathEscape(item)
	var f struct {
		Name, WebURL string
		Folder       *struct{} `json:"folder"`
	}
	if err := c.getJSON(ctx, base+"?$select=name,webUrl,folder", &f); err != nil {
		return Doc{}, err
	}
	if f.Folder != nil {
		return Doc{}, fmt.Errorf("%s is a folder", f.Name)
	}
	b, _, err := c.get(ctx, base+"/content", "*/*", maxFile)
	if err != nil {
		return Doc{}, err
	}
	text, err := toText(ctx, f.Name, b)
	return Doc{Title: f.Name, URL: f.WebURL, Text: text}, err
}

// ---------------------------------------------------------------- Jira & Confluence

// cqlString quotes text for JQL and CQL.
func cqlString(q string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(q) + `"`
}

func (c *Client) site(id string) (Site, bool) {
	for _, s := range c.Sites {
		if s.ID == id {
			return s, true
		}
	}
	return Site{}, false
}

func (c *Client) atlassianSearch(ctx context.Context, q string) ([]Item, error) {
	out := []Item{}
	var firstErr error
	for _, s := range c.Sites {
		if !siteIDRe.MatchString(s.ID) {
			continue
		}
		jv := url.Values{"jql": {"text ~ " + cqlString(q) + " ORDER BY updated DESC"}, "maxResults": {strconv.Itoa(maxResults)}, "fields": {"summary,updated,status"}}
		var jr struct {
			Issues []struct {
				Key    string `json:"key"`
				Fields struct {
					Summary, Updated string
				} `json:"fields"`
			} `json:"issues"`
		}
		if err := c.getJSON(ctx, "/ex/jira/"+s.ID+"/rest/api/3/search/jql?"+jv.Encode(), &jr); err == nil {
			for _, is := range jr.Issues {
				out = append(out, Item{ID: "jira:" + s.ID + ":" + is.Key, Title: is.Key + " " + is.Fields.Summary, Kind: "Jira issue",
					URL: strings.TrimRight(s.URL, "/") + "/browse/" + is.Key, Where: s.Name, Modified: is.Fields.Updated})
			}
		} else if firstErr == nil {
			firstErr = err
		}
		cv := url.Values{"cql": {"type = page AND text ~ " + cqlString(q)}, "limit": {strconv.Itoa(maxResults)}}
		var cr struct {
			Results []struct {
				Content struct {
					ID, Title string
				} `json:"content"`
				URL          string `json:"url"`
				LastModified string `json:"lastModified"`
			} `json:"results"`
		}
		if err := c.getJSON(ctx, "/ex/confluence/"+s.ID+"/wiki/rest/api/search?"+cv.Encode(), &cr); err == nil {
			for _, r := range cr.Results {
				if !digitsRe.MatchString(r.Content.ID) {
					continue
				}
				out = append(out, Item{ID: "confluence:" + s.ID + ":" + r.Content.ID, Title: r.Content.Title, Kind: "Confluence page",
					URL: strings.TrimRight(s.URL, "/") + "/wiki" + r.URL, Where: s.Name, Modified: r.LastModified})
			}
		} else if firstErr == nil {
			firstErr = err
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func (c *Client) atlassianRead(ctx context.Context, id string) (Doc, error) {
	parts := strings.SplitN(id, ":", 3)
	if len(parts) != 3 {
		return Doc{}, errBadID
	}
	s, ok := c.site(parts[1])
	if !ok || !siteIDRe.MatchString(s.ID) {
		return Doc{}, errBadID
	}
	switch parts[0] {
	case "jira":
		if !jiraKeyRe.MatchString(parts[2]) {
			return Doc{}, errBadID
		}
		var is struct {
			Key    string `json:"key"`
			Fields struct {
				Summary     string          `json:"summary"`
				Description json.RawMessage `json:"description"`
				Status      struct{ Name string }
				Assignee    *struct{ DisplayName string } `json:"assignee"`
				Reporter    *struct{ DisplayName string } `json:"reporter"`
				Created     string                        `json:"created"`
				Updated     string                        `json:"updated"`
				Comment     struct {
					Comments []struct {
						Author  struct{ DisplayName string } `json:"author"`
						Body    json.RawMessage              `json:"body"`
						Created string                       `json:"created"`
					} `json:"comments"`
				} `json:"comment"`
			} `json:"fields"`
		}
		if err := c.getJSON(ctx, "/ex/jira/"+s.ID+"/rest/api/3/issue/"+url.PathEscape(parts[2])+"?fields=summary,description,status,assignee,reporter,created,updated,comment", &is); err != nil {
			return Doc{}, err
		}
		var sb strings.Builder
		f := is.Fields
		fmt.Fprintf(&sb, "%s: %s\nStatus: %s\n", is.Key, f.Summary, f.Status.Name)
		if f.Assignee != nil {
			fmt.Fprintf(&sb, "Assignee: %s\n", f.Assignee.DisplayName)
		}
		if f.Reporter != nil {
			fmt.Fprintf(&sb, "Reporter: %s\n", f.Reporter.DisplayName)
		}
		fmt.Fprintf(&sb, "Created: %s, updated: %s\n\n%s\n", f.Created, f.Updated, adfText(f.Description))
		for _, cm := range f.Comment.Comments {
			fmt.Fprintf(&sb, "\n--- %s (%s):\n%s\n", cm.Author.DisplayName, cm.Created, adfText(cm.Body))
		}
		return Doc{Title: is.Key + " " + f.Summary, URL: strings.TrimRight(s.URL, "/") + "/browse/" + is.Key, Text: sb.String()}, nil
	case "confluence":
		if !digitsRe.MatchString(parts[2]) {
			return Doc{}, errBadID
		}
		var p struct {
			Title string `json:"title"`
			Body  struct {
				Storage struct {
					Value string `json:"value"`
				} `json:"storage"`
			} `json:"body"`
			Links struct {
				WebUI string `json:"webui"`
			} `json:"_links"`
		}
		if err := c.getJSON(ctx, "/ex/confluence/"+s.ID+"/wiki/api/v2/pages/"+parts[2]+"?body-format=storage", &p); err != nil {
			return Doc{}, err
		}
		text, err := toText(ctx, "page.html", []byte("<html><body>"+p.Body.Storage.Value+"</body></html>"))
		return Doc{Title: p.Title, URL: strings.TrimRight(s.URL, "/") + "/wiki" + p.Links.WebUI, Text: text}, err
	}
	return Doc{}, errBadID
}

// adfText pulls the text out of Atlassian Document Format.
func adfText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil { // older APIs: plain text
		return s
	}
	var node any
	if json.Unmarshal(raw, &node) != nil {
		return ""
	}
	var sb strings.Builder
	var walk func(n any, depth int)
	walk = func(n any, depth int) {
		if depth > 50 {
			return
		}
		m, ok := n.(map[string]any)
		if !ok {
			return
		}
		if t, ok := m["text"].(string); ok {
			sb.WriteString(t)
		}
		if kids, ok := m["content"].([]any); ok {
			for _, k := range kids {
				walk(k, depth+1)
			}
		}
		switch m["type"] {
		case "paragraph", "heading", "listItem", "codeBlock", "blockquote", "tableRow":
			sb.WriteString("\n")
		case "hardBreak":
			sb.WriteString("\n")
		}
	}
	walk(node, 0)
	return strings.TrimSpace(sb.String())
}

// ---------------------------------------------------------------- GitHub

func (c *Client) githubSearch(ctx context.Context, q string) ([]Item, error) {
	out := []Item{}
	var ir struct {
		Items []struct {
			Number        int       `json:"number"`
			Title         string    `json:"title"`
			HTMLURL       string    `json:"html_url"`
			RepositoryURL string    `json:"repository_url"`
			UpdatedAt     string    `json:"updated_at"`
			PullRequest   *struct{} `json:"pull_request"`
		} `json:"items"`
	}
	errIssues := c.getJSON(ctx, "/search/issues?"+url.Values{"q": {q}, "per_page": {strconv.Itoa(maxResults)}}.Encode(), &ir)
	for _, it := range ir.Items {
		repo := it.RepositoryURL
		if i := strings.LastIndex(repo, "/repos/"); i >= 0 {
			repo = repo[i+len("/repos/"):]
		}
		if _, _, ok := splitRepo(repo); !ok {
			continue
		}
		kind := "issue"
		if it.PullRequest != nil {
			kind = "pull request"
		}
		out = append(out, Item{ID: "issue:" + repo + "#" + strconv.Itoa(it.Number), Title: it.Title, Kind: kind, URL: it.HTMLURL, Where: repo, Modified: it.UpdatedAt})
	}
	var cr struct {
		Items []struct {
			Path       string `json:"path"`
			HTMLURL    string `json:"html_url"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
		} `json:"items"`
	}
	errCode := c.getJSON(ctx, "/search/code?"+url.Values{"q": {q}, "per_page": {"5"}}.Encode(), &cr)
	for _, it := range cr.Items {
		out = append(out, Item{ID: "file:" + it.Repository.FullName + ":" + it.Path, Title: path.Base(it.Path), Kind: "file", URL: it.HTMLURL, Where: it.Repository.FullName})
	}
	if len(out) == 0 && errIssues != nil {
		return nil, errIssues
	}
	if len(out) == 0 && errCode != nil {
		return nil, errCode
	}
	return out, nil
}

// splitRepo checks "owner/repo".
func splitRepo(s string) (string, string, bool) {
	o, r, ok := strings.Cut(s, "/")
	return o, r, ok && ghNameRe.MatchString(o) && ghNameRe.MatchString(r) && o != "." && o != ".." && r != "." && r != ".."
}

func escapePath(p string) (string, bool) {
	if p == "" || len(p) > 400 || filePathBad.MatchString(p) {
		return "", false
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/"), true
}

func (c *Client) githubRead(ctx context.Context, id string) (Doc, error) {
	kind, rest, _ := strings.Cut(id, ":")
	switch kind {
	case "issue":
		repo, num, ok := strings.Cut(rest, "#")
		o, r, okRepo := splitRepo(repo)
		if !ok || !okRepo || !digitsRe.MatchString(num) {
			return Doc{}, errBadID
		}
		base := "/repos/" + url.PathEscape(o) + "/" + url.PathEscape(r) + "/issues/" + num
		var is struct {
			Title, Body, State, HTMLURL string
			User                        struct{ Login string }
			CreatedAt                   string `json:"created_at"`
		}
		if err := c.getJSON(ctx, base, &is); err != nil {
			return Doc{}, err
		}
		var cms []struct {
			User      struct{ Login string }
			Body      string
			CreatedAt string `json:"created_at"`
		}
		_ = c.getJSON(ctx, base+"/comments?per_page=50", &cms)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s#%s: %s\nState: %s, by %s, %s\n\n%s\n", repo, num, is.Title, is.State, is.User.Login, is.CreatedAt, is.Body)
		for _, cm := range cms {
			fmt.Fprintf(&sb, "\n--- %s (%s):\n%s\n", cm.User.Login, cm.CreatedAt, cm.Body)
		}
		return Doc{Title: is.Title, URL: is.HTMLURL, Text: sb.String()}, nil
	case "file":
		repo, p, ok := strings.Cut(rest, ":")
		o, r, okRepo := splitRepo(repo)
		ep, okPath := escapePath(p)
		if !ok || !okRepo || !okPath {
			return Doc{}, errBadID
		}
		b, _, err := c.get(ctx, "/repos/"+url.PathEscape(o)+"/"+url.PathEscape(r)+"/contents/"+ep, "application/vnd.github.raw", maxFile)
		if err != nil {
			return Doc{}, err
		}
		text, err := fileText(ctx, p, b)
		return Doc{Title: repo + "/" + p, URL: "https://github.com/" + repo + "/blob/HEAD/" + ep, Text: text}, err
	}
	return Doc{}, errBadID
}

// fileText: source and text files as they are; documents extracted.
func fileText(ctx context.Context, name string, b []byte) (string, error) {
	if docs.Looks(name, b) {
		if t, err := toText(ctx, name, b); err == nil {
			return t, nil
		}
	}
	if !utf8Valid(b) {
		return "", fmt.Errorf("%s isn't text", name)
	}
	return string(b), nil
}

func utf8Valid(b []byte) bool {
	return !strings.ContainsRune(string(b), 0) && strings.ToValidUTF8(string(b), "�") == string(b)
}

// ---------------------------------------------------------------- GitLab

func (c *Client) gitlabSearch(ctx context.Context, q string) ([]Item, error) {
	out := []Item{}
	var firstErr error
	for _, scope := range []string{"issues", "merge_requests"} {
		var r []struct {
			IID       int    `json:"iid"`
			ProjectID int    `json:"project_id"`
			Title     string `json:"title"`
			WebURL    string `json:"web_url"`
			UpdatedAt string `json:"updated_at"`
			Refs      struct {
				Full string `json:"full"`
			} `json:"references"`
		}
		if err := c.getJSON(ctx, "/search?"+url.Values{"scope": {scope}, "search": {q}, "per_page": {"6"}}.Encode(), &r); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, it := range r {
			kind, sep, k := "issue", "#", "issue"
			if scope == "merge_requests" {
				kind, sep, k = "merge request", "!", "mr"
			}
			out = append(out, Item{ID: k + ":" + strconv.Itoa(it.ProjectID) + sep + strconv.Itoa(it.IID), Title: it.Title, Kind: kind, URL: it.WebURL, Where: it.Refs.Full, Modified: it.UpdatedAt})
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// glProject: a project id (digits) or path ("group/project"), escaped.
func glProject(s string) (string, bool) {
	if digitsRe.MatchString(s) {
		return s, true
	}
	if glPathRe.MatchString(s) && !strings.Contains(s, "..") {
		return url.PathEscape(s), true
	}
	return "", false
}

func (c *Client) gitlabRead(ctx context.Context, id string) (Doc, error) {
	kind, rest, _ := strings.Cut(id, ":")
	switch kind {
	case "issue", "mr":
		sep, coll := "#", "issues"
		if kind == "mr" {
			sep, coll = "!", "merge_requests"
		}
		proj, iid, ok := strings.Cut(rest, sep)
		p, okP := glProject(proj)
		if !ok || !okP || !digitsRe.MatchString(iid) {
			return Doc{}, errBadID
		}
		base := "/projects/" + p + "/" + coll + "/" + iid
		var is struct {
			Title, Description, State string
			WebURL                    string `json:"web_url"`
			Author                    struct{ Username string }
			CreatedAt                 string `json:"created_at"`
		}
		if err := c.getJSON(ctx, base, &is); err != nil {
			return Doc{}, err
		}
		var notes []struct {
			Body      string
			System    bool
			Author    struct{ Username string }
			CreatedAt string `json:"created_at"`
		}
		_ = c.getJSON(ctx, base+"/notes?per_page=50&sort=asc", &notes)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s: %s\nState: %s, by %s, %s\n\n%s\n", rest, is.Title, is.State, is.Author.Username, is.CreatedAt, is.Description)
		for _, n := range notes {
			if !n.System {
				fmt.Fprintf(&sb, "\n--- %s (%s):\n%s\n", n.Author.Username, n.CreatedAt, n.Body)
			}
		}
		return Doc{Title: is.Title, URL: is.WebURL, Text: sb.String()}, nil
	case "file":
		proj, fp, ok := strings.Cut(rest, ":")
		p, okP := glProject(proj)
		if !ok || !okP {
			return Doc{}, errBadID
		}
		if fp == "" || len(fp) > 400 || filePathBad.MatchString(fp) {
			return Doc{}, errBadID
		}
		b, _, err := c.get(ctx, "/projects/"+p+"/repository/files/"+url.PathEscape(fp)+"/raw?ref=HEAD", "*/*", maxFile)
		if err != nil {
			return Doc{}, err
		}
		text, err := fileText(ctx, fp, b)
		return Doc{Title: proj + "/" + fp, Text: text}, err
	}
	return Doc{}, errBadID
}
