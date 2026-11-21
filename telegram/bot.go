// Package telegram wires the checker's proxy snapshot into a Telegram bot: it
// sends alerts whenever a proxy's online/offline state flips, manages alert lifecycles
// (live-editing and auto-cleanup), tracks outage statistics, enforces quiet hours with
// morning and daytime digests, and provides an interactive inline menu.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/mymmrac/telego"
	telegoapi "github.com/mymmrac/telego/telegoapi"
	tu "github.com/mymmrac/telego/telegoutil"

	"xray-checker/checker"
	"xray-checker/logger"
	"xray-checker/metrics"
)

// maxMessageLen keeps outgoing messages under Telegram's ~4096 character limit.
const maxMessageLen = 4000

// pendingInputTTL is how long an armed text input stays valid (wave L-1):
// expiry is lazy — checked on read, the stale entry is cleared and the input
// reads as absent (the next plain text goes down the normal message path).
const pendingInputTTL = 5 * time.Minute

// Pending input kinds (wave L-1 unified waiting-state FSM). The payload is
// the flow context: the target node name for pendingKindNodeSub/
// pendingKindNodeRename, empty for the free-text flows.
const (
	pendingKindNodeAdd       = "nodeadd"
	pendingKindNodeSub       = "nodesub"
	pendingKindNodeRename    = "noderename"
	pendingKindCheburHost    = "cheburhost"
	pendingKindCheckHostHost = "checkhosthost"
	pendingKindSubURL        = "suburl"
)

// pendingInput is one armed per-chat text input (wave L-1): the FSM replaced
// the former five per-flow waiting maps with a single map.
type pendingInput struct {
	kind      string
	payload   string
	expiresAt time.Time
}

// DiagnosticsSource provides diagnostic testing across target endpoints.
type DiagnosticsSource interface {
	RunDiagnostics(targets []string) []checker.ProxyDiagReport
	GetTargetManager() *checker.TargetManager
	GetUniqueHosts() []string
	GetCurrentIP() (string, error)
}

// Bot sends proxy-status notifications to Telegram and answers interactive commands
// and inline button queries from a fixed set of allowed chats.
type Bot struct {
	api            *telego.Bot
	ctx            context.Context
	cancel         context.CancelFunc
	targets        []ChatTarget
	allowedChatIDs map[int64]bool
	adminUserIDs   map[int64]bool
	source         metrics.MetricsSource
	subs           SubscriptionManager
	nodeMgr        NodeManager

	nodeHealthMu   sync.Mutex
	lastNodeHealth map[string]nodeHealthState

	notifyOnRecovery bool
	commandsEnabled  bool

	configMgr       *ConfigManager
	statsStore      *StatsStore
	tracker         *AlertTracker
	eventBuffer     *EventBuffer
	diagSource      DiagnosticsSource
	intervalHandler func(seconds int)
	richMode        bool
	asnLookup       func(ip string) string
	masterASN       string

	mu            sync.Mutex
	lastSeen      map[string]bool // stable_id -> last known online status
	lastFlapAlert map[string]time.Time
	seeded        bool // true once the first snapshot has been recorded
	wasQuiet      bool
	lastDayDigest time.Time
	stopChan      chan struct{}

	diagMu       sync.Mutex
	cachedDiag   []checker.ProxyDiagReport
	cachedDiagAt time.Time

	checkHostMu        sync.Mutex
	checkHostRunning   bool
	lastCheckHostAudit time.Time
	checkHostClient    *checker.CheckHostClient
	cheburClient       *checker.CheburcheckClient
	checkHostNodes     []string

	lastMenuMu  sync.Mutex
	lastMenuMsg map[string]int

	msgSeqMu sync.Mutex
	msgSeq   map[string]int64

	freshMu      sync.RWMutex
	subFreshness map[string]SubFreshness

	waitingNodeAddMu sync.Mutex
	// pendingInputs is the unified waiting-state FSM (wave L-1): at most one
	// armed text input per chat, replacing the former five per-flow maps
	// (waitingNodeAdd/waitingNodeSub/waitingNodeRename/waitingCheburHost/
	// waitingCheckHostHost/waitingSubURL). Single-shot (consumed on read),
	// lazily TTL-expired, disarmed by any screen-changing callback via the
	// single hook in handleCallbackQuery.
	pendingInputs map[int64]pendingInput

	// cheburPageMu guards cheburPage: the last visited Cheburcheck host-list
	// page per chat (wave K-B3) — recorded by the submenu-open and pager
	// routes, read by the probe result markup («📡 К списку хостов» returns
	// to the browsed page). In-memory best effort; defaults to 1.
	cheburPageMu sync.Mutex
	cheburPage   map[int64]int

	version            string
	releaseCheckMu     sync.Mutex
	releaseCheckRunner bool
	lastReleaseCheck   time.Time

	nowFunc func() time.Time

	// rateLimitMaxWait caps a single 429 retry sleep; test seam, zero means
	// the production maxRateLimitWait.
	rateLimitMaxWait time.Duration
}

// New creates a Bot and verifies the token against the Telegram API.
func New(token string, targets []ChatTarget, source metrics.MetricsSource, notifyOnRecovery, commandsEnabled bool, subs SubscriptionManager) (*Bot, error) {
	httpClient := &http.Client{
		Timeout:   75 * time.Second,
		Transport: http.DefaultTransport,
	}
	api, err := telego.NewBot(token, telego.WithDiscardLogger(), telego.WithHTTPClient(httpClient))
	if err != nil {
		return nil, fmt.Errorf("telegram: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	user, err := api.GetMe(ctx)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("telegram: getMe failed: %w", err)
	}

	allowed := make(map[int64]bool, len(targets))
	for _, t := range targets {
		allowed[t.ChatID] = true
	}

	logger.Info("Telegram bot authorized as @%s", user.Username)

	return &Bot{
		api:              api,
		ctx:              ctx,
		cancel:           cancel,
		targets:          targets,
		allowedChatIDs:   allowed,
		adminUserIDs:     make(map[int64]bool),
		source:           source,
		subs:             subs,
		notifyOnRecovery: notifyOnRecovery,
		commandsEnabled:  commandsEnabled,
		tracker:          NewAlertTracker(),
		eventBuffer:      NewEventBuffer(),
		lastSeen:         make(map[string]bool),
		lastFlapAlert:    make(map[string]time.Time),
		lastNodeHealth:   make(map[string]nodeHealthState),
		lastMenuMsg:      make(map[string]int),
		msgSeq:           make(map[string]int64),
		subFreshness:     make(map[string]SubFreshness),
		pendingInputs:    make(map[int64]pendingInput),
		cheburPage:       make(map[int64]int),
		stopChan:         make(chan struct{}),
	}, nil
}

// SetConfigManager attaches persistent configuration management.
func (b *Bot) SetConfigManager(cm *ConfigManager) {
	b.configMgr = cm
	// Wave K-B3: mirror the persisted custom-emoji setting into the package
	// icon layer as soon as the config source exists.
	b.syncIconLayer()
}

// SetStatsStore attaches outage statistics tracking.
func (b *Bot) SetStatsStore(ss *StatsStore) {
	b.statsStore = ss
}

// SetSubFreshness records metadata for a subscription URL.
func (b *Bot) SetSubFreshness(url string, count, prevCount, added, removed int, t time.Time) {
	b.freshMu.Lock()
	defer b.freshMu.Unlock()
	if b.subFreshness == nil {
		b.subFreshness = make(map[string]SubFreshness)
	}
	b.subFreshness[url] = SubFreshness{
		LastUpdate: t,
		Count:      count,
		PrevCount:  prevCount,
		Added:      added,
		Removed:    removed,
	}
}

// GetSubFreshness retrieves freshness info for a subscription URL.
func (b *Bot) GetSubFreshness(url string) (SubFreshness, bool) {
	b.freshMu.RLock()
	defer b.freshMu.RUnlock()
	if b.subFreshness == nil {
		return SubFreshness{}, false
	}
	sf, ok := b.subFreshness[url]
	return sf, ok
}

// SetDiagnosticsSource attaches multi-target diagnostic capability.
func (b *Bot) SetDiagnosticsSource(ds DiagnosticsSource) {
	b.diagSource = ds
}

// SetIntervalHandler attaches a dynamic check interval rescheduling callback.
func (b *Bot) SetIntervalHandler(h func(seconds int)) {
	b.intervalHandler = h
}

// SetAdminUserIDs configures user IDs authorised to execute mutating commands.
// If ids is empty, all members of allowed chats are authorised (backward-compatible).
func (b *Bot) SetAdminUserIDs(ids []int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.adminUserIDs = make(map[int64]bool, len(ids))
	for _, id := range ids {
		b.adminUserIDs[id] = true
	}
}

// isAuthorizedMutating checks if the given user is authorised for mutating operations.
func (b *Bot) isAuthorizedMutating(userID int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.adminUserIDs) == 0 {
		return true
	}
	return b.adminUserIDs[userID]
}

// armPending arms the per-chat text input for the given flow kind (wave L-1
// FSM): re-arming overwrites any previous input for the chat. The entry
// expires lazily after pendingInputTTL.
func (b *Bot) armPending(chatID int64, kind, payload string) {
	b.waitingNodeAddMu.Lock()
	defer b.waitingNodeAddMu.Unlock()
	if b.pendingInputs == nil {
		b.pendingInputs = make(map[int64]pendingInput)
	}
	b.pendingInputs[chatID] = pendingInput{
		kind:      kind,
		payload:   payload,
		expiresAt: b.now().Add(pendingInputTTL),
	}
}

// takePending consumes the chat's armed text input (single-shot, wave L-1).
// An expired entry is treated as absent and cleared on read; a nil map (bare
// Bot literals in tests) reads as nothing armed.
func (b *Bot) takePending(chatID int64) (kind, payload string, ok bool) {
	b.waitingNodeAddMu.Lock()
	defer b.waitingNodeAddMu.Unlock()
	p, has := b.pendingInputs[chatID]
	if !has {
		return "", "", false
	}
	delete(b.pendingInputs, chatID)
	if b.now().After(p.expiresAt) {
		return "", "", false
	}
	return p.kind, p.payload, true
}

// clearPending disarms the chat's pending text input, if any (wave L-1).
func (b *Bot) clearPending(chatID int64) {
	b.waitingNodeAddMu.Lock()
	delete(b.pendingInputs, chatID)
	b.waitingNodeAddMu.Unlock()
}

// hasPending reports whether a live (non-expired) text input is armed for the
// chat; an expired entry is cleared on read (wave L-1).
func (b *Bot) hasPending(chatID int64) bool {
	b.waitingNodeAddMu.Lock()
	defer b.waitingNodeAddMu.Unlock()
	p, has := b.pendingInputs[chatID]
	if !has {
		return false
	}
	if b.now().After(p.expiresAt) {
		delete(b.pendingInputs, chatID)
		return false
	}
	return true
}

// SetAlertTracker attaches a custom or persistent alert tracker.
func (b *Bot) SetAlertTracker(tracker *AlertTracker) {
	if tracker != nil {
		b.tracker = tracker
	}
}

// SetCheburcheckClient injects the process-wide Cheburcheck client so the
// bot's manual probe commands share the same rate-limited instance as the
// diagnostics enrichment (Guardian P2-1: one long-lived client per process).
func (b *Bot) SetCheburcheckClient(c *checker.CheburcheckClient) {
	b.cheburClient = c
}

// SetVersion sets the current running application version.
func (b *Bot) SetVersion(v string) {
	b.version = v
}

// Version returns the current running application version.
func (b *Bot) Version() string {
	return b.version
}

// CheckAndNotifyRelease checks GitHub for a newer release and notifies all chats if appropriate.
func (b *Bot) CheckAndNotifyRelease(force bool) (*ReleaseInfo, bool, error) {
	b.releaseCheckMu.Lock()
	if b.releaseCheckRunner {
		b.releaseCheckMu.Unlock()
		return nil, false, fmt.Errorf("release check already in progress")
	}
	b.releaseCheckRunner = true
	b.releaseCheckMu.Unlock()

	defer func() {
		b.releaseCheckMu.Lock()
		b.releaseCheckRunner = false
		b.releaseCheckMu.Unlock()
	}()

	rel, err := FetchLatestRelease()
	if err != nil {
		return nil, false, err
	}

	cfg := b.GetConfig()
	if !force && !cfg.ReleaseAlertsEnabled {
		return rel, false, nil
	}

	isNewer := isNewerVersion(b.version, rel.TagName)
	shouldAlert := shouldAlertNewRelease(b.version, rel.TagName, cfg.LastNotifiedReleaseTag)

	if shouldAlert {
		text := formatReleaseNotification(b.version, rel)
		markup := tu.InlineKeyboard(
			tu.InlineKeyboardRow(
				btnURL("🔗 Открыть релиз на GitHub", rel.HTMLURL),
			),
		)

		quiet := IsQuietTime(b.now(), cfg)
		for _, t := range b.targets {
			params := tu.Message(tu.ID(t.ChatID), text).
				WithParseMode(telego.ModeHTML).
				WithReplyMarkup(markup)
			if t.ThreadID > 0 {
				params = params.WithMessageThreadID(t.ThreadID)
			}
			if quiet {
				params = params.WithDisableNotification()
			}
			if err := b.callWithRateLimitRetry(t.ChatID, "send release notification", func() error {
				_, sendErr := b.api.SendMessage(b.ctx, params)
				return sendErr
			}); err != nil {
				logger.Error("Telegram: failed to send release notification to %s: %v", t.targetKey(), err)
			}
		}

		_ = b.updateConfig(func(c *BotConfig) {
			c.LastNotifiedReleaseTag = rel.TagName
		})
		logger.Info("Telegram: new release notification sent for %s", rel.TagName)
	}

	return rel, isNewer, nil
}

func (b *Bot) updateConfig(fn func(*BotConfig)) error {
	if b.configMgr == nil {
		return nil
	}
	if err := b.configMgr.Update(fn); err != nil {
		logger.Error("Telegram: failed to save bot config: %v", err)
		return err
	}
	// Wave K-B3: every persisted reconfig may flip CustomEmoji — re-sync the
	// package icon layer (markup builders read the layer, not the bot).
	b.syncIconLayer()
	return nil
}

// customEmojiEnabled reports whether the animated custom-emoji icon layer
// (Bot API 9.4 «✨ Иконки (анимация)») is on — the persisted BotConfig value.
func (b *Bot) customEmojiEnabled() bool {
	return b.GetConfig().CustomEmoji
}

// syncIconLayer mirrors the persisted CustomEmoji setting into the
// package-level atomic flag (B1's icons.go wiring) consumed by the markup
// builders that have no *Bot receiver. Safe to call from any goroutine.
func (b *Bot) syncIconLayer() {
	SetCustomEmojiEnabled(b.customEmojiEnabled())
}

// noteCheburPage records the Cheburcheck host-list page a chat browsed to
// (wave K-B3): called by the submenu-open (page 1) and pager routes so the
// probe result can return to the browsed page.
func (b *Bot) noteCheburPage(chatID int64, page int) {
	if page < 1 {
		page = 1
	}
	b.cheburPageMu.Lock()
	if b.cheburPage == nil {
		b.cheburPage = make(map[int64]int)
	}
	b.cheburPage[chatID] = page
	b.cheburPageMu.Unlock()
}

// lastCheburPage returns the last browsed Cheburcheck list page for a chat
// (default 1 when nothing was recorded).
func (b *Bot) lastCheburPage(chatID int64) int {
	b.cheburPageMu.Lock()
	defer b.cheburPageMu.Unlock()
	if b.cheburPage == nil {
		return 1
	}
	if p := b.cheburPage[chatID]; p > 0 {
		return p
	}
	return 1
}

// SetRichMode sets default reporting format.
func (b *Bot) SetRichMode(enabled bool) {
	b.richMode = enabled
	_ = b.updateConfig(func(cfg *BotConfig) {
		cfg.RichMode = enabled
	})
}

// SetASNLookup sets the function to resolve host IP addresses to autonomous system names.
func (b *Bot) SetASNLookup(lookup func(ip string) string) {
	b.mu.Lock()
	b.asnLookup = lookup
	b.masterASN = ""
	b.mu.Unlock()
}

// getMasterASN retrieves and caches the master host's autonomous system name.
func (b *Bot) getMasterASN() string {
	b.mu.Lock()
	if b.masterASN != "" {
		res := b.masterASN
		b.mu.Unlock()
		return res
	}
	lookup := b.asnLookup
	ds := b.diagSource
	b.mu.Unlock()

	if lookup == nil || ds == nil {
		return ""
	}
	ip, err := ds.GetCurrentIP()
	if err != nil || ip == "" {
		return ""
	}
	asn := lookup(ip)

	b.mu.Lock()
	b.masterASN = asn
	b.mu.Unlock()
	return asn
}

func (b *Bot) isRichMode() bool {
	if b.configMgr != nil {
		return b.configMgr.Get().RichMode
	}
	return b.richMode
}

func (b *Bot) getIntervalSec() int {
	cfg := b.GetConfig()
	if cfg.CheckIntervalSec > 0 {
		return cfg.CheckIntervalSec
	}
	return 300
}

func (b *Bot) updateCheckInterval(sec int) {
	if sec < 10 {
		sec = 10
	}
	_ = b.updateConfig(func(c *BotConfig) {
		c.CheckIntervalSec = sec
	})
	if b.intervalHandler != nil {
		b.intervalHandler(sec)
	}
}

// GetConfig returns the active configuration or sensible defaults.
func (b *Bot) GetConfig() BotConfig {
	if b.configMgr != nil {
		return b.configMgr.Get()
	}
	return DefaultBotConfig()
}

func DefaultBotConfig() BotConfig {
	return BotConfig{
		QuietHoursEnabled:      false,
		QuietHoursStart:        "23:00",
		QuietHoursEnd:          "08:00",
		DayDigestEnabled:       false,
		DayDigestIntervalHours: 6,
		AlertMode:              AlertModeClean,
		NodeSyncEnabled:        true,
		NodeAlertsEnabled:      true,
		NodeProxyAlertsChat:    true,
		NodeStaleTimeoutSec:    90,
	}
}

// StartCommands begins long-polling for updates and answering commands in a background goroutine.
func (b *Bot) StartCommands() {
	if !b.commandsEnabled {
		return
	}

	b.setupBotMenuButton()
	b.startScheduler()

	updates, err := b.api.UpdatesViaLongPolling(b.ctx, &telego.GetUpdatesParams{
		Timeout: 50,
	})
	if err != nil {
		logger.Error("Telegram: failed to start long polling: %v", err)
		return
	}

	go func() {
		for update := range updates {
			b.handleUpdateSafely(update)
		}
	}()
}

// handleUpdateSafely dispatches a single update to its handler, converting any
// handler panic into a log record so that one malformed update or handler bug
// cannot kill the whole polling loop (and with it the process).
func (b *Bot) handleUpdateSafely(update telego.Update) {
	b.runUpdateSafely(func() { b.dispatchUpdate(update) })
}

// dispatchUpdate routes one update to its concrete handler.
func (b *Bot) dispatchUpdate(update telego.Update) {
	if update.Message != nil {
		// Wave L-1: all armed text inputs (including the «➕ Добавить
		// подписку» flow) are consumed uniformly inside handleMessage via the
		// pendingInput FSM — no per-flow pre-dispatch here anymore.
		b.handleMessage(update.Message)
	} else if update.CallbackQuery != nil {
		b.handleCallbackQuery(update.CallbackQuery)
	} else if update.InlineQuery != nil {
		// Wave O-B6: inline mode — one stateless web-check article per
		// host-shaped query. Inline results are rendered by the CLIENT in
		// any chat, so the chat allowlist (bot-sent messages) does not apply.
		b.handleInlineQuery(update.InlineQuery)
	}
}

// runUpdateSafely runs fn converting any panic into a log record.
func (b *Bot) runUpdateSafely(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("Telegram: panic handling update: %v\n%s", r, debug.Stack())
		}
	}()
	fn()
}

// Stop halts long-polling and scheduled routines and flushes stats to disk.
func (b *Bot) Stop() {
	select {
	case <-b.stopChan:
	default:
		close(b.stopChan)
	}
	if b.cancel != nil {
		b.cancel()
	}
	// The periodic save runs every 5 minutes; without this flush everything
	// since the last tick is lost on shutdown.
	if b.statsStore != nil {
		if err := b.statsStore.Save(); err != nil {
			logger.Error("Telegram: failed to save stats on shutdown: %v", err)
		}
	}
}

// setupBotMenuButton registers the full command list (wave K-B3: mirrors the
// /help groups — base diagnostics/settings group always, the subscriptions
// group only when the subscription manager is attached, the nodes group only
// when the node manager is attached) and switches on the commands menu button.
// All RU descriptions stay within the Bot API 64-char limit.
func (b *Bot) setupBotMenuButton() {
	commands := []telego.BotCommand{
		// Base group: navigation, status, diagnostics, stats, settings.
		{Command: "menu", Description: "Главное меню и сводка"},
		{Command: "status", Description: "Статус прокси-хостов"},
		{Command: "diag", Description: "Подробная диагностика прокси"},
		{Command: "stats", Description: "Статистика аптайма и инцидентов"},
		{Command: "settings", Description: "Настройки бота"},
		{Command: "checkhost", Description: "Глобальная проверка хоста (Check-Host)"},
		{Command: "checkhost_bg", Description: "Фоновая проверка Check-Host: вкл/выкл"},
		{Command: "cheburcheck", Description: "Пробинг блокировок РФ (Cheburcheck)"},
		{Command: "interval", Description: "Интервал проверок прокси-хостов"},
		{Command: "quiet", Description: "Тихий режим и паузы алертов"},
		{Command: "tz", Description: "Часовой пояс бота"},
		{Command: "targets", Description: "Целевые серверы проверки"},
		{Command: "togglenode", Description: "Вкл/выкл проверку хоста"},
		{Command: "digest", Description: "Сводка статуса сейчас"},
		{Command: "id", Description: "ID чата и топика для настроек"},
	}
	if b.subs != nil {
		commands = append(commands,
			telego.BotCommand{Command: "subs", Description: "Список подписок"},
			telego.BotCommand{Command: "addsub", Description: "Добавить подписку <URL>"},
			telego.BotCommand{Command: "delsub", Description: "Удалить добавленную подписку"},
		)
	}
	if b.nodeMgr != nil {
		commands = append(commands,
			telego.BotCommand{Command: "nodes", Description: "Ноды: статус, ASN, сводка"},
			telego.BotCommand{Command: "nodeadd", Description: "Подключить новую ноду"},
			telego.BotCommand{Command: "nodedel", Description: "Удалить ноду с мастера"},
			telego.BotCommand{Command: "nodesubs", Description: "Подписки ноды"},
			telego.BotCommand{Command: "nodeaddsub", Description: "Назначить подписку ноде"},
			telego.BotCommand{Command: "nodedelsub", Description: "Снять подписку с ноды"},
			telego.BotCommand{Command: "nodeset", Description: "Настройки проверок ноды"},
			telego.BotCommand{Command: "nodereset", Description: "Сбросить настройки ноды"},
			telego.BotCommand{Command: "noderename", Description: "Переименовать ноду"},
		)
	}
	commands = append(commands,
		telego.BotCommand{Command: "checkupdate", Description: "Проверить новую версию"},
		telego.BotCommand{Command: "help", Description: "Справка по командам"},
	)
	_ = b.api.SetMyCommands(b.ctx, &telego.SetMyCommandsParams{
		Commands: commands,
	})
	_ = b.api.SetChatMenuButton(b.ctx, &telego.SetChatMenuButtonParams{
		MenuButton: &telego.MenuButtonCommands{
			Type: telego.ButtonTypeCommands,
		},
	})
}

func (b *Bot) startScheduler() {
	b.wasQuiet = IsQuietTime(time.Now(), b.GetConfig())
	b.lastDayDigest = time.Now()

	ticker := time.NewTicker(1 * time.Minute)
	go func() {
		for {
			select {
			case <-b.stopChan:
				ticker.Stop()
				return
			case now := <-ticker.C:
				b.checkSchedules(now)
			}
		}
	}()
}

func (b *Bot) checkSchedules(now time.Time) {
	cfg := b.GetConfig()
	isQuiet := IsQuietTime(now, cfg)

	// Morning transition: quiet ended -> send morning digest
	if b.wasQuiet && !isQuiet {
		endHour, endMin, err := parseTimeOfDay(cfg.QuietHoursEnd)
		if err != nil {
			endHour, endMin = 8, 0
		}
		localNow := now.In(b.loc())
		nowMinutes := localNow.Hour()*60 + localNow.Minute()
		endMinutes := endHour*60 + endMin
		diff := nowMinutes - endMinutes
		if diff < 0 {
			diff = -diff
		}
		if diff <= 60 {
			b.sendMorningDigest(now)
		}
	}
	b.wasQuiet = isQuiet

	// Daytime digest
	if cfg.DayDigestEnabled && !isQuiet {
		interval := time.Duration(cfg.DayDigestIntervalHours) * time.Hour
		if interval <= 0 {
			interval = 6 * time.Hour
		}
		if now.Sub(b.lastDayDigest) >= interval {
			b.sendDaytimeDigest(now)
			b.lastDayDigest = now
		}
	}

	// Periodic Check-Host background audit
	if cfg.CheckHostBgEnabled {
		interval := time.Duration(cfg.CheckHostIntervalHours) * time.Hour
		if interval <= 0 {
			interval = 1 * time.Hour
		}
		if b.lastCheckHostAudit.IsZero() {
			// Schedule first audit 2 minutes after startup
			b.lastCheckHostAudit = now.Add(-interval + 2*time.Minute)
		} else if now.Sub(b.lastCheckHostAudit) >= interval {
			b.lastCheckHostAudit = now
			go b.RunCheckHostAudit()
		}
	}

	// Periodic release update check
	if cfg.ReleaseAlertsEnabled {
		interval := time.Duration(cfg.ReleaseCheckIntervalHours) * time.Hour
		if interval <= 0 {
			interval = 6 * time.Hour
		}
		if b.lastReleaseCheck.IsZero() {
			// Schedule first release check 1 minute after startup
			b.lastReleaseCheck = now.Add(-interval + 1*time.Minute)
		} else if now.Sub(b.lastReleaseCheck) >= interval {
			b.lastReleaseCheck = now
			go func() {
				_, _, err := b.CheckAndNotifyRelease(false)
				if err != nil {
					logger.Warn("Telegram: periodic release check failed: %v", err)
				}
			}()
		}
	}

	// Periodically persist stats to disk
	if b.statsStore != nil && now.Minute()%5 == 0 {
		if err := b.statsStore.Save(); err != nil {
			logger.Warn("Telegram: periodic stats save failed: %v", err)
		}
	}
}

func (b *Bot) loc() *time.Location {
	return b.GetConfig().Location()
}

func (b *Bot) now() time.Time {
	if b.nowFunc != nil {
		return b.nowFunc().In(b.loc())
	}
	return time.Now().In(b.loc())
}

// Rate-limit retry policy for outgoing sends/edits: without it a Telegram 429
// silently loses the alert, digest or menu update for that cycle.
const (
	// maxRateLimitRetries is how many times a 429-throttled call is retried.
	maxRateLimitRetries = 2
	// maxRateLimitWait caps a single retry sleep no matter what retry_after says.
	maxRateLimitWait = 10 * time.Second
	// defaultRateLimitWait is used when the 429 carries no usable retry_after.
	defaultRateLimitWait = 3 * time.Second
)

// rateLimitWait reports whether err is a Telegram flood-control (429) error
// and how long to wait before retrying: min(retry_after, maxRateLimitWait),
// falling back to defaultRateLimitWait when retry_after is missing or
// non-positive. Any other error is not retryable.
func rateLimitWait(err error) (time.Duration, bool) {
	var apiErr *telegoapi.Error
	if !errors.As(err, &apiErr) || apiErr.ErrorCode != http.StatusTooManyRequests {
		return 0, false
	}
	if apiErr.Parameters == nil || apiErr.Parameters.RetryAfter <= 0 {
		return defaultRateLimitWait, true
	}
	wait := time.Duration(apiErr.Parameters.RetryAfter) * time.Second
	if wait > maxRateLimitWait {
		wait = maxRateLimitWait
	}
	return wait, true
}

// callWithRateLimitRetry runs call, retrying the SAME request up to
// maxRateLimitRetries times when Telegram answers 429; other errors are
// returned unchanged. It sleeps between attempts, so callers must not hold
// b.mu (or any lock guarding message state) across it — no current send/edit
// path does (alerts.go releases b.mu before network calls, ProcessNodesHealth
// releases nodeHealthMu, sendOrUpdateMenu releases lastMenuMu).
func (b *Bot) callWithRateLimitRetry(chatID int64, what string, call func() error) error {
	var err error
	for attempt := 0; ; attempt++ {
		err = call()
		if err == nil {
			return nil
		}
		wait, retryable := rateLimitWait(err)
		if !retryable || attempt >= maxRateLimitRetries {
			return err
		}
		if b.rateLimitMaxWait > 0 && wait > b.rateLimitMaxWait {
			wait = b.rateLimitMaxWait
		}
		logger.Warn("Telegram: %s to chat %d hit rate limit, retrying in %s (attempt %d/%d)", what, chatID, wait, attempt+1, maxRateLimitRetries)
		if b.ctx == nil {
			time.Sleep(wait)
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-b.ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return err
		case <-timer.C:
		}
	}
}

func (b *Bot) broadcast(text string) {
	for _, t := range b.targets {
		b.send(t, text)
	}
}

func (b *Bot) send(t ChatTarget, text string) {
	if b.api == nil {
		return
	}
	for _, chunk := range splitMessage(text, maxMessageLen) {
		params := tu.Message(tu.ID(t.ChatID), chunk).WithParseMode(telego.ModeHTML)
		if t.ThreadID > 0 {
			params = params.WithMessageThreadID(t.ThreadID)
		}
		if err := b.callWithRateLimitRetry(t.ChatID, "send message", func() error {
			_, sendErr := b.api.SendMessage(b.ctx, params)
			return sendErr
		}); err != nil {
			logger.Error("Telegram: failed to send message to %s: %v", t.targetKey(), err)
		}
	}
}

func (b *Bot) sendAndReturn(t ChatTarget, text string) (*telego.Message, error) {
	if b.api == nil {
		return &telego.Message{MessageID: 0}, nil
	}
	params := tu.Message(tu.ID(t.ChatID), text).WithParseMode(telego.ModeHTML)
	if t.ThreadID > 0 {
		params = params.WithMessageThreadID(t.ThreadID)
	}
	var sent *telego.Message
	if err := b.callWithRateLimitRetry(t.ChatID, "send message", func() error {
		var sendErr error
		sent, sendErr = b.api.SendMessage(b.ctx, params)
		return sendErr
	}); err != nil {
		logger.Error("Telegram: failed to send message to %s: %v", t.targetKey(), err)
		return nil, err
	}
	return sent, nil
}

func (b *Bot) sendWithMarkup(t ChatTarget, text string, markup *telego.InlineKeyboardMarkup) (*telego.Message, error) {
	if b.api == nil {
		return &telego.Message{MessageID: 0}, nil
	}
	chunks := splitMessage(text, maxMessageLen)
	if len(chunks) == 0 {
		return &telego.Message{MessageID: 0}, nil
	}
	if len(chunks) == 1 {
		params := tu.Message(tu.ID(t.ChatID), chunks[0]).WithParseMode(telego.ModeHTML).WithReplyMarkup(markup)
		if t.ThreadID > 0 {
			params = params.WithMessageThreadID(t.ThreadID)
		}
		var sent *telego.Message
		if err := b.callWithRateLimitRetry(t.ChatID, "send message", func() error {
			var sendErr error
			sent, sendErr = b.api.SendMessage(b.ctx, params)
			return sendErr
		}); err != nil {
			logger.Error("Telegram: failed to send message to %s: %v", t.targetKey(), err)
			return nil, err
		}
		return sent, nil
	}

	for i := 0; i < len(chunks)-1; i++ {
		params := tu.Message(tu.ID(t.ChatID), chunks[i]).WithParseMode(telego.ModeHTML)
		if t.ThreadID > 0 {
			params = params.WithMessageThreadID(t.ThreadID)
		}
		if err := b.callWithRateLimitRetry(t.ChatID, "send chunk", func() error {
			_, sendErr := b.api.SendMessage(b.ctx, params)
			return sendErr
		}); err != nil {
			logger.Error("Telegram: failed to send chunk to %s: %v", t.targetKey(), err)
		}
	}

	params := tu.Message(tu.ID(t.ChatID), chunks[len(chunks)-1]).WithParseMode(telego.ModeHTML).WithReplyMarkup(markup)
	if t.ThreadID > 0 {
		params = params.WithMessageThreadID(t.ThreadID)
	}
	var sent *telego.Message
	if err := b.callWithRateLimitRetry(t.ChatID, "send final chunk with markup", func() error {
		var sendErr error
		sent, sendErr = b.api.SendMessage(b.ctx, params)
		return sendErr
	}); err != nil {
		logger.Error("Telegram: failed to send final chunk with markup to %s: %v", t.targetKey(), err)
		return nil, err
	}
	return sent, nil
}

func (b *Bot) nextMsgSeq(chatID int64, msgID int) int64 {
	b.msgSeqMu.Lock()
	defer b.msgSeqMu.Unlock()
	if b.msgSeq == nil {
		b.msgSeq = make(map[string]int64)
	} else if len(b.msgSeq) > 1000 {
		b.msgSeq = make(map[string]int64)
	}
	key := fmt.Sprintf("%d:%d", chatID, msgID)
	b.msgSeq[key]++
	return b.msgSeq[key]
}

func (b *Bot) isMsgSeqValid(chatID int64, msgID int, seq int64) bool {
	b.msgSeqMu.Lock()
	defer b.msgSeqMu.Unlock()
	if b.msgSeq == nil {
		return true
	}
	key := fmt.Sprintf("%d:%d", chatID, msgID)
	return b.msgSeq[key] == seq
}

func (b *Bot) invalidateMsgSeq(chatID int64, msgID int) {
	b.msgSeqMu.Lock()
	defer b.msgSeqMu.Unlock()
	if b.msgSeq != nil {
		key := fmt.Sprintf("%d:%d", chatID, msgID)
		b.msgSeq[key]++
	}
}

func (b *Bot) sendOrUpdateMenu(t ChatTarget, text string, markup *telego.InlineKeyboardMarkup) {
	key := t.targetKey()

	b.lastMenuMu.Lock()
	if b.lastMenuMsg == nil {
		b.lastMenuMsg = make(map[string]int)
	}
	oldMsgID, hasOld := b.lastMenuMsg[key]
	b.lastMenuMu.Unlock()

	// Send first: if sending fails, the previous menu message stays visible
	// and its cached id remains valid, so the user never loses the menu.
	sent, err := b.sendWithMarkup(t, text, markup)
	if err != nil {
		logger.Error("Telegram: failed to send menu to %s, keeping previous menu: %v", t.targetKey(), err)
		return
	}
	if sent == nil || sent.GetMessageID() <= 0 {
		return
	}

	if hasOld && oldMsgID > 0 && b.api != nil {
		_ = b.api.DeleteMessage(b.ctx, &telego.DeleteMessageParams{
			ChatID:    tu.ID(t.ChatID),
			MessageID: oldMsgID,
		})
	}

	b.lastMenuMu.Lock()
	b.lastMenuMsg[key] = sent.GetMessageID()
	b.lastMenuMu.Unlock()
}

func (b *Bot) edit(chatID int64, messageID int, text string) {
	b.editWithMarkup(chatID, messageID, text, nil)
}

func (b *Bot) editWithMarkup(chatID int64, messageID int, text string, markup *telego.InlineKeyboardMarkup) {
	if b.api == nil {
		return
	}
	params := &telego.EditMessageTextParams{
		ChatID:      tu.ID(chatID),
		MessageID:   messageID,
		Text:        text,
		ParseMode:   telego.ModeHTML,
		ReplyMarkup: markup,
	}
	if err := b.callWithRateLimitRetry(chatID, "edit message", func() error {
		_, editErr := b.api.EditMessageText(b.ctx, params)
		return editErr
	}); err != nil {
		if strings.Contains(err.Error(), "message is not modified") {
			return
		}
		if strings.Contains(err.Error(), "MESSAGE_TOO_LONG") {
			fallbackParams := &telego.EditMessageTextParams{
				ChatID:      tu.ID(chatID),
				MessageID:   messageID,
				Text:        "📄 <b>Текст превышает лимит одного сообщения.</b>\nПолное содержимое отправлено отдельным сообщением ниже ⬇️",
				ParseMode:   telego.ModeHTML,
				ReplyMarkup: markup,
			}
			_ = b.callWithRateLimitRetry(chatID, "edit message", func() error {
				_, editErr := b.api.EditMessageText(b.ctx, fallbackParams)
				return editErr
			})
			b.send(b.targetForChat(chatID), text)
			return
		}
		logger.Error("Telegram: failed to edit message %d in chat %d: %v", messageID, chatID, err)
	}
}

// targetForChat returns the configured send target for a chat, preferring an
// entry bound to a forum topic so follow-up sends stay inside the same topic.
// Falls back to a whole-chat target when the chat is not configured.
func (b *Bot) targetForChat(chatID int64) ChatTarget {
	for _, t := range b.targets {
		if t.ChatID == chatID && t.ThreadID > 0 {
			return t
		}
	}
	for _, t := range b.targets {
		if t.ChatID == chatID {
			return t
		}
	}
	return ChatTarget{ChatID: chatID}
}

func (b *Bot) editWithRichMarkup(chatID int64, messageID int, rich *telego.InputRichMessage, markup *telego.InlineKeyboardMarkup) error {
	params := &telego.EditMessageTextParams{
		ChatID:      tu.ID(chatID),
		MessageID:   messageID,
		RichMessage: rich,
		ReplyMarkup: markup,
	}
	err := b.callWithRateLimitRetry(chatID, "edit rich message", func() error {
		_, editErr := b.api.EditMessageText(b.ctx, params)
		return editErr
	})
	if err != nil {
		if strings.Contains(err.Error(), "message is not modified") {
			return nil
		}
		logger.Error("Telegram: failed to edit rich message %d in chat %d: %v", messageID, chatID, err)
	}
	return err
}

func (b *Bot) sendRich(t ChatTarget, rich *telego.InputRichMessage, markup *telego.InlineKeyboardMarkup) (*telego.Message, error) {
	if rich == nil {
		return nil, fmt.Errorf("rich message is nil")
	}
	params := &telego.SendRichMessageParams{
		ChatID:      tu.ID(t.ChatID),
		RichMessage: *rich,
		ReplyMarkup: markup,
	}
	if t.ThreadID > 0 {
		params.MessageThreadID = t.ThreadID
	}
	var sent *telego.Message
	if err := b.callWithRateLimitRetry(t.ChatID, "send rich message", func() error {
		var sendErr error
		sent, sendErr = b.api.SendRichMessage(b.ctx, params)
		return sendErr
	}); err != nil {
		logger.Error("Telegram: failed to send rich message to %s: %v", t.targetKey(), err)
		return nil, err
	}
	return sent, nil
}

func (b *Bot) showRichReport(t ChatTarget, messageID int, rich *telego.InputRichMessage, markup ...*telego.InlineKeyboardMarkup) {
	mk := RichReportMarkup()
	if len(markup) > 0 && markup[0] != nil {
		mk = markup[0]
	}
	if messageID > 0 {
		if err := b.editWithRichMarkup(t.ChatID, messageID, rich, mk); err == nil {
			return
		}
	}
	_, _ = b.sendRich(t, rich, mk)
}
