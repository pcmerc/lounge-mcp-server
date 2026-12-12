// Command mcp-server runs the MCP server over stdio (default) or HTTP.
package main

import (
	"bufio"
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"mcpserver/internal/netproxy"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // so current_time works on hosts without zoneinfo

	"mcpserver"
	"mcpserver/internal/activity"
	"mcpserver/internal/backup"
	"mcpserver/internal/backup/enc"
	"mcpserver/internal/chat"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/llm"
	"mcpserver/internal/media"
	"mcpserver/internal/memory"
	"mcpserver/internal/prompts"
	"mcpserver/internal/server"
	"mcpserver/internal/stt"
	"mcpserver/internal/tlsutil"
	"mcpserver/internal/tools"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
	"mcpserver/internal/web"
)

// version is the Lounge's version, as stampVersion works it out from the
// build (see version.go).
var version = stampVersion()

type options struct {
	mode, addr, promptsDir, toolsFile, botsFile string
	mediaDir, imagesFile, ttsFile, sttFile      string
	videosFile                                  string
	memFile, memDSN                             string
	memMigrate                                  bool
	model                                       string
	timeout                                     time.Duration
	quiet                                       bool
	ollama                                      bool
	ui, signup, secureCookies                   bool
	admins, apiKey                              string
	tlsCert, tlsKey, tlsDir, tlsHosts, redirect string
	tlsAuto                                     bool
	previewAddr, previewURL                     string
	apiKeyFile, allowedHosts, secretKeyFile     string
	sessionKeyFile                              string
	secretKey                                   string // loaded at start (not a flag): sign-ins are signed with a key derived from it
	passkeyOrigin                               string
	trustedProxies                              string
	insecureHTTP                                bool
	// Where chats are kept without MySQL, and backups.
	dataDir                   string
	dataDirSet, memoryOnly    bool
	backupFile, restoreFile   string
	decryptFile               string
	restoreReplace, backupKey bool
	backupDir                 string
	backupEvery               time.Duration
	backupKeep                int
	activityLog               string
	mcpStdio                  bool
	pushContact               string
	testCopy                  bool
	storeKind                 string          // file, mysql or memory (not a flag)
	backups                   *backup.Manager // not a flag
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		os.Exit(resetPasswordMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	var o options
	flag.StringVar(&o.mode, "mode", "stdio", "transport: stdio or http")
	flag.StringVar(&o.addr, "addr", "127.0.0.1:8080", "listen address in http mode")
	flag.StringVar(&o.promptsDir, "prompts", "prompts", "directory of <name>.txt prompt templates (falls back to built-in prompts if missing)")
	flag.StringVar(&o.toolsFile, "tools", "", "JSON file of allowlisted shell tools (optional)")
	flag.StringVar(&o.botsFile, "bots", "", "JSON file of chat bots to create or update at startup (optional)")
	flag.StringVar(&o.mediaDir, "media-dir", "media", "folder for generated pictures; empty turns image generation off")
	flag.StringVar(&o.imagesFile, "image-backends", "", "JSON file of Stable Diffusion generators to create or update at startup (optional)")
	flag.StringVar(&o.ttsFile, "tts-backends", "", "JSON file of Silero voice servers to create or update at startup (optional)")
	flag.StringVar(&o.videosFile, "video-backends", "", "JSON file of ComfyUI video generators to create or update at startup (optional)")
	flag.StringVar(&o.sttFile, "stt-backends", "", "JSON file of Whisper speech recognition servers to create or update at startup (optional)")
	flag.StringVar(&o.memFile, "memory-file", "", "persist memory to this JSON file (optional; chats stay in-process)")
	flag.StringVar(&o.memDSN, "memory-dsn", os.Getenv("MCP_MEMORY_DSN"),
		"MySQL DSN for memory and chat history, e.g. user:pass@tcp(localhost:3306)/mcp (default $MCP_MEMORY_DSN; prefer the env var so the password isn't in ps output)")
	flag.BoolVar(&o.memMigrate, "memory-migrate", true, "create MySQL tables if they don't exist")
	flag.StringVar(&o.model, "model", "", "default model for runPrompt: echo, claude, openai, ollama (default: best available)")
	flag.DurationVar(&o.timeout, "timeout", 5*time.Minute, "per-request timeout (bot turns with local models and tools can be slow)")
	flag.BoolVar(&o.quiet, "quiet", false, "disable request logging")
	flag.BoolVar(&o.ollama, "ollama", false, "add an \"ollama\" model provider for Ollama on this computer (also MCP_OLLAMA=1; setting OLLAMA_HOST adds it at that address)")
	flag.BoolVar(&o.ui, "ui", true, "serve the lounge web UI at / (http mode)")
	flag.BoolVar(&o.signup, "signup", true, "let anyone create a lounge account (default; admins can change it under Settings)")
	flag.StringVar(&o.admins, "admins", "", "comma-separated lounge usernames with admin rights (default: the first account)")
	flag.BoolVar(&o.secureCookies, "secure-cookies", false, "mark session cookies Secure (set when serving over HTTPS)")
	flag.StringVar(&o.tlsCert, "tls-cert", "", "serve HTTPS with this certificate file (PEM; full chain). Reloaded when it changes")
	flag.StringVar(&o.tlsKey, "tls-key", "", "private key for -tls-cert (PEM)")
	flag.BoolVar(&o.tlsAuto, "tls-auto", false, "serve HTTPS with a certificate from a private Lounge CA made for this network (see README)")
	flag.StringVar(&o.tlsDir, "tls-dir", "tls", "where -tls-auto keeps its CA and certificate")
	flag.StringVar(&o.tlsHosts, "tls-hosts", "", "extra comma-separated names or addresses for the -tls-auto certificate (this machine's own are always included)")
	flag.StringVar(&o.previewAddr, "preview-addr", "", "also listen here for previews of bots' websites, on their own origin (e.g. :8444; recommended)")
	flag.StringVar(&o.previewURL, "preview-url", "", "previews' public address when it isn't this host on -preview-addr's port, e.g. https://preview.lounge.lan (a subdomain pointing here or a proxy)")
	flag.StringVar(&o.redirect, "http-redirect", "", "also listen on this address with plain HTTP, redirecting to HTTPS (e.g. :80)")
	flag.StringVar(&o.apiKey, "api-key", os.Getenv("MCP_API_KEY"),
		"bearer token required on /mcp (default $MCP_API_KEY; otherwise one is made and kept in -api-key-file)")
	flag.StringVar(&o.apiKeyFile, "api-key-file", "mcp-api-key", "where the /mcp key is kept when -api-key isn't given (created on first start, mode 0600)")
	flag.StringVar(&o.sessionKeyFile, "session-key-file", "lounge-session-key", "key that signs sign-ins, when $MCP_SESSION_SECRET isn't set (created on first start, mode 0600; servers sharing a database must share it; losing it only signs everyone out)")
	flag.StringVar(&o.secretKeyFile, "secret-key-file", "lounge-secret-key", "key that encrypts saved API keys and passwords, when $MCP_SECRET_KEY isn't set (created on first start, mode 0600; back it up)")
	flag.StringVar(&o.trustedProxies, "trusted-proxy", "", "comma-separated addresses or CIDR ranges of reverse proxies whose X-Forwarded-For/-Proto headers are believed (e.g. 127.0.0.1,10.0.0.0/8)")
	flag.BoolVar(&o.insecureHTTP, "insecure-http", false, "allow plain HTTP on a network address (passwords and sessions travel unencrypted); prefer -tls-auto, -tls-cert or -trusted-proxy")
	flag.StringVar(&o.passkeyOrigin, "passkey-origin", "", "the address passkeys belong to, e.g. https://lounge.example.com (default: whatever name the Lounge is opened by; set it when that varies or a proxy changes the Host header)")
	flag.StringVar(&o.allowedHosts, "allowed-hosts", "", "extra comma-separated host names this server answers to, e.g. lounge.example.com,*.lan (IP addresses, localhost and this machine's name always work; * allows any)")
	flag.StringVar(&o.dataDir, "data-dir", "lounge-data", "where accounts, chats and settings are kept when there's no MySQL (-memory-dsn)")
	flag.BoolVar(&o.memoryOnly, "memory-store", false, "keep chats in memory only, lost at every restart (for trying things out and tests)")
	flag.StringVar(&o.backupFile, "backup", "", "write a backup of everything to this file (.tar.gz) and exit")
	flag.BoolVar(&o.backupKey, "backup-include-key", false, "put the secret key in backups (then the archive alone unlocks saved passwords: keep it safe)")
	flag.StringVar(&o.decryptFile, "decrypt-backup", "", "decrypt an off-site backup copy (.tar.gz.enc) next to it, with LOUNGE_BACKUP_PASSPHRASE or the passphrase typed in, then exit")
	flag.StringVar(&o.restoreFile, "restore", "", "restore a backup (.tar.gz) into this server's store and media folder, then exit")
	flag.BoolVar(&o.restoreReplace, "restore-replace", false, "with -restore: replace accounts and conversations already here (they're lost)")
	flag.StringVar(&o.backupDir, "backup-dir", "backups", "folder for automatic backups and the ones admins make")
	flag.DurationVar(&o.backupEvery, "backup-every", 24*time.Hour, "make a backup this often (0 = only when an admin asks)")
	flag.IntVar(&o.backupKeep, "backup-keep", 3, "how many backups to keep in -backup-dir (the oldest go)")
	flag.StringVar(&o.pushContact, "push-contact", "", "contact push services get with notifications: mailto:you@example.com or an https URL (default: the email sender's address)")
	flag.BoolVar(&o.testCopy, "test-copy", false, "run as a test copy (e.g. of a restored backup): no emails, push notifications, scheduled posts, auto-delete or automatic backups, so it can't reach real people")
	flag.BoolVar(&o.mcpStdio, "mcp-stdio", false, "let admins add MCP servers that are programs this server starts (they run with this server's rights)")
	flag.StringVar(&o.activityLog, "activity-log", "", "the admins' activity log: sign-ins and changes (default: activity.jsonl in -data-dir; \"off\" for none)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "data-dir" {
			o.dataDirSet = true
		}
	})

	// Logs go to stderr: in stdio mode stdout carries protocol messages only.
	logger := log.New(os.Stderr, "[mcp] ", log.LstdFlags)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, o); err != nil {
		logger.Fatal(err)
	}
}

// useFileStore: chats go to -data-dir unless MySQL is set up, -memory-store
// is given, or this is stdio mode (MCP clients start those in folders of
// their choosing) without an explicit -data-dir.
func (o *options) useFileStore() bool {
	return o.memDSN == "" && !o.memoryOnly && (o.mode != "stdio" || o.dataDirSet)
}

func run(ctx context.Context, logger *log.Logger, o options) error {
	if o.decryptFile != "" {
		return runDecrypt(logger, o.decryptFile)
	}
	// Internet-bound requests go through HTTPS_PROXY when it's set (local
	// addresses never do); an admin can change that in the Lounge.
	if err := netproxy.Init(); err != nil {
		logger.Printf("proxy: HTTPS_PROXY can't be used (%v); connecting directly", err)
	} else if p, no, _ := netproxy.Current(); p != "" {
		logger.Printf("proxy: internet-bound requests go through %s (directly: local addresses%s)", p, map[bool]string{true: ", " + no}[no != ""])
	}
	if o.useFileStore() {
		if err := os.MkdirAll(o.dataDir, 0o700); err != nil {
			return fmt.Errorf("-data-dir: %w", err)
		}
		if o.memFile == "" { // the MCP memory lives there too
			o.memFile = filepath.Join(o.dataDir, "memory.json")
		}
	}
	mem, db, closeDB, err := openMemory(ctx, logger, o)
	if err != nil {
		return err
	}
	defer closeDB()

	var chatStore chat.Store
	if db != nil {
		if chatStore, err = chat.NewMySQLStore(ctx, db, memory.HashEmbedder{}, o.memMigrate); err != nil {
			return err
		}
		logger.Printf("chat history: mysql")
		o.storeKind = "mysql"
	} else if o.useFileStore() {
		fs, err := chat.OpenFileStore(o.dataDir, memory.HashEmbedder{})
		if err != nil {
			return fmt.Errorf("data folder: %w", err)
		}
		defer fs.Close()
		chatStore, o.storeKind = fs, "file"
		logger.Printf("chat history: %s", o.dataDir)
	} else {
		chatStore, o.storeKind = chat.NewMemStore(memory.HashEmbedder{}), "memory"
		logger.Printf("chat history: in memory only (lost at restart; drop -memory-store, or use -memory-dsn, to keep it)")
	}
	if o.restoreFile != "" {
		return runRestore(ctx, logger, o, chatStore.(chat.Dumper))
	}
	if o.backupFile != "" {
		return runBackup(ctx, logger, o, chatStore.(chat.Dumper))
	}

	var promptFS fs.FS
	if st, err := os.Stat(o.promptsDir); err == nil && st.IsDir() {
		promptFS = os.DirFS(o.promptsDir)
		logger.Printf("prompts: %s", o.promptsDir)
	} else {
		promptFS = mcpserver.DefaultPrompts()
		logger.Printf("prompts: built-in (no directory at %q)", o.promptsDir)
	}

	registry := tools.NewRegistry()
	for _, t := range tools.Builtins() {
		if err := registry.Register(t); err != nil {
			return err
		}
	}
	if o.toolsFile != "" {
		shellTools, err := tools.LoadShellTools(o.toolsFile)
		if err != nil {
			return fmt.Errorf("load tools: %w", err)
		}
		for _, t := range shellTools {
			if err := registry.Register(t); err != nil {
				return err
			}
		}
		logger.Printf("loaded %d shell tool(s) from %s", len(shellTools), o.toolsFile)
	}

	models, def := llm.FromEnv(o.ollama)
	if o.model != "" {
		if _, ok := models[o.model]; !ok {
			return fmt.Errorf("model %q not available (set its API key env var?)", o.model)
		}
		def = o.model
	}
	logger.Printf("default model: %s", def)

	reqLogger := logger
	if o.quiet {
		reqLogger = nil
	}
	chatSvc := chat.NewService(chatStore, models, registry, mem, reqLogger)
	// Read positions are saved in batches; save the last batch on the way
	// out (before the data folder closes: deferred calls run last-first).
	defer func() { _ = chatSvc.FlushRecords(context.Background()) }()
	if _, ok := models["ollama"]; !ok {
		logger.Printf("no startup \"ollama\" provider (set OLLAMA_HOST, or MCP_OLLAMA=1 / -ollama for Ollama on this computer, or add one under Admin → Model providers)")
	}
	// Saved API keys and passwords are encrypted with a key kept outside the database.
	secretKey := os.Getenv("MCP_SECRET_KEY")
	switch {
	case secretKey != "":
	case o.mode == "stdio":
		// MCP clients start stdio servers in a folder of their choosing, often
		// one that can't be written: use a key file only if it's there.
		if k, err := loadKey(o.secretKeyFile); err == nil {
			secretKey = k
		} else {
			logger.Printf("saved API keys and passwords aren't encrypted: set MCP_SECRET_KEY, or point -secret-key-file at a key (%v)", err)
		}
	default:
		k, created, err := loadOrCreateKey(o.secretKeyFile)
		if err != nil {
			return fmt.Errorf("secret key: %w", err)
		}
		if created {
			logger.Printf("made a key for encrypting saved secrets in %s: back it up with the database (without it, saved API keys and passwords must be entered again)", o.secretKeyFile)
		}
		checkKeyFile(logger, o.secretKeyFile)
		secretKey = k
	}
	o.secretKey = secretKey
	if o.mode == "http" {
		if o.testCopy {
			o.backupEvery = 0
		}
		o.backups = &backup.Manager{Dir: o.backupDir, Every: o.backupEvery, Keep: o.backupKeep, Log: logger,
			Options: func() backup.Options { return backupOptions(o, chatStore.(chat.Dumper)) }}
		go o.backups.Run(ctx)
		if o.backupEvery > 0 {
			logger.Printf("backups: every %s in %s, keeping %d", o.backupEvery, o.backupDir, o.backupKeep)
		}
	}
	chatSvc.SetMCPStdio(o.mcpStdio)
	if secretKey != "" {
		if err := chatSvc.SetSecretKey([]byte(secretKey)); err != nil {
			return fmt.Errorf("MCP_SECRET_KEY: %w", err)
		}
	}
	if n, err := chatSvc.MoveSettingsToRecords(ctx); err != nil {
		logger.Printf("moving lists to records: %v", err)
	} else if n > 0 {
		logger.Printf("moved %d list(s) (pins, saved messages, schedules, libraries, encryption keys) to their own records", n)
	}
	if n, err := chatSvc.SealExisting(ctx); err != nil {
		logger.Printf("encrypting saved secrets: %v", err)
	} else if n > 0 {
		logger.Printf("encrypted %d saved secret(s) that were stored in the clear", n)
	}
	var mediaStore *media.Store
	if o.mediaDir != "" {
		if mediaStore, err = media.New(o.mediaDir); err != nil {
			return err
		}
		chatSvc.EnableImages(mediaStore)
		logger.Printf("pictures: %s", mediaStore.Dir())
		chatSvc.StartCodeHousekeeping() // stops idle code sessions
	} else {
		logger.Printf("pictures: off (no -media-dir)")
	}
	if o.imagesFile != "" {
		if o.mediaDir == "" {
			return errors.New("-image-backends needs -media-dir")
		}
		n, err := loadImageBackends(ctx, chatSvc, o.imagesFile)
		if err != nil {
			return err
		}
		logger.Printf("loaded %d image generator(s) from %s", n, o.imagesFile)
	}
	if o.ttsFile != "" {
		if o.mediaDir == "" {
			return errors.New("-tts-backends needs -media-dir")
		}
		n, err := loadTTSBackends(ctx, chatSvc, o.ttsFile)
		if err != nil {
			return err
		}
		logger.Printf("loaded %d voice server(s) from %s", n, o.ttsFile)
	}
	if o.sttFile != "" {
		n, err := loadSTTBackends(ctx, chatSvc, o.sttFile)
		if err != nil {
			return err
		}
		logger.Printf("loaded %d speech recognition server(s) from %s", n, o.sttFile)
	}
	if o.videosFile != "" {
		n, err := loadVideoBackends(ctx, chatSvc, o.videosFile)
		if err != nil {
			return err
		}
		logger.Printf("loaded %d video generator(s) from %s", n, o.videosFile)
	}
	// Generators and voice servers must exist before bots that use them are loaded.
	if o.botsFile != "" {
		n, err := loadBots(ctx, chatSvc, o.botsFile, logger)
		if err != nil {
			return err
		}
		logger.Printf("loaded %d bot(s) from %s", n, o.botsFile)
	}
	if err := chatSvc.StartAutoReplies(ctx); err != nil {
		logger.Printf("auto replies: %v", err) // not fatal: they resume with the next message
	}
	if o.testCopy {
		logger.Printf("TEST COPY: no emails, push notifications, scheduled posts, auto-delete or automatic backups")
	} else {
		chatSvc.StartSchedules(ctx)
		chatSvc.StartWatchers(ctx) // feeds and watched pages
		go chatSvc.RunAutoDelete(ctx)
	}

	srv, err := server.New(server.Config{
		Name:           "go-mcp-server",
		Version:        version,
		Prompts:        prompts.NewStore(promptFS),
		Tools:          registry,
		Memory:         mem,
		Chat:           chatSvc,
		Models:         models,
		DefaultModel:   def,
		Logger:         reqLogger,
		RequestTimeout: o.timeout,
	})
	if err != nil {
		return err
	}

	switch o.mode {
	case "stdio":
		logger.Printf("serving on stdio")
		return srv.ServeStdio(ctx, os.Stdin, os.Stdout)
	case "http":
		tlsCfg, err := setupTLS(logger, o)
		if err != nil {
			return err
		}
		if tlsCfg != nil {
			o.secureCookies = true
		}
		// Plain HTTP is fine on this machine only: on the network, passwords
		// and session cookies would cross it readable by anyone on the way.
		if tlsCfg == nil && !loopbackAddr(o.addr) && o.ui {
			switch {
			case o.trustedProxies != "":
				logger.Printf("serving plain HTTP on %s for the trusted proxy (%s); it should handle HTTPS", o.addr, o.trustedProxies)
			case o.insecureHTTP:
				logger.Printf("WARNING: plain HTTP on %s: passwords and sessions cross the network unencrypted (-insecure-http)", o.addr)
			default:
				return fmt.Errorf("refusing plain HTTP on %s: sign-ins would cross the network unencrypted. Use -tls-auto (simplest), -tls-cert/-tls-key, a reverse proxy with -trusted-proxy, or -insecure-http to accept the risk", o.addr)
			}
		}
		hosts := newHostSet(o.allowedHosts, o.tlsHosts, o.previewURL, o.passkeyOrigin)
		handler, previews, err := httpHandler(logger, o, srv, chatSvc, registry, mediaStore, hosts)
		if err != nil {
			return err
		}
		handler = hostGuard(hosts, handler)
		if previews != nil {
			previews = hostGuard(hosts, previews)
		}
		logger.Printf("answering to: %s (add names with -allowed-hosts)", hosts)
		scheme := "http"
		if tlsCfg != nil {
			scheme = "https"
			handler = tlsHandler(tlsCfg, handler)
		}
		hs := &http.Server{Addr: o.addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
		servers := []*http.Server{hs}
		if o.previewAddr != "" && previews != nil {
			ps := &http.Server{Addr: o.previewAddr, Handler: previews, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
			servers = append(servers, ps)
			go func() {
				var err error
				if tlsCfg != nil {
					ps.TLSConfig = tlsCfg.TLS
					err = ps.ListenAndServeTLS("", "")
				} else {
					err = ps.ListenAndServe()
				}
				if err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Printf("previews on %s: %v", o.previewAddr, err)
				}
			}()
			logger.Printf("previews of bots' websites on %s://%s/", scheme, o.previewAddr)
		}
		if o.redirect != "" {
			if tlsCfg == nil {
				return errors.New("-http-redirect needs HTTPS (-tls-cert or -tls-auto)")
			}
			rs := &http.Server{Addr: o.redirect, Handler: hostGuard(hosts, redirectHandler(o.addr)), ReadHeaderTimeout: 10 * time.Second}
			servers = append(servers, rs)
			go func() {
				if err := rs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Printf("http redirect on %s: %v", o.redirect, err)
				}
			}()
			logger.Printf("redirecting http://%s to HTTPS", o.redirect)
		}
		go func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			for _, s := range servers {
				_ = s.Shutdown(shutdownCtx)
			}
			chatSvc.CloseMCP() // stops MCP server programs
		}()
		logger.Printf("serving on %s://%s/mcp", scheme, o.addr)
		if o.ui {
			logger.Printf("lounge UI on %s://%s/", scheme, o.addr)
		}
		if tlsCfg != nil {
			hs.TLSConfig = tlsCfg.TLS
			err = hs.ListenAndServeTLS("", "")
		} else {
			err = hs.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	default:
		return fmt.Errorf("unknown mode %q (use stdio or http)", o.mode)
	}
}

func backupOptions(o options, store chat.Dumper) backup.Options {
	return backup.Options{Store: store, StoreKind: o.storeKind, MediaDir: o.mediaDir, MemoryFile: o.memFile,
		SecretKey: []byte(o.secretKey), IncludeKey: o.backupKey, ServerVersion: version}
}

// currentKey is the secret key without making one.
func currentKey(o options) string {
	if k := os.Getenv("MCP_SECRET_KEY"); k != "" {
		return k
	}
	k, _ := loadKey(o.secretKeyFile)
	return k
}

func runBackup(ctx context.Context, logger *log.Logger, o options, store chat.Dumper) error {
	o.secretKey = currentKey(o)
	m, err := backup.WriteFile(ctx, o.backupFile, backupOptions(o, store))
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	logger.Printf("backup written to %s: %d users, %d conversations, %d messages, %d media files%s", o.backupFile,
		m.Counts["users"], m.Counts["conversations"], m.Counts["messages"], m.MediaFiles,
		map[bool]string{true: " and the secret key (keep this file safe)", false: " (not the secret key: back up " + o.secretKeyFile + " too)"}[m.HasSecretKey])
	return nil
}

func runRestore(ctx context.Context, logger *log.Logger, o options, store chat.Dumper) error {
	// An off-site copy (.enc): decrypted first, next to it, with the backup
	// passphrase from LOUNGE_BACKUP_PASSPHRASE or typed in.
	if enc.IsEncrypted(o.restoreFile) {
		plain := strings.TrimSuffix(o.restoreFile, enc.EncSuffix)
		if plain == o.restoreFile {
			plain += ".tar.gz"
		}
		if err := decryptBackup(o.restoreFile, plain); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
		defer os.Remove(plain)
		logger.Printf("decrypted %s", o.restoreFile)
		o.restoreFile = plain
	}
	m, err := backup.Inspect(o.restoreFile)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	logger.Printf("restoring a backup made %s by %s (%s store): %d users, %d conversations, %d messages, %d media files",
		m.CreatedAt.Local().Format("2006-01-02 15:04"), m.ServerVersion, m.Store, m.Counts["users"], m.Counts["conversations"], m.Counts["messages"], m.MediaFiles)
	keyFile := o.secretKeyFile
	if os.Getenv("MCP_SECRET_KEY") != "" {
		keyFile = "" // the key comes from the environment; don't write a file
	}
	res, err := backup.Restore(ctx, o.restoreFile, backup.RestoreOptions{Store: store, MediaDir: o.mediaDir, MemoryFile: o.memFile,
		SecretKeyFile: keyFile, CurrentKey: []byte(currentKey(o)), Replace: o.restoreReplace})
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	logger.Printf("restored into the %s store, and %d media files into %s", o.storeKind, res.MediaFiles, o.mediaDir)
	if res.KeyRestored {
		logger.Printf("the secret key from the backup is now in %s", o.secretKeyFile)
	}
	if res.KeyMismatch {
		logger.Printf("WARNING: saved API keys and passwords in this backup were encrypted with another secret key. Put that key in %s (or MCP_SECRET_KEY), or enter them again", o.secretKeyFile)
	}
	if res.MemorySkipped {
		logger.Printf("the backup's MCP memory file wasn't restored: this server keeps memory in MySQL")
	}
	return nil
}

// openMemory picks the memory backend: MySQL if a DSN is given (its pool is
// returned for the chat store to share), otherwise the in-process store,
// optionally persisted to a JSON file.
func openMemory(ctx context.Context, logger *log.Logger, o options) (memory.Store, *sql.DB, func(), error) {
	noop := func() {}
	if o.memDSN != "" && o.memFile != "" {
		return nil, nil, noop, errors.New("use either -memory-dsn or -memory-file, not both")
	}
	if o.memDSN != "" {
		m, err := memory.NewMySQL(ctx, o.memDSN, memory.MySQLOptions{Migrate: o.memMigrate})
		if err != nil {
			return nil, nil, noop, fmt.Errorf("memory: %w", err)
		}
		logger.Printf("memory: mysql")
		return m, m.DB(), func() { m.Close() }, nil
	}
	m, err := memory.NewInMemory(memory.HashEmbedder{}, o.memFile)
	if err != nil {
		return nil, nil, noop, fmt.Errorf("memory: %w", err)
	}
	if o.memFile != "" {
		logger.Printf("memory: file %s", o.memFile)
	} else {
		logger.Printf("memory: in-process (not persisted)")
	}
	return m, nil, noop, nil
}

// loadImageBackends creates or replaces every generator in {"generators": [...]}.
func loadImageBackends(ctx context.Context, svc *chat.Service, path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("image generators: %w", err)
	}
	var cfg struct {
		Generators []imagegen.Config `json:"generators"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return 0, fmt.Errorf("image generators: %s: %w", path, err)
	}
	for _, g := range cfg.Generators {
		if _, err := svc.SaveImageBackend(ctx, g); err != nil {
			return 0, fmt.Errorf("image generators: %s: %s: %w", path, g.Name, err)
		}
	}
	return len(cfg.Generators), nil
}

// loadSTTBackends creates or replaces every speech recognition server in {"servers": [...]}.
func loadSTTBackends(ctx context.Context, svc *chat.Service, path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("speech recognition servers: %w", err)
	}
	var cfg struct {
		Servers []stt.Config `json:"servers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return 0, fmt.Errorf("speech recognition servers: %s: %w", path, err)
	}
	for _, c := range cfg.Servers {
		if _, err := svc.SaveSTTBackend(ctx, c); err != nil {
			return 0, fmt.Errorf("speech recognition servers: %s: %s: %w", path, c.Name, err)
		}
	}
	return len(cfg.Servers), nil
}

// loadVideoBackends creates or replaces every video generator in
// {"generators": [...]}. A custom workflow can be given inline ("workflow")
// or as a file exported from ComfyUI ("workflow_file", "image_workflow_file",
// relative to the JSON file).
func loadVideoBackends(ctx context.Context, svc *chat.Service, path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("video generators: %w", err)
	}
	var cfg struct {
		Generators []struct {
			videogen.Config
			WorkflowFile      string `json:"workflow_file"`
			ImageWorkflowFile string `json:"image_workflow_file"`
		} `json:"generators"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return 0, fmt.Errorf("video generators: %s: %w", path, err)
	}
	for _, g := range cfg.Generators {
		c := g.Config
		for _, f := range []struct {
			file string
			dst  *string
		}{{g.WorkflowFile, &c.Workflow}, {g.ImageWorkflowFile, &c.ImageWorkflow}} {
			if f.file == "" {
				continue
			}
			if !filepath.IsAbs(f.file) {
				f.file = filepath.Join(filepath.Dir(path), f.file)
			}
			wf, err := os.ReadFile(f.file)
			if err != nil {
				return 0, fmt.Errorf("video generators: %s: %w", c.Name, err)
			}
			*f.dst = string(wf)
		}
		if _, err := svc.SaveVideoBackend(ctx, c); err != nil {
			return 0, fmt.Errorf("video generators: %s: %s: %w", path, c.Name, err)
		}
	}
	return len(cfg.Generators), nil
}

// loadTTSBackends creates or replaces every voice server in {"servers": [...]}.
func loadTTSBackends(ctx context.Context, svc *chat.Service, path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("voice servers: %w", err)
	}
	var cfg struct {
		Servers []tts.Config `json:"servers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return 0, fmt.Errorf("voice servers: %s: %w", path, err)
	}
	for _, c := range cfg.Servers {
		if _, err := svc.SaveTTSBackend(ctx, c); err != nil {
			return 0, fmt.Errorf("voice servers: %s: %s: %w", path, c.Name, err)
		}
	}
	return len(cfg.Servers), nil
}

// loadBots creates or replaces every bot listed in {"bots": [...]}.
func loadBots(ctx context.Context, svc *chat.Service, path string, logger *log.Logger) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("bots: %w", err)
	}
	var cfg struct {
		Bots []chat.Bot `json:"bots"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return 0, fmt.Errorf("bots: %s: %w", path, err)
	}
	backends := map[string]bool{}
	for _, b := range svc.Backends() {
		backends[b.Name] = true
	}
	n := 0
	for _, bot := range cfg.Bots {
		// A bot on a provider that isn't set up (the startup "ollama" without
		// OLLAMA_HOST, say) is left as it is rather than stopping the server.
		if bot.Backend != "" && !backends[bot.Backend] {
			logger.Printf("bots: %s: skipped %s: there's no model provider %q (set it up, or change the file)", path, bot.Name, bot.Backend)
			continue
		}
		// A picture (and its size) set in the Lounge survives restarts unless the file sets one.
		if old, err := svc.Store().GetBot(ctx, bot.Name); err == nil {
			if bot.Picture == "" {
				bot.Picture = old.Picture
			}
			if bot.AvatarSize == "" {
				bot.AvatarSize = old.AvatarSize
			}
			if bot.Access == nil {
				bot.Access = old.Access // who can use it, as set in the Lounge
			}
		}
		if _, err := svc.SaveBot(ctx, bot); err != nil {
			return 0, fmt.Errorf("bots: %s: %w", path, err)
		}
		n++
	}
	return n, nil
}

// httpHandler mounts /mcp and /healthz, plus the lounge UI at / when enabled.
// sessionSecret is the key sign-ins are signed with: MCP_SESSION_SECRET, or
// else its own key file (made on first start), so the key that encrypts saved
// secrets can't also be used to sign people in. Only if that file can't be
// written is it derived from the secret key (HKDF, its own label). Nil: a
// random key per run (signs everyone out at each restart). Either way a
// sign-in also has to match the account's epoch and a device record, kept
// only in the database (web.go), so a leaked signing key alone signs no one in.
func sessionSecret(env, file, secretKey string) (secret []byte, from string, err error) {
	if env != "" {
		if len(env) < 32 {
			return nil, "", errors.New("MCP_SESSION_SECRET must be at least 32 characters")
		}
		return []byte(env), "MCP_SESSION_SECRET", nil
	}
	if file != "" {
		k, created, ferr := loadOrCreateKey(file)
		if ferr == nil {
			s, err := hkdf.Key(sha256.New, []byte(k), []byte("mcpserver lounge"), "lounge session signing v2", 32)
			if created {
				return s, "new " + file, err
			}
			return s, file, err
		}
		err = fmt.Errorf("%s: %w", file, ferr)
	}
	if secretKey == "" {
		return nil, "", err
	}
	s, derr := hkdf.Key(sha256.New, []byte(secretKey), []byte("mcpserver lounge"), "lounge session signing v1", 32)
	if derr != nil {
		return nil, "", derr
	}
	return s, "the secret key", err
}

func httpHandler(logger *log.Logger, o options, srv *server.Server, chatSvc *chat.Service, registry *tools.Registry, mediaStore *media.Store, hosts *hostSet) (http.Handler, http.Handler, error) {
	api := srv.HTTPHandler()
	key := o.apiKey
	if key == "" {
		k, created, err := loadOrCreateKey(o.apiKeyFile)
		if err != nil {
			return nil, nil, fmt.Errorf("/mcp API key: %w", err)
		}
		if created {
			logger.Printf("/mcp: made an API key and saved it in %s (send it as Authorization: Bearer <key>)", o.apiKeyFile)
		}
		key = k
		checkKeyFile(logger, o.apiKeyFile)
	} else if len(key) < 24 {
		return nil, nil, errors.New("-api-key must be at least 24 characters")
	}
	mcpHandler := mcpGuard(key, api)
	logger.Printf("/mcp requires the API key")

	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpHandler)
	if !o.ui {
		mux.Handle("/healthz", api)
		return mux, nil, nil
	}
	secret, from, err := sessionSecret(os.Getenv("MCP_SESSION_SECRET"), o.sessionKeyFile, o.secretKey)
	switch {
	case len(secret) == 0 && err != nil && strings.HasPrefix(err.Error(), "MCP_SESSION_SECRET"):
		return nil, nil, err
	case len(secret) == 0 && err != nil:
		logger.Printf("lounge: couldn't use a session key file (%v)", err)
	case err != nil:
		logger.Printf("lounge: couldn't use a session key file (%v); signing sign-ins with a key derived from the secret key instead", err)
	case strings.HasPrefix(from, "new "):
		logger.Printf("lounge: made a key for signing sign-ins in %s (everyone signs in again once; servers sharing this database need the same file)", strings.TrimPrefix(from, "new "))
	}
	if from != "" && from != "MCP_SESSION_SECRET" && from != "the secret key" {
		checkKeyFile(logger, strings.TrimPrefix(from, "new "))
	}
	if o.backupKey {
		logger.Printf("backups include the secret key (-backup-include-key): anyone with a backup file can read saved API keys, app tokens and memory; keep backups as safe as the key")
	}
	if len(secret) == 0 {
		logger.Printf("lounge: no secret key (MCP_SECRET_KEY or -secret-key-file) and no MCP_SESSION_SECRET; everyone will be signed out when the server restarts")
	}
	preview, err := previewConfig(o)
	if err != nil {
		return nil, nil, err
	}
	if preview.URL == "" && preview.Port == 0 && mediaStore != nil {
		logger.Printf("lounge: previews of bots' websites are served sandboxed from this address; -preview-addr gives them their own (safer)")
	}
	pkOrigin, err := web.PasskeyOrigin(o.passkeyOrigin)
	if err != nil {
		return nil, nil, err
	}
	var actLog *activity.Log
	if o.activityLog != "off" {
		path := o.activityLog
		if path == "" {
			path = filepath.Join(o.dataDir, "activity.jsonl")
		}
		if actLog, err = activity.Open(path); err != nil {
			return nil, nil, fmt.Errorf("activity log: %w", err)
		}
		logger.Printf("activity log: %s", path)
	}
	gw, err := web.New(web.Config{
		Server: srv, Chat: chatSvc, Tools: registry, Secret: secret,
		Admins: strings.Split(o.admins, ","), AllowSignup: o.signup, SecureCookies: o.secureCookies, Logger: logger,
		Media: mediaStore, Preview: preview, TrustedProxies: strings.Split(o.trustedProxies, ","), PasskeyOrigin: pkOrigin, Backups: o.backups, StoreKind: o.storeKind, Activity: actLog, PushContact: o.pushContact, TestCopy: o.testCopy,
		Version: version, Storage: storageDirs(&o),
	})
	if err != nil {
		return nil, nil, err
	}
	mux.Handle("/", gw.Handler())
	mux.Handle("/healthz", gw.HealthHandler()) // and the database answers
	hosts.dynamic = gw.KnownHosts
	if t := gw.SetupToken(); t != "" {
		scheme := "http"
		if o.tlsAuto || o.tlsCert != "" {
			scheme = "https"
		}
		host, port, _ := net.SplitHostPort(o.addr)
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "localhost"
		}
		logger.Printf("lounge: no accounts yet. Create the first (admin) account here: %s://%s/#setup=%s",
			scheme, net.JoinHostPort(host, port), t)
	}
	return mux, gw.PreviewHandler(), nil
}

// previewConfig works out where previews are served.
func previewConfig(o options) (web.PreviewConfig, error) {
	var pc web.PreviewConfig
	if o.previewURL != "" {
		u, err := url.Parse(strings.TrimRight(o.previewURL, "/"))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.User != nil {
			return pc, errors.New("-preview-url should be an address like https://preview.lounge.lan (no path)")
		}
		pc.URL = u.Scheme + "://" + u.Host
		return pc, nil
	}
	if o.previewAddr != "" {
		_, port, err := net.SplitHostPort(o.previewAddr)
		n, perr := strconv.Atoi(port)
		if err != nil || perr != nil || n <= 0 || n > 65535 {
			return pc, errors.New("-preview-addr should be an address like :8444")
		}
		if o.previewAddr == o.addr {
			return pc, errors.New("-preview-addr must differ from -addr: previews need their own origin")
		}
		pc.Port = n
	}
	return pc, nil
}

// setupTLS returns nil when serving plain HTTP.
func setupTLS(logger *log.Logger, o options) (*tlsutil.Config, error) {
	switch {
	case o.tlsAuto && o.tlsCert != "":
		return nil, errors.New("use either -tls-cert/-tls-key or -tls-auto, not both")
	case o.tlsCert != "" || o.tlsKey != "":
		if o.tlsCert == "" || o.tlsKey == "" {
			return nil, errors.New("-tls-cert and -tls-key go together")
		}
		cfg, err := tlsutil.FromFiles(o.tlsCert, o.tlsKey)
		if err != nil {
			return nil, err
		}
		logger.Printf("https: using %s", o.tlsCert)
		return cfg, nil
	case o.tlsAuto:
		var extra []string
		for _, h := range strings.Split(o.tlsHosts, ",") {
			if h = strings.TrimSpace(h); h != "" {
				extra = append(extra, h)
			}
		}
		cfg, err := tlsutil.Auto(o.tlsDir, extra)
		if err != nil {
			return nil, err
		}
		logger.Printf("https: certificate for %s", strings.Join(cfg.Hosts, ", "))
		logger.Printf("https: install the Lounge CA on each device: %s (or download /lounge-ca.crt)", filepath.Join(o.tlsDir, tlsutil.CAFile))
		logger.Printf("https: CA fingerprint (SHA-256) %s", cfg.CAFingerprint)
		return cfg, nil
	}
	return nil, nil
}

// tlsHandler adds HTTPS-only extras: the CA certificate download (automatic
// mode) and HSTS (own certificates only: with a private CA, HSTS would stop
// people from getting past the warning before they've installed the CA).
func tlsHandler(cfg *tlsutil.Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.CAPEM != nil && r.URL.Path == "/lounge-ca.crt" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/x-x509-ca-cert")
			w.Header().Set("Content-Disposition", `attachment; filename="lounge-ca.crt"`)
			w.Header().Set("X-CA-Fingerprint-SHA256", cfg.CAFingerprint)
			_, _ = w.Write(cfg.CAPEM)
			return
		}
		if cfg.Own {
			w.Header().Set("Strict-Transport-Security", "max-age=15552000")
		}
		next.ServeHTTP(w, r)
	})
}

// redirectHandler sends plain-HTTP visitors to the HTTPS address.
func redirectHandler(tlsAddr string) http.Handler {
	_, port, _ := net.SplitHostPort(tlsAddr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host == "" || strings.ContainsAny(host, "/\\@ ") {
			http.Error(w, "bad host", http.StatusBadRequest)
			return
		}
		if strings.Contains(host, ":") { // IPv6
			host = "[" + host + "]"
		}
		target := "https://" + host
		if port != "" && port != "443" {
			target += ":" + port
		}
		http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}

// loopbackAddr: a listen address only this machine can reach.
func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// storageDirs: the folders Admin → Storage reports on.
func storageDirs(o *options) []web.StorageDir {
	var out []web.StorageDir
	if o.storeKind == "file" {
		out = append(out, web.StorageDir{Name: "data", Path: o.dataDir})
	}
	if o.mediaDir != "" {
		out = append(out, web.StorageDir{Name: "media", Path: o.mediaDir})
	}
	if o.backupDir != "" {
		out = append(out, web.StorageDir{Name: "backups", Path: o.backupDir})
	}
	return out
}

// decryptBackup decrypts an off-site copy, with the passphrase from
// LOUNGE_BACKUP_PASSPHRASE or typed on standard input.
func decryptBackup(src, dst string) error {
	pass := os.Getenv("LOUNGE_BACKUP_PASSPHRASE")
	if pass == "" {
		fmt.Fprint(os.Stderr, "Backup passphrase: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no passphrase: set LOUNGE_BACKUP_PASSPHRASE, or type it")
		}
		pass = strings.TrimRight(line, "\r\n")
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%s is there already", dst)
	}
	if err := enc.DecryptFile(src, dst, pass); err != nil {
		return err
	}
	return nil
}

// runDecrypt: -decrypt-backup copy.tar.gz.enc → copy.tar.gz, then exit.
func runDecrypt(logger *log.Logger, src string) error {
	dst := strings.TrimSuffix(src, enc.EncSuffix)
	if dst == src {
		dst += ".tar.gz"
	}
	if err := decryptBackup(src, dst); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	logger.Printf("decrypted into %s", dst)
	return nil
}
