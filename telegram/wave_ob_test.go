package telegram

// Wave O-B pins (user-ratified 2026-11-21): btnIcon migration of the
// node-cfg/nodes-commands plain Render(false) rows (O-B2), the ✏️→📝 text
// marker disambiguation (O-B3), pager page-info toasts (O-B4), the /cancel
// command (O-B5), inline mode (O-B6) and the /start deep-link card (O-B7).

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/mymmrac/telego"

	"xray-checker/metrics"
)

// --- O-B2: btnIcon migration of node_cfg_menu.go / nodes_commands.go rows ---

// TestNodeCfgRowsBtnIconMigration pins the migrated rows: with the ✨ layer ON
// the former plain Icon.Render(false) back/copy rows carry the pack id in
// IconCustomEmojiID (the animated layer covers them), and with the layer OFF
// the output is BYTE-IDENTICAL to the pre-migration glyphs (↩️/📋 fallbacks).
func TestNodeCfgRowsBtnIconMigration(t *testing.T) {
	// Layer ON: the migrated rows must attach IconCustomEmojiID.
	SetCustomEmojiEnabled(true)
	t.Cleanup(func() { SetCustomEmojiEnabled(false) })

	check := func(name string, btns []telego.InlineKeyboardButton, wantPrefix, wantID string) {
		t.Helper()
		var found *telego.InlineKeyboardButton
		for i := range btns {
			if strings.HasPrefix(btns[i].Text, wantPrefix) {
				found = &btns[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("%s: no button with text prefix %q", name, wantPrefix)
		}
		if found.IconCustomEmojiID != wantID {
			t.Errorf("%s: layer ON must attach IconCustomEmojiID %q to %q, got %q", name, wantID, wantPrefix, found.IconCustomEmojiID)
		}
		if strings.Contains(found.Text, "<tg-emoji") {
			t.Errorf("%s: button text must stay plain, got %q", name, found.Text)
		}
	}

	flatten := func(m *telego.InlineKeyboardMarkup) []telego.InlineKeyboardButton {
		t.Helper()
		if m == nil {
			t.Fatalf("nil markup")
		}
		var out []telego.InlineKeyboardButton
		for _, row := range m.InlineKeyboard {
			out = append(out, row...)
		}
		return out
	}

	cfgList := flatten(NodesCfgListMarkup([]NodeInfo{{Name: "m31a", Up: true}}))
	check("NodesCfgListMarkup back", cfgList, "↩️ Назад", IconBack.CustomID)

	entries := []NodeSettingEntry{{Key: "check_method", Value: "ip"}}
	cfgScreen := flatten(NodeCfgMarkup("m31a", true, entries))
	check("NodeCfgMarkup back", cfgScreen, "↩️ К списку нод", IconBack.CustomID)

	check("nodeSubsConfirmMarkup cancel", flatten(nodeSubsConfirmMarkup("m31a", 0)), "↩️ Отмена", IconBack.CustomID)
	check("nodeResetConfirmMarkup cancel", flatten(nodeResetConfirmMarkup("m31a")), "↩️ Отмена", IconBack.CustomID)
	check("nodeDelConfirmMarkup cancel", flatten(nodeDelConfirmMarkup("m31a")), "↩️ Отмена", IconBack.CustomID)

	copyRows := flatten(nodeAddCopyMarkup("m31a", "tok-1234567890abcdef", "https://master.example.com:2112/report"))
	check("nodeAddCopyMarkup token", copyRows, "📋 Токен ноды", IconCopy.CustomID)
	check("nodeAddCopyMarkup url", copyRows, "📋 URL отчёта", IconCopy.CustomID)
	check("nodeAddCopyMarkup command", copyRows, "📋 Команда запуска", IconCopy.CustomID)
	check("nodeAddCopyMarkup back", copyRows, "↩️ К списку нод", IconBack.CustomID)

	exclNav := flatten(mustExclusionsMarkup(t, "m31a"))
	check("getNodeExclusionsView back", exclNav, "↩️ К настройкам ноды", IconBack.CustomID)

	// Layer OFF: byte-identical plain fallbacks, no icon ids.
	SetCustomEmojiEnabled(false)
	plain := flatten(NodesCfgListMarkup([]NodeInfo{{Name: "m31a", Up: true}}))
	for _, b := range plain {
		if b.Text == "↩️ Назад" && b.CallbackData == "menu:nodes" {
			if b.IconCustomEmojiID != "" {
				t.Errorf("layer OFF must not attach IconCustomEmojiID, got %q", b.IconCustomEmojiID)
			}
			return
		}
	}
	t.Fatalf("layer OFF: the «↩️ Назад» row drifted: %v", plain)
}

// mustExclusionsMarkup renders the exclusions screen keyboard for the nav-row
// pin (the view is a Bot method).
func mustExclusionsMarkup(t *testing.T, node string) *telego.InlineKeyboardMarkup {
	t.Helper()
	b := &Bot{}
	_, mk := b.getNodeExclusionsView(node, 1, "")
	return mk
}

// --- O-B3: ✏️ → 📝 text-marker disambiguation ---

// TestNodeCfgOverrideMarkerPencilNote pins the wave-O-B3 disambiguation: the
// override MARK in the cfg-screen text is 📝 (the ✏️ pencil is reserved for
// the rename button/toast), on both the menu screen and the /nodeset command
// text; the rename button itself keeps ✏️.
func TestNodeCfgOverrideMarkerPencilNote(t *testing.T) {
	ft, api := newFakeTelegramBot(t)
	fnm := &fakeNodeManager{
		nodes:      map[string]string{"m31a": "tok"},
		overridden: map[string]bool{"check_method": true},
	}
	b := &Bot{nodeMgr: fnm, api: api, ctx: context.Background()}

	screen, markup := b.getNodeCfgScreen("m31a")
	if !strings.Contains(screen, "check_method: <code>status</code> 📝") {
		t.Errorf("cfg screen override mark must be 📝, got: %s", screen)
	}
	if strings.Contains(screen, "✏️ — переопределено") {
		t.Errorf("cfg screen legend must not use ✏️ (reserved for the rename button), got: %s", screen)
	}
	if !strings.Contains(screen, "📝 — переопределено на ноде") {
		t.Errorf("cfg screen legend must use 📝, got: %s", screen)
	}
	if !hasButtonText(markup, "✏️ Переименовать") {
		t.Errorf("the rename button must KEEP the ✏️ pencil, got %v", markupCallbacks(markup))
	}

	b.replyNodeSettings(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/nodeset m31a"})
	if text, ok := ft.lastParamOf("sendMessage", "text"); !ok {
		t.Fatalf("expected the /nodeset reply")
	} else {
		if !strings.Contains(text, "📝 — переопределено на ноде") {
			t.Errorf("/nodeset text must use the 📝 marker, got: %s", text)
		}
		if strings.Contains(text, "✏️") {
			t.Errorf("/nodeset text must not use ✏️ (reserved for the rename flow), got: %s", text)
		}
	}
}

// --- O-B4: pager page-info toasts ---

// TestPagerTapAnswersPageToast: pager taps on the paginated views answer the
// callback with the «Стр. N из M» toast (wave O-B4).
func TestPagerTapAnswersPageToast(t *testing.T) {
	ft, api := newFakeTelegramBot(t)
	b, _ := newGateTestBot(t, api, nil)
	// 20 online proxies → 2 status pages (statusPageSize = 15).
	src := &mockSource{metrics: make([]metrics.ProxyMetric, 0, 20)}
	for i := 0; i < 20; i++ {
		src.metrics = append(src.metrics, metrics.ProxyMetric{
			Name: "p" + string(rune('a'+i)), StableID: "p" + string(rune('a'+i)),
			Address: "1.1.1.1:443", Online: true,
		})
	}
	b.source = src

	// Status pager: tap page 2.
	b.handleCallbackQuery(gateCallback(9999, "menu:statuspg:2"))
	acks := ft.callsOf("answerCallbackQuery")
	if len(acks) != 1 {
		t.Fatalf("statuspg tap must answer exactly once, got %d", len(acks))
	}
	if text, _ := acks[0].Params["text"].(string); text != "Стр. 2 из 2" {
		t.Errorf("statuspg toast must be «Стр. 2 из 2», got %q", text)
	}

	// Cheburcheck submenu pager: 21 unique hosts → 2 pages.
	hosts := make([]metrics.ProxyMetric, 0, 21)
	for i := 0; i < 21; i++ {
		hosts = append(hosts, metrics.ProxyMetric{
			Name: "h", StableID: "h", Address: "h" + string(rune('a'+i)) + ".example.com:443", Online: true,
		})
	}
	b.source = &mockSource{metrics: hosts}
	ft2calls := func() []fakeAPICall { return ft.callsOf("answerCallbackQuery") }
	before := len(ft2calls())
	b.handleCallbackQuery(gateCallback(9999, "menu:cheburpg:2"))
	acks = ft2calls()
	if len(acks) != before+1 {
		t.Fatalf("cheburpg tap must add exactly one ack, got %d (before %d)", len(acks), before)
	}
	if text, _ := acks[len(acks)-1].Params["text"].(string); text != "Стр. 2 из 2" {
		t.Errorf("cheburpg toast must be «Стр. 2 из 2», got %q", text)
	}
}

// TestPagerRoutesSelfToastingClassification pins the O-B4 route
// classification: the four non-diag pager prefixes answer with their own
// page-info toast (skipping the generic ack) and stay informational
// (not admin-gated, not pending-keep).
func TestPagerRoutesSelfToastingClassification(t *testing.T) {
	for _, data := range []string{
		"menu:statuspg:2",
		"menu:stats:incpg:m31a:3",
		"menu:checkhostpg:2",
		"menu:cheburpg:2",
	} {
		if !isToastCallbackData(data) {
			t.Errorf("expected isToastCallbackData(%q) = true (page-info toast)", data)
		}
		if isMutatingCallback(data) {
			t.Errorf("pager route %q must stay informational (not admin-gated)", data)
		}
		if isPendingKeepRoute(data) {
			t.Errorf("pager route %q is screen-changing (must disarm pending input)", data)
		}
	}
}

// --- O-B5: /cancel command ---

// TestCancelCommandClearsPending: /cancel disarms the chat's pending input
// and answers «Ввод отменён»; with nothing armed it replies «Нечего отменять».
// It is NOT in the mutating map — a non-admin may cancel.
func TestCancelCommandClearsPending(t *testing.T) {
	ft, api := newFakeTelegramBot(t)
	b, _ := newGateTestBot(t, api, []int64{1001})

	b.armPending(12345, pendingKindCheckHostHost, "")
	// Non-admin user 9999 — /cancel must NOT be admin-gated.
	b.handleMessage(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/cancel", From: &telego.User{ID: 9999}})
	if b.hasPending(12345) {
		t.Fatalf("/cancel must disarm the pending input")
	}
	if text, ok := ft.lastParamOf("sendMessage", "text"); !ok || !strings.Contains(text, "Ввод отменён") {
		t.Fatalf("expected the «Ввод отменён» reply, got ok=%v text=%q", ok, text)
	}

	// Nothing armed → «Нечего отменять».
	ft.calls = nil
	b.handleMessage(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/cancel", From: &telego.User{ID: 9999}})
	if text, ok := ft.lastParamOf("sendMessage", "text"); !ok || !strings.Contains(text, "Нечего отменять") {
		t.Fatalf("expected the «Нечего отменять» reply, got ok=%v text=%q", ok, text)
	}

	// /cancel while a pending input is armed must NOT swallow other commands'
	// flows: the FSM entry stays consumed (single-shot) — a later plain text
	// goes down the normal path.
	b.handleMessage(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/cancel", From: &telego.User{ID: 9999}})
	if text, _ := ft.lastParamOf("sendMessage", "text"); strings.Contains(text, "Ввод отменён") {
		t.Errorf("second cancel must say there is nothing to cancel, got %q", text)
	}
}

// TestCancelInHelpLine pins the /help line.
func TestCancelInHelpLine(t *testing.T) {
	b := &Bot{}
	help := b.getHelpText()
	if !strings.Contains(help, "/cancel — отменить ожидание ввода") {
		t.Errorf("the /help text must carry the /cancel line, got: %s", help)
	}
}

// --- O-B6: inline mode ---

// TestBuildInlineCheckHostArticle: one article per query — RU title, the
// 🌐 content line, two URL buttons (check-host TCP + cheburcheck web) with
// the host URL-escaped.
func TestBuildInlineCheckHostArticle(t *testing.T) {
	article := buildInlineCheckHostArticle("example.com")
	if article == nil {
		t.Fatalf("expected an article")
	}
	if article.Title != "Проверить example.com через Check-Host" {
		t.Errorf("unexpected title %q", article.Title)
	}
	if article.Description != "Откроется веб-проверка из любой точки" {
		t.Errorf("unexpected description %q", article.Description)
	}
	content, ok := article.InputMessageContent.(*telego.InputTextMessageContent)
	if !ok {
		t.Fatalf("input_message_content must be text content, got %T", article.InputMessageContent)
	}
	if content.MessageText != "🌐 Check-Host: example.com" {
		t.Errorf("unexpected content text %q", content.MessageText)
	}
	if article.ReplyMarkup == nil || len(article.ReplyMarkup.InlineKeyboard) != 2 {
		t.Fatalf("expected two URL button rows, got %+v", article.ReplyMarkup)
	}
	row1 := article.ReplyMarkup.InlineKeyboard[0][0]
	row2 := article.ReplyMarkup.InlineKeyboard[1][0]
	if row1.URL != "https://check-host.net/check-tcp?host=example.com" {
		t.Errorf("check-host URL button drifted: %q", row1.URL)
	}
	if row2.URL != "https://cheburcheck.ru/check?target=example.com" {
		t.Errorf("cheburcheck URL button drifted: %q", row2.URL)
	}
}

// TestBuildInlineCheckHostArticleEscapesHost: characters that are legal in a
// host-shaped query but meaningful in a URL query string (a port colon, a
// non-ASCII IDN) are URL-escaped in the web buttons.
func TestBuildInlineCheckHostArticleEscapesHost(t *testing.T) {
	article := buildInlineCheckHostArticle("example.com:443")
	if article == nil {
		t.Fatalf("host:port query must produce an article")
	}
	row1 := article.ReplyMarkup.InlineKeyboard[0][0]
	want := "https://check-host.net/check-tcp?host=" + url.QueryEscape("example.com:443")
	if row1.URL != want {
		t.Errorf("host must be URL-escaped, got %q want %q", row1.URL, want)
	}
	if !strings.Contains(row1.URL, "%3A") {
		t.Errorf("the port colon must be percent-encoded, got %q", row1.URL)
	}

	idn := buildInlineCheckHostArticle("сайт.рф")
	if idn == nil {
		t.Fatalf("IDN host must produce an article")
	}
	if !strings.Contains(idn.ReplyMarkup.InlineKeyboard[1][0].URL, "%D1%81") {
		t.Errorf("non-ASCII host must be percent-encoded, got %q", idn.ReplyMarkup.InlineKeyboard[1][0].URL)
	}
}

// TestInlineQueryHostValidation: the inline article is built only for
// host-shaped queries — empty or non-host-shaped queries answer with ZERO
// results (no state, no callbacks).
func TestInlineQueryHostValidation(t *testing.T) {
	for _, q := range []string{"", "   ", "not a host", "http://evil.example.com", "path/segments"} {
		if article := buildInlineCheckHostArticle(q); article != nil {
			t.Errorf("query %q must not produce an article", q)
		}
	}
}

// TestHandleInlineQueryAnswersArticle: the handler answers inline queries via
// answerInlineQuery with cache_time 300 and exactly one article; empty
// queries are answered with zero results (spinner stops, nothing leaks).
func TestHandleInlineQueryAnswersArticle(t *testing.T) {
	ft, api := newFakeTelegramBot(t)
	b := &Bot{api: api, ctx: context.Background()}

	b.handleInlineQuery(&telego.InlineQuery{ID: "iq-1", Query: "example.com"})
	acks := ft.callsOf("answerInlineQuery")
	if len(acks) != 1 {
		t.Fatalf("expected exactly one answerInlineQuery call, got %d", len(acks))
	}
	if id, _ := acks[0].Params["inline_query_id"].(string); id != "iq-1" {
		t.Errorf("answer must carry the query id, got %q", id)
	}
	if ct, _ := acks[0].Params["cache_time"].(float64); ct != 300 {
		t.Errorf("cache_time must be 300, got %v", acks[0].Params["cache_time"])
	}
	results, ok := acks[0].Params["results"].([]interface{})
	if !ok || len(results) != 1 {
		t.Fatalf("expected one inline result, got %v", acks[0].Params["results"])
	}
	raw, _ := json.Marshal(results[0])
	var article map[string]interface{}
	if err := json.Unmarshal(raw, &article); err != nil {
		t.Fatalf("article must be JSON-encoded: %v", err)
	}
	if article["type"] != "article" {
		t.Errorf("result type must be article, got %v", article["type"])
	}

	// Empty query → zero results, still answered (spinner stops).
	b.handleInlineQuery(&telego.InlineQuery{ID: "iq-2", Query: ""})
	acks = ft.callsOf("answerInlineQuery")
	if len(acks) != 2 {
		t.Fatalf("empty query must still be answered, got %d total acks", len(acks))
	}
	results, _ = acks[1].Params["results"].([]interface{})
	if len(results) != 0 {
		t.Errorf("empty query must produce zero results, got %v", acks[1].Params["results"])
	}

	// Non-host-shaped query → zero results.
	b.handleInlineQuery(&telego.InlineQuery{ID: "iq-3", Query: "hello world"})
	acks = ft.callsOf("answerInlineQuery")
	if len(acks) != 3 {
		t.Fatalf("invalid query must still be answered, got %d total acks", len(acks))
	}
	results, _ = acks[2].Params["results"].([]interface{})
	if len(results) != 0 {
		t.Errorf("invalid query must produce zero results, got %v", acks[2].Params["results"])
	}
}

// TestInlineQueryDispatch: dispatchUpdate routes an inline-query update to
// the handler (the update never reaches the message/callback paths).
func TestInlineQueryDispatch(t *testing.T) {
	ft, api := newFakeTelegramBot(t)
	b := &Bot{api: api, ctx: context.Background()}

	b.dispatchUpdate(telego.Update{InlineQuery: &telego.InlineQuery{ID: "iq-d", Query: "example.com"}})
	if acks := ft.callsOf("answerInlineQuery"); len(acks) != 1 {
		t.Fatalf("dispatchUpdate must route inline queries, got %d acks", len(acks))
	}
	if sends := ft.callsOf("sendMessage"); len(sends) != 0 {
		t.Errorf("inline query must not trigger a chat send")
	}
}

// --- O-B7: /start deep-link card ---

// TestParseStartPayloadHost: host[:port] payloads parse (numeric-port rule);
// garbage and URLs fall back to the default /start behavior (empty result).
func TestParseStartPayloadHost(t *testing.T) {
	cases := []struct {
		arg  string
		want string
	}{
		{"example.com", "example.com"},
		{"example.com:443", "example.com"},
		{"1.2.3.4", "1.2.3.4"},
		{"1.2.3.4:8443", "1.2.3.4"},
		{"  example.com:443  ", "example.com"},
		{"", ""},
		{"not a host", ""},
		{"http://evil.example.com", ""},
		{"example.com/path", ""},
		{"1.2.3.4:abc", ""},
		{"2001:db8::1", ""},
	}
	for _, tc := range cases {
		if got := parseStartPayloadHost(tc.arg); got != tc.want {
			t.Errorf("parseStartPayloadHost(%q) = %q, want %q", tc.arg, got, tc.want)
		}
	}
}

// TestStartDeepLinkCard: /start <host[:port]> replies with the check card —
// «Проверить <host>?», the two web URL buttons (the check-host link keeps the
// port) and the /cheburcheck hint; garbage payloads keep the default menu.
func TestStartDeepLinkCard(t *testing.T) {
	ft, api := newFakeTelegramBot(t)
	b, _ := newGateTestBot(t, api, nil)

	b.handleMessage(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/start 1.2.3.4:8443", From: &telego.User{ID: 9999}})
	sends := ft.callsOf("sendMessage")
	if len(sends) == 0 {
		t.Fatalf("expected the deep-link card send")
	}
	text, _ := sends[0].Params["text"].(string)
	if !strings.Contains(text, "Проверить 1.2.3.4") {
		t.Errorf("card must ask «Проверить 1.2.3.4?», got: %s", text)
	}
	if !strings.Contains(text, "/cheburcheck 1.2.3.4") {
		t.Errorf("card must carry the /cheburcheck hint, got: %s", text)
	}
	mk := decodedReplyMarkup(t, sends[0])
	if mk == nil || len(mk.InlineKeyboard) != 2 {
		t.Fatalf("card must carry two URL rows, got %+v", mk)
	}
	if u := mk.InlineKeyboard[0][0].URL; u != "https://check-host.net/check-tcp?host="+url.QueryEscape("1.2.3.4:8443") {
		t.Errorf("check-host button must keep the port, got %q", u)
	}
	if u := mk.InlineKeyboard[1][0].URL; u != "https://cheburcheck.ru/check?target=1.2.3.4" {
		t.Errorf("cheburcheck button must carry the bare host, got %q", u)
	}

	// Garbage payload → the default /start menu (no card).
	ft.calls = nil
	b.handleMessage(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/start not a host", From: &telego.User{ID: 9999}})
	sends = ft.callsOf("sendMessage")
	if len(sends) == 0 {
		t.Fatalf("default /start must still reply")
	}
	if text, _ := sends[0].Params["text"].(string); strings.Contains(text, "Проверить ") && strings.Contains(text, "?") {
		t.Errorf("garbage payload must not render the check card, got: %s", text)
	}

	// Bare /start → default menu (unchanged behavior).
	ft.calls = nil
	b.handleMessage(&telego.Message{Chat: telego.Chat{ID: 12345}, Text: "/start", From: &telego.User{ID: 9999}})
	sends = ft.callsOf("sendMessage")
	if len(sends) == 0 {
		t.Fatalf("bare /start must still reply")
	}
	if text, _ := sends[0].Params["text"].(string); strings.Contains(text, "Проверить ") && strings.Contains(text, "?") {
		t.Errorf("bare /start must not render the check card, got: %s", text)
	}
}
