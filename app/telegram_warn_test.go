package app

import "testing"

// TestWarnEmptyAdminList_FactAndOnce pins the Q-B spark: when the admin list
// is empty, telegram.Bot.isAuthorizedMutating fails open (every member of an
// allowed chat can mutate). The behavior is UNCHANGED by design — this test
// only pins that the startup WARN FIRES for the empty list and fires exactly
// ONCE per process (the bot init closure is retried by
// StartTelegramBotWithRetry, so a per-call warn would spam the log).
func TestWarnEmptyAdminList_FactAndOnce(t *testing.T) {
	// Non-empty list: the fail-open state does not apply, never warn.
	if warnEmptyAdminList([]int64{1, 2, 3}) {
		t.Fatal("non-empty admin list must not fire the warn")
	}

	// Empty list (nil): fires on the first call...
	if !warnEmptyAdminList(nil) {
		t.Fatal("empty admin list must fire the warn on the first call")
	}
	// ...and exactly once per process (retry of the bot init closure).
	if warnEmptyAdminList(nil) {
		t.Fatal("second empty-list call must NOT re-fire (one-time warn)")
	}
	if warnEmptyAdminList([]int64{}) {
		t.Fatal("empty (non-nil) slice must not re-fire after the once was consumed")
	}
}
