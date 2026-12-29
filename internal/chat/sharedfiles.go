package chat

// Shared files: what people share in a conversation that isn't a picture or
// a document, such as compressed files (zip, 7z…) or anything else. They're
// for people to download, nothing more:
//
//   - The server never opens, unpacks or runs them; bots are told a file is
//     there (its name, kind and size) and that they can't open it.
//   - Admins choose the kinds in Document types (ingest.go): compressed
//     files and other files are on until turned off; programs (exe, msi,
//     apk, dmg, Office macro files and the like) are off until turned on.
//     Programs are recognized by their name, and those for Windows, Linux
//     and macOS also by their first bytes, whatever they're called. What's
//     inside a compressed file isn't checked.
//   - Downloads are always sent as attachments, as plain bytes
//     (web/uploads.go), so a browser never shows or runs one in the Lounge.
//   - They're kept with their conversation (media/files.go), deleted with
//     their message or conversation, and in backups.

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// SharedFile is a file shared in a message (its data["files"]).
type SharedFile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"` // archives, programs or other (the Document types key)
	Bytes int    `json:"bytes"`
}

// The kinds' file name extensions. Scripts that are plain text (.sh, .ps1,
// .py, .js…) are documents: docs.Looks reads them as text.
var (
	archiveExts = []string{"zip", "7z", "rar", "tar", "gz", "tgz", "bz2", "tbz2", "xz", "txz", "zst", "lz", "lzma", "lz4", "z", "cab"}
	programExts = []string{
		"exe", "msi", "msix", "msixbundle", "appx", "appxbundle", "appinstaller", "com", "scr", "pif", "cpl", "msc", "msp", "mst",
		"bat", "cmd", "vbs", "vbe", "jse", "wsf", "wsh", "hta", "lnk", "url", "reg", "inf", "psm1", "psd1", "application", "gadget", "chm",
		"dll", "so", "dylib", "jar", "jnlp", "apk", "aab", "xapk", "ipa", "dmg", "pkg", "mpkg", "deb", "rpm", "run", "appimage", "snap", "command",
		"iso", "img", "vhd", "vhdx", "docm", "dotm", "xlsm", "xltm", "xlam", "xll", "pptm", "potm", "ppam", "sldm",
	}
)

// programMagic: the first bytes of programs for Windows (and DOS), Linux,
// macOS (and Java classes), Android, Windows shortcuts, and scripts with a
// #! line.
var programMagic = [][]byte{
	[]byte("MZ"), []byte("\x7fELF"),
	{0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf}, {0xce, 0xfa, 0xed, 0xfe}, {0xcf, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe},
	[]byte("dex\n"), {0x4c, 0x00, 0x00, 0x00, 0x01, 0x14, 0x02, 0x00}, []byte("#!"),
}

// archiveMagic: the first bytes of zip, 7z, RAR, gzip, bzip2, xz and
// zstd files, for ones without a telling name.
var archiveMagic = [][]byte{
	[]byte("PK\x03\x04"), []byte("7z\xbc\xaf\x27\x1c"), []byte("Rar!\x1a\x07"), {0x1f, 0x8b}, []byte("BZh"), []byte("\xfd7zXZ\x00"), {0x28, 0xb5, 0x2f, 0xfd},
}

func hasMagic(data []byte, list [][]byte) bool {
	for _, m := range list {
		if bytes.HasPrefix(data, m) {
			return true
		}
	}
	return false
}

// fileKind sorts a shared file: programs (by name or first bytes), then
// archives, then other.
func fileKind(name string, data []byte) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	switch {
	case slices.Contains(programExts, ext) || hasMagic(data, programMagic):
		return "programs"
	case slices.Contains(archiveExts, ext) || hasMagic(data, archiveMagic):
		return "archives"
	}
	return "other"
}

// FileKinds: the kinds of shared file, as admins set them. The page uses
// them for files in encrypted chats, which the server can't read.
func (s *Service) FileKinds() []IngestType {
	var out []IngestType
	for _, t := range s.IngestTypes() {
		if t.File {
			out = append(out, t)
		}
	}
	return out
}

// CheckSharedFile: a file of a kind admins allow, and not too big. It
// returns the kind.
func (s *Service) CheckSharedFile(name string, data []byte) (string, error) {
	key := fileKind(name, data)
	for _, t := range s.IngestTypes() {
		if t.Key != key {
			continue
		}
		if !t.On {
			switch key {
			case "programs":
				return "", inputErr("%s: programs and installers can't be shared on this server", name)
			case "archives":
				return "", inputErr("%s: compressed files aren't accepted on this server", name)
			}
			return "", inputErr("%s: files of this kind aren't accepted on this server", name)
		}
		if len(data) > t.MaxMB<<20 {
			return "", inputErr("%s: files of this kind can be up to %d MB here", name, t.MaxMB)
		}
		return key, nil
	}
	return "", inputErr("%s: not a kind of file this server accepts", name)
}

// SaveSharedFile keeps a file shared in a conversation (not a picture or a
// document), for people to download.
func (s *Service) SaveSharedFile(convID, name string, data []byte) (SharedFile, error) {
	if s.media == nil {
		return SharedFile{}, inputErr("files need the server's media folder (-media-dir)")
	}
	kind, err := s.CheckSharedFile(name, data)
	if err != nil {
		return SharedFile{}, err
	}
	id, err := s.media.SaveFile(convID, name, data)
	if err != nil {
		return SharedFile{}, inputErr("%s: %v", name, err)
	}
	return SharedFile{ID: id, Name: name, Kind: kind, Bytes: len(data)}, nil
}

// DeleteSharedFile removes a shared file (when its upload failed).
func (s *Service) DeleteSharedFile(convID, id string) {
	if s.media != nil {
		s.media.DeleteFile(convID, id)
	}
}

// SharedFilePath finds a file shared in a conversation, and the name it was
// shared under.
func (s *Service) SharedFilePath(convID, id string) (string, string, error) {
	if s.media == nil {
		return "", "", ErrNotFound
	}
	p, name, err := s.media.FilePath(convID, id)
	if err != nil {
		return "", "", ErrNotFound
	}
	return p, name, nil
}

// FilesOf reads a message's shared files.
func FilesOf(m Message) []SharedFile {
	raw, ok := m.Data["files"]
	if !ok {
		return nil
	}
	var out []SharedFile
	decodeData(raw, &out)
	return out
}

// fileNote is how a message's shared files appear in its text for bots.
func fileNote(m Message) string {
	var parts []string
	for _, f := range FilesOf(m) {
		what := "file"
		switch f.Kind {
		case "archives":
			what = "compressed file"
		case "programs":
			what = "program"
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %s)", f.Name, what, humanBytes(int64(f.Bytes))))
	}
	if len(parts) == 0 {
		return ""
	}
	what := "a file"
	if len(parts) > 1 {
		what = "files"
	}
	return "[shared " + what + " for people to download, which you can't open: " + strings.Join(parts, ", ") + "]"
}
