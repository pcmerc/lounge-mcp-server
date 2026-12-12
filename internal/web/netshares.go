package web

// Network shares (chat/netshares.go): admins add SMB and NFS shares; people
// they allow browse them and import files into a bot's library or their
// document lab; bots they allow read (and, if allowed, write) with tools.

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"strings"
	"time"

	"mcpserver/internal/chat"
	"mcpserver/internal/docs"
	"mcpserver/internal/mcp"
	"mcpserver/internal/netshare"
)

func init() {
	methods["adminNetShares"] = adminMethod((*Gateway).adminNetShares)
	methods["adminSaveNetShares"] = adminMethod((*Gateway).adminSaveNetShares)
	methods["adminProbeNetShare"] = adminMethod((*Gateway).adminProbeNetShare)
	methods["adminShareLog"] = adminMethod((*Gateway).adminShareLog)
	methods["adminSFTPKey"] = adminMethod((*Gateway).adminSFTPKey)
	methods["shares"] = (*Gateway).myShares
	methods["shareList"] = (*Gateway).shareList
	methods["shareImport"] = (*Gateway).shareImport
	sensitiveMethods["adminSaveNetShares"] = true // who may read the organization's files; holds a password
	setLimit("adminProbeNetShare", 120, time.Hour)
	setLimit("shareList", 1200, time.Hour)
	setLimit("shareImport", 300, time.Hour)
}

func (g *Gateway) adminNetShares(_ context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"shares": g.chat.NetShares()}, nil
}

func (g *Gateway) adminSaveNetShares(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Shares []chat.NetShare `json:"shares"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if err := g.chat.SaveNetShares(ctx, p.Shares); err != nil {
		return nil, inputOrInternal(err)
	}
	var names []string
	for _, s := range p.Shares {
		mode := "ro"
		if s.Writable {
			mode = "rw"
		}
		names = append(names, s.Name+"("+s.Kind+","+mode+",bots="+strings.Join(s.Bots, "+")+")")
	}
	g.log.Printf("web: %s saved network shares: %v", me.ID, names)
	return map[string]any{"shares": g.chat.NetShares()}, nil
}

func (g *Gateway) adminProbeNetShare(ctx context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p chat.NetShare
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	msg, err := g.chat.ProbeNetShare(ctx, p)
	var uk *netshare.UnknownHostKey
	if errors.As(err, &uk) { // SFTP: the admin checks the key and trusts it
		return map[string]any{"ok": false, "error": err.Error(), "host_key": uk.Key, "fingerprint": uk.Fingerprint, "changed": uk.Changed}, nil
	}
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "message": msg}, nil
}

func (g *Gateway) adminShareLog(_ context.Context, _ *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Share string `json:"share"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	return map[string]any{"log": g.chat.ShareLog(p.Share, 200)}, nil
}

func (g *Gateway) myShares(_ context.Context, me *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	return map[string]any{"shares": g.chat.SharesFor(me)}, nil
}

func (g *Gateway) shareList(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Share string `json:"share"`
		Path  string `json:"path"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	list, err := g.chat.ShareList(ctx, me, p.Share, p.Path)
	if errors.Is(err, chat.ErrNotFound) {
		return nil, mcp.NewError(mcp.CodeNotFound, "That share doesn't exist, or isn't one you may use.")
	}
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"entries": list}, nil
}

// shareImport copies files from a share into a bot's library or the
// person's document lab.
func (g *Gateway) shareImport(ctx context.Context, me *chat.User, raw json.RawMessage) (any, *mcp.Error) {
	var p struct {
		Share string   `json:"share"`
		Paths []string `json:"paths"`
		To    string   `json:"to"` // library, lab, mine, collection
		Bot   string   `json:"bot"`
		Coll  string   `json:"collection"`
	}
	if e := decode(raw, &p); e != nil {
		return nil, e
	}
	if len(p.Paths) == 0 || len(p.Paths) > maxFilesPerMessage {
		return nil, badParams("Choose 1 to 10 files.")
	}
	var bot chat.Bot
	switch p.To {
	case "library":
		b, e := g.libraryBot(ctx, me, p.Bot)
		if e != nil {
			return nil, e
		}
		bot = b
	case "lab":
		if e := g.labOn(); e != nil {
			return nil, e
		}
	case "mine":
	case "collection":
		if _, e := g.editableCollection(me, p.Coll); e != nil {
			return nil, e
		}
	default:
		return nil, badParams("Import into a library, the lab, your documents or a collection.")
	}
	var added []any
	var problems []string
	for _, fp := range p.Paths {
		name := cleanFileName(path.Base("/" + strings.ReplaceAll(fp, `\`, "/")))
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		if !docs.Looks(name, nil) && docs.ReaderKinds[ext] == "" {
			problems = append(problems, name+": not a document")
			continue
		}
		data, err := g.chat.ShareRead(ctx, me, p.Share, fp, "import to "+p.To+" "+p.Bot)
		if errors.Is(err, chat.ErrNotFound) {
			return nil, mcp.NewError(mcp.CodeNotFound, "That share doesn't exist, or isn't one you may use.")
		}
		if err != nil {
			problems = append(problems, name+": "+errText(err))
			continue
		}
		record, err := g.chargeUpload(ctx, me, int64(len(data)))
		if err != nil {
			problems = append(problems, capitalize(err.Error())+".")
			break
		}
		var d any
		switch p.To {
		case "library":
			d, err = g.chat.AddLibraryDocument(ctx, bot.Name, name, me.ID, data)
		case "mine":
			d, err = g.chat.AddMyDoc(ctx, me.ID, name, data, false)
		case "collection":
			d, err = g.chat.AddCollectionDoc(ctx, p.Coll, me.ID, name, data, false)
		default:
			d, err = g.chat.AddLabDoc(ctx, me.ID, name, data)
		}
		if err != nil {
			var ie *chat.InputError
			if errors.As(err, &ie) {
				problems = append(problems, ie.Msg)
			} else {
				g.log.Printf("web: share import: %v", err)
				problems = append(problems, name+": couldn't save it")
			}
			continue
		}
		record()
		added = append(added, d)
	}
	return map[string]any{"added": len(added), "problems": problems}, nil
}

func errText(err error) string {
	var ie *chat.InputError
	if errors.As(err, &ie) {
		return ie.Msg
	}
	return "couldn't read it"
}

// adminSFTPKey: the Lounge's public key, for SFTP servers' authorized_keys.
func (g *Gateway) adminSFTPKey(ctx context.Context, _ *chat.User, _ json.RawMessage) (any, *mcp.Error) {
	pub, err := g.chat.SFTPPublicKey(ctx)
	if err != nil {
		return nil, inputOrInternal(err)
	}
	return map[string]any{"public_key": pub}, nil
}
