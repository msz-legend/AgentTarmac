// Command agenthubd runs the AgentTarmac daemon: it hosts the ACP bridge on
// 127.0.0.1:8799 (Bearer auth), registers the Claude Code and Codex runtime
// adapters, serves the embedded Web console and owns the SQLite store
// (WAL, retention per decision G).
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/buildinfo"
	"github.com/agenttarmac/agenttarmac/internal/push"
	"github.com/agenttarmac/agenttarmac/internal/relay"
	"github.com/agenttarmac/agenttarmac/internal/runner"
	"github.com/agenttarmac/agenttarmac/internal/server"
	"github.com/agenttarmac/agenttarmac/internal/tasks"
)

func main() {
	var (
		addr          = flag.String("addr", "127.0.0.1:8799", "listen address (loopback by default)")
		data          = flag.String("data", "data", "data directory for the SQLite database and token file")
		token         = flag.String("token", "", "API bearer token (default: $AGENTHUB_TOKEN or OS keyring)")
		bootstrapCode = flag.String("bootstrap-code", "", "one-time Web console bootstrap code (default: generated and printed at startup)")
		devMode       = flag.Bool("dev", false, "development mode: the console bootstrap code stays reusable and is written to <data>/bootstrap-code.txt")
		sessionTTL    = flag.Duration("session-ttl", 0, "console session idle TTL (default 8h; minimum 30s)")
		legacyToken   = flag.Bool("legacy-token-file", false, "also write the daemon token to <data>/token for legacy CLI clients")
		retentionDays = flag.String("retention-days", "90", "session retention in days; 0 = keep forever (PRD D9 default; suggest 90 for a rolling window)")
		wecomWebhook  = flag.String("wecom-webhook", "", "WeCom group-bot full webhook URL (default: $AGENTHUB_WECOM_WEBHOOK; PRD M2)")
		wecomBotID    = flag.String("wecom-bot-id", "", "WeCom group-bot id (default: $AGENTHUB_WECOM_BOT_ID)")
		wecomBotToken = flag.String("wecom-bot-token", "", "WeCom group-bot token (used as webhook key; default: $AGENTHUB_WECOM_BOT_TOKEN)")
		// WeCom AI bot (智能机器人) long-connection channel. Bot ID + Secret
		// are NOT a webhook: they authenticate a subscribe frame over
		// wss://openws.work.weixin.qq.com (official doc path/101463).
		wecomAibotID       = flag.String("wecom-aibot-id", "", "WeCom AI bot id (default: $AGENTHUB_WECOM_AIBOT_ID)")
		wecomAibotSecret   = flag.String("wecom-aibot-secret", "", "WeCom AI bot secret (default: $AGENTHUB_WECOM_AIBOT_SECRET)")
		wecomAibotChatID   = flag.String("wecom-aibot-chat-id", "", "WeCom AI bot target chat: userid for single chat, chatid for group (default: $AGENTHUB_WECOM_AIBOT_CHAT_ID)")
		wecomAibotChatType = flag.Int("wecom-aibot-chat-type", 1, "WeCom AI bot chat type: 1=single, 2=group, 0=omit (default: $AGENTHUB_WECOM_AIBOT_CHAT_TYPE)")
		wecomAibotWSURL    = flag.String("wecom-aibot-ws-url", "", "override WeCom AI bot WS endpoint (tests/private deployment; default: $AGENTHUB_WECOM_AIBOT_WS_URL)")
		taskConc           = flag.Int("task-concurrency", 2, "max concurrently running managed tasks (PRD F6)")
		taskTimeoutMin     = flag.Int("task-timeout-minutes", 60, "hard cap per managed task run; 0 disables (vibe-trial A1)")
		relayURL           = flag.String("relay", "", "self-hosted relay URL (wss://host/relay/hub/<id>?token=…; PRD D8, default off)")
		feishuWebhook      = flag.String("feishu-webhook", "", "Feishu custom-bot webhook URL (default: $AGENTHUB_FEISHU_WEBHOOK)")
		feishuSecret       = flag.String("feishu-secret", "", "Feishu custom-bot sign secret (default: $AGENTHUB_FEISHU_SECRET)")
	)
	flag.Parse()

	logger := log.New(os.Stdout, "agenthubd ", log.LstdFlags|log.Lmsgprefix)

	dbPath := filepath.Join(*data, "agenthub.db")
	db, err := acpclient.InitDB(dbPath)
	if err != nil {
		logger.Fatalf("init database: %v", err)
	}
	defer db.Close()
	store := acpclient.NewStore(db)

	bridge := server.NewBridge(logger)
	bridge.SetStore(store)
	apiToken, err := resolveToken(*token, *data, *legacyToken)
	if err != nil {
		logger.Fatalf("resolve api token: %v", err)
	}
	srv := server.NewServer(*addr, bridge, store, apiToken, logger)
	if *bootstrapCode != "" {
		srv.SetBootstrapCode(*bootstrapCode)
	}
	if *sessionTTL > 0 {
		server.SetConsoleSessionTTL(*sessionTTL)
		logger.Printf("console session TTL: %s", server.ConsoleSessionTTL)
	}
	if *devMode {
		srv.SetDevMode(true)
		codePath := filepath.Join(*data, "bootstrap-code.txt")
		if err := os.MkdirAll(*data, 0o700); err == nil {
			_ = os.WriteFile(codePath, []byte(srv.BootstrapCode()+"\n"), 0o600)
		}
		logger.Printf("Web console bootstrap code (dev: reusable, also %s): %s", codePath, srv.BootstrapCode())
	} else {
		logger.Printf("Web console bootstrap code (one-time): %s", srv.BootstrapCode())
	}
	logger.Printf("AgentTarmac build %s (commit %s, built %s)", buildinfo.Display(), buildinfo.Commit, buildinfo.BuildTime)
	srv.SetRetention(parseDays(*retentionDays))
	// Phone thin-client pairing (P1): stable hubID + long-lived pairing secret
	// persisted in <data>. The relay URL's hub id is normalized to this stable
	// identity so the QR entry and the relay registration agree.
	srv.SetPairingStore(*data)
	srv.SetEntryURLs(relayBrowserEntry(*relayURL, srv.HubID()), "http://"+*addr+"/")

	// Web Push (PRD F9/M1.5): VAPID keys persist in the data dir so browser
	// subscriptions stay valid across daemon restarts.
	pushMgr, err := push.NewManager(
		filepath.Join(*data, "vapid.json"),
		filepath.Join(*data, "push-subs.json"),
		logger,
	)
	if err != nil {
		logger.Printf("web push disabled: %v", err)
	} else {
		srv.SetPush(pushMgr)
	}

	// Native session resume (PRD F7): attached CC/Codex sessions continue via
	// the vendor CLI; output flows back through the frame pipeline.
	srv.SetRunner(runner.New(runnerSink{bridge: bridge}, logger))

	// F6 task queue (PRD D13): 任务队列 + 看板 + 全托管派发. Managed agents
	// dispatch via ACP adapters (claude-agent-acp / codex-acp / opencode acp
	// / hermes-acp) whose permission modes route every tool use through
	// session/request_permission into the unified approval inbox.
	queue := tasks.New(store, bridge, runnerSink{bridge: bridge}, *taskConc)
	// Pause persistence (vibe-trial B11) + per-run watchdog (vibe-trial A1).
	queue.SetStatePath(filepath.Join(*data, "queue_state.json"))
	if *taskTimeoutMin > 0 {
		queue.SetTaskTimeout(time.Duration(*taskTimeoutMin) * time.Minute)
	}
	srv.SetTasks(queue)

	// ACP-managed tasks route every session/request_permission through the
	// unified Hub inbox: the same BaseAdapter the connectors use answers the
	// gate, so a human verdict in the placement queue unblocks the agent.
	queue.SetPermissionDecider(func(ctx context.Context, kind string, in acpclient.HookIntake) (acpclient.Decision, string, error) {
		a, err := bridge.AdapterFor(kind)
		if err != nil {
			return acpclient.TimedOutDecision(), "", err
		}
		return a.IntakeToolCall(ctx, in, acpclient.IntakeTimeout)
	})

	// File-system browser + recent-CWD memory for task dispatch (PC + Web).
	srv.SetFSBrowser(*data)
	logger.Printf("task queue ready (concurrency %d; managed agents dispatch via ACP adapters — claude-agent-acp/codex-acp must be on PATH)", *taskConc)

	// Feishu webhook notifier (decision F).
	webhook := *feishuWebhook
	if webhook == "" {
		webhook = os.Getenv("AGENTHUB_FEISHU_WEBHOOK")
	}
	if webhook != "" {
		secret := *feishuSecret
		if secret == "" {
			secret = os.Getenv("AGENTHUB_FEISHU_SECRET")
		}
		srv.SetNotifier(server.NewFeishuNotifier(webhook, secret, store, logger))
		logger.Printf("feishu webhook notifier enabled")
	}
	// AI bot (long connection) takes precedence when configured. Bot ID +
	// Secret are credentials for a WebSocket subscribe frame; they are NOT a
	// group-bot webhook key (feeding the secret into webhook/send yields
	// errcode 93000 "invalid webhook url").
	aibotID := firstNonEmpty(*wecomAibotID, os.Getenv("AGENTHUB_WECOM_AIBOT_ID"))
	aibotSecret := firstNonEmpty(*wecomAibotSecret, os.Getenv("AGENTHUB_WECOM_AIBOT_SECRET"))
	aibotChatID := firstNonEmpty(*wecomAibotChatID, os.Getenv("AGENTHUB_WECOM_AIBOT_CHAT_ID"))
	aibotChatType := *wecomAibotChatType
	// An explicit -wecom-aibot-chat-type flag wins over the env var; otherwise
	// env may override the default of 1. flag.Visit distinguishes "set to 1"
	// from "left at the default 1".
	flagSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "wecom-aibot-chat-type" {
			flagSet = true
		}
	})
	if !flagSet {
		if raw := os.Getenv("AGENTHUB_WECOM_AIBOT_CHAT_TYPE"); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil {
				aibotChatType = v
			}
		}
	}
	aibotWSURL := firstNonEmpty(*wecomAibotWSURL, os.Getenv("AGENTHUB_WECOM_AIBOT_WS_URL"))
	if aibotID != "" || aibotSecret != "" || aibotChatID != "" {
		if aibotID == "" || aibotSecret == "" || aibotChatID == "" {
			logger.Fatalf("wecom aibot: -wecom-aibot-id, -wecom-aibot-secret and -wecom-aibot-chat-id are all required together")
		}
		srv.SetWecomNotifier(server.NewWecomAibotNotifier(server.WecomAibotConfig{
			BotID:    aibotID,
			Secret:   aibotSecret,
			ChatID:   aibotChatID,
			ChatType: aibotChatType,
			WSURL:    aibotWSURL,
		}, store, logger))
		logger.Printf("wecom aibot notifier enabled (long connection, bot tail %s)", maskTail(aibotID))
	} else {
		wecom := os.Getenv("AGENTHUB_WECOM_WEBHOOK")
		if *wecomWebhook != "" {
			wecom = *wecomWebhook
		} else {
			botID := firstNonEmpty(*wecomBotID, os.Getenv("AGENTHUB_WECOM_BOT_ID"))
			tok := firstNonEmpty(*wecomBotToken, os.Getenv("AGENTHUB_WECOM_BOT_TOKEN"))
			if tok != "" {
				// From Bot ID + Token: WeCom group bot send URL is
				// https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=<token>
				wecom = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=" + tok
			}
			_ = botID // retained for config parity; the webhook key is the token
		}
		if wecom != "" {
			srv.SetWecomNotifier(server.NewWecomNotifier(wecom, store, logger))
			logger.Printf("wecom webhook notifier enabled")
		}
	}

	// Runtime adapters (decision A): Claude Code + Codex; ACP-native CLIs
	// (OpenCode, Hermes — PRD §7 L1 via ACP) ride the same BaseAdapter with
	// their own kind so approvals, sessions and memory stay kind-scoped.
	register := func(kind string, a server.ACPAdapter) {
		if err := bridge.Register(a); err != nil {
			logger.Fatalf("register %s adapter: %v", kind, err)
		}
	}
	claudeAdapter, err := acpclient.NewClaudeCodeAdapter(store, srv)
	if err != nil {
		logger.Fatalf("create claude code adapter: %v", err)
	}
	register(acpclient.AgentKindClaudeCode, claudeAdapter)
	codexAdapter, err := acpclient.NewCodexAdapter(store, srv)
	if err != nil {
		logger.Fatalf("create codex adapter: %v", err)
	}
	register(acpclient.AgentKindCodex, codexAdapter)
	for _, kind := range []string{
		acpclient.AgentKindOpenCode,
		acpclient.AgentKindHermes,
		acpclient.AgentKindKiloCode,
		acpclient.AgentKindDeepSeekHarness,
	} {
		a, err := acpclient.NewBaseAdapter(kind, store, srv)
		if err != nil {
			logger.Fatalf("create %s adapter: %v", kind, err)
		}
		register(kind, a)
	}
	for _, a := range []server.ACPAdapter{claudeAdapter, codexAdapter} {
		if err := a.Initialize(context.Background()); err != nil {
			logger.Fatalf("initialize %s adapter: %v", a.AgentKind(), err)
		}
	}

	// Retention sweep (decision G: 默认保留 90 天).
	retention := parseDays(*retentionDays)
	if retention > 0 {
		sweep := func() {
			cutoff := time.Now().AddDate(0, 0, -retention).Unix()
			n, err := store.PurgeSessionsBefore(context.Background(), cutoff)
			if err != nil {
				logger.Printf("retention sweep failed: %v", err)
				return
			}
			if n > 0 {
				logger.Printf("retention sweep: purged %d sessions older than %d days", n, retention)
				// PRD 5.6: the deletion itself is recorded (删除动作留痕).
				_, _ = store.InsertNotificationWithDedup(context.Background(), &acpclient.Notification{
					NotificationType: "system",
					Title:            "保留期清理",
					Body:             fmt.Sprintf("已清理 %d 个超过 %d 天未活动的会话（PRD 5.6 滚动窗口）", n, retention),
					TailHash:         fmt.Sprintf("retention|%s|%d", time.Now().Format("2006-01-02"), n),
				})
			}
		}
		sweep()
		go func() {
			ticker := time.NewTicker(24 * time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				sweep()
			}
		}()
		logger.Printf("retention policy: %d days", retention)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Public relay (PRD D8): Hub dials OUT; off by default (§9 red line 1:
	// 默认关闭、显式开启).
	if *relayURL != "" {
		dialURL := relayDialURL(*relayURL, srv.HubID())
		// The WS tunnel (phone's live event stream) needs the daemon's local
		// WS address so the Dialer can bridge /{hubID}/ws to srv's own /ws.
		dialer := &relay.Dialer{RelayURL: dialURL, Handler: srv.Handler(), LocalAddr: srv.Addr(), Log: logger}
		go func() {
			if err := dialer.Run(ctx); err != nil && ctx.Err() == nil {
				logger.Printf("relay: %v", err)
			}
		}()
		logger.Printf("relay link enabled: %s (hub %s)", dialURL, srv.HubID())
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	logger.Printf("AgentTarmac daemon listening on http://%s (agent kinds: %v)", srv.Addr(), bridge.AgentKinds())
	logger.Printf("Web console: http://%s/", srv.Addr())
	logger.Printf("API token: %s", tokenHint(*token, *data))

	select {
	case err := <-errCh:
		logger.Fatalf("server: %v", err)
	case <-ctx.Done():
		logger.Printf("shutting down...")
		if err := srv.Shutdown(); err != nil {
			logger.Printf("shutdown error: %v", err)
		}
		_ = claudeAdapter.Finalize()
		_ = codexAdapter.Finalize()
	}
}

func parseDays(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 90
	}
	return n
}

// relayDialURL normalizes the hub id in a configured relay URL to the
// daemon's stable identity, so the QR entry (which uses the stable hubID)
// reaches the same hub the Dialer registers.
func relayDialURL(relayURL, hubID string) string {
	if relayURL == "" || hubID == "" {
		return relayURL
	}
	u, err := url.Parse(relayURL)
	if err != nil {
		return relayURL
	}
	u.Path = "/relay/hub/" + hubID
	return u.String()
}

// relayBrowserEntry derives the browser-facing relay URL from a hub relay
// URL: wss→https, ws→http, /relay/hub/{id}?token=… → /{hubID}/.
func relayBrowserEntry(relayURL, hubID string) string {
	if relayURL == "" || hubID == "" {
		return ""
	}
	u, err := url.Parse(relayURL)
	if err != nil {
		return ""
	}
	scheme := "https"
	if u.Scheme == "ws" {
		scheme = "http"
	}
	return scheme + "://" + u.Host + "/" + hubID + "/"
}

// firstNonEmpty returns the first non-empty string (flag beats env).
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// maskTail shows only the last 6 chars of a credential in logs.
func maskTail(s string) string {
	if len(s) > 6 {
		return s[len(s)-6:]
	}
	return s
}

// resolveToken prefers explicit configuration, then the OS keyring. A legacy
// <data>/token file is migrated into the keyring and removed by default. The
// plaintext file is written only when -legacy-token-file is explicitly set.
// AGENTHUB_KEYRING_SERVICE overrides the keyring service name (tests, profiles).
func resolveToken(flagToken, dataDir string, legacyFile bool) (string, error) {
	if flagToken != "" {
		return flagToken, nil
	}
	if env := os.Getenv("AGENTHUB_TOKEN"); env != "" {
		return env, nil
	}
	const keyringUser = "api-token"
	keyringService := os.Getenv("AGENTHUB_KEYRING_SERVICE")
	if keyringService == "" {
		keyringService = "AgentHub"
	}
	if tok, err := keyring.Get(keyringService, keyringUser); err == nil && len(tok) >= 32 {
		return tok, nil
	}
	tokenPath := filepath.Join(dataDir, "token")
	if raw, err := os.ReadFile(tokenPath); err == nil {
		tok := string(trimSpaceBytes(raw))
		if len(tok) >= 32 {
			if err := keyring.Set(keyringService, keyringUser, tok); err != nil {
				log.Printf("keyring migration warning: %v; keeping legacy token file", err)
				if legacyFile {
					_ = restrictTokenFile(tokenPath)
				}
				return tok, nil
			}
			_ = os.Remove(tokenPath)
			if legacyFile {
				if err := os.WriteFile(tokenPath, []byte(tok), 0o600); err != nil {
					log.Printf("legacy token file warning: %v", err)
				} else if runtime.GOOS == "windows" {
					if err := restrictTokenFile(tokenPath); err != nil {
						log.Printf("token file ACL warning: %v", err)
					}
				}
			}
			return tok, nil
		}
	}
	tok, err := randomDaemonToken()
	if err != nil {
		return "", err
	}
	if err := keyring.Set(keyringService, keyringUser, tok); err != nil {
		return "", fmt.Errorf("store daemon token in OS keyring: %w", err)
	}
	if legacyFile {
		if err := os.WriteFile(tokenPath, []byte(tok), 0o600); err != nil {
			return "", err
		}
		if runtime.GOOS == "windows" {
			if err := restrictTokenFile(tokenPath); err != nil {
				log.Printf("token file ACL warning: %v", err)
			}
		}
	}
	return tok, nil
}

func randomDaemonToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func trimSpaceBytes(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && (b[start] == ' ' || b[start] == '\n' || b[start] == '\r' || b[start] == '\t') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\n' || b[end-1] == '\r' || b[end-1] == '\t') {
		end--
	}
	return b[start:end]
}

// tokenHint avoids printing the full secret.
func tokenHint(flagToken, dataDir string) string {
	if os.Getenv("AGENTHUB_TOKEN") != "" {
		return "from $AGENTHUB_TOKEN"
	}
	if flagToken != "" {
		return "from -token"
	}
	return "stored in the OS keyring (AgentHub / api-token)"
}

// runnerSink adapts the bridge to the runner's FrameSink interface.
type runnerSink struct{ bridge *server.Bridge }

func (s runnerSink) Dispatch(agentKind, method string, params json.RawMessage) error {
	_, err := s.bridge.DispatchFrame(server.InboundFrame{AgentKind: agentKind, Method: method, Params: params})
	return err
}
