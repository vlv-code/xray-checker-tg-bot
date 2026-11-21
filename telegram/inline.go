package telegram

// Wave O-B6: inline mode (Bot API inline queries). A user types
// «@bot <host>» in ANY chat and gets ONE article result that sends the
// «🌐 Check-Host: <host>» line with two WEB URL buttons (the Check-Host.net
// TCP check page and the Cheburcheck RF-probe web page). ZERO bot-side state
// and zero callbacks — both buttons are plain links opened by the client, so
// the allowlist invariant (bot-sent messages) is untouched and the query is
// never fetched, stored or reflected into bot state.
//
// Inline mode must be enabled for the bot via @BotFather (/setinline); the
// long-polling loop already receives inline_query updates (default
// allowed_updates), so no GetUpdates change is required.

import (
	"net/url"
	"strings"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// inlineCacheTime is the server-side cache window (seconds) for the inline
// answer: results are static per query (pure URL composition), so caching is
// free.
const inlineCacheTime = 300

// inlineArticleID is the stable result id; a single result per answer, so a
// fixed id is unique within the answer set.
const inlineArticleID = "checkhost-1"

// webCheckURLs composes the two web-check URLs for a target (wave O-B6/O-B7):
// the Check-Host TCP page keeps the full host[:port] payload, the Cheburcheck
// probe gets the bare host (no port concept). Both targets are URL-escaped —
// a raw '&' or space would break the query string.
func webCheckURLs(checkHostTarget, cheburTarget string) (checkHostURL, cheburURL string) {
	return "https://check-host.net/check-tcp?host=" + url.QueryEscape(checkHostTarget),
		"https://cheburcheck.ru/check?target=" + url.QueryEscape(cheburTarget)
}

// webCheckMarkup renders the two web-check URL button rows (one per service,
// mobile-friendly width). Plain links — no callback data, no bot state.
func webCheckMarkup(checkHostURL, cheburURL string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(
		tu.InlineKeyboardRow(
			btnURL("🌐 Проверить TCP · Check-Host.net", checkHostURL),
		),
		tu.InlineKeyboardRow(
			btnURL("🛡️ Блокировки РФ · Cheburcheck", cheburURL),
		),
	)
}

// buildInlineCheckHostArticle builds the single inline-mode article for a
// host-shaped query, or nil when the query is empty / not host-shaped (the
// same RU validation contract as the chat input flows — whitespace, paths,
// schemes and colon garbage are rejected). The host is URL-escaped inside the
// web buttons; the content line is plain text (no parse mode).
func buildInlineCheckHostArticle(query string) *telego.InlineQueryResultArticle {
	query = strings.TrimSpace(query)
	if err := validateCheburHostInput(query, query); err != nil {
		return nil
	}
	checkHostURL, cheburURL := webCheckURLs(query, query)
	return &telego.InlineQueryResultArticle{
		Type:        telego.ResultTypeArticle,
		ID:          inlineArticleID,
		Title:       "Проверить " + query + " через Check-Host",
		Description: "Откроется веб-проверка из любой точки",
		InputMessageContent: &telego.InputTextMessageContent{
			MessageText: "🌐 Check-Host: " + query,
		},
		ReplyMarkup: webCheckMarkup(checkHostURL, cheburURL),
	}
}

// handleInlineQuery answers one inline query (wave O-B6): host-shaped queries
// get the single web-check article, anything else gets an explicit empty
// answer (stops the client spinner, caches briefly). Best-effort — a nil api
// or api error degrades silently like the other ack paths.
func (b *Bot) handleInlineQuery(q *telego.InlineQuery) {
	if q == nil || b.api == nil {
		return
	}
	params := tu.InlineQuery(q.ID).WithCacheTime(inlineCacheTime)
	if article := buildInlineCheckHostArticle(q.Query); article != nil {
		params = params.WithResults(article)
	}
	_ = b.api.AnswerInlineQuery(b.ctx, params)
}
