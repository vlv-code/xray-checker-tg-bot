package xray

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"xray-checker/models"
)

// Wave Q-G: GenerateValidatedConfig wrote the generated config (carrying every
// proxy uuid/password) with a bare os.WriteFile — truncate-then-write in
// place. A crash or I/O error mid-write leaves a corrupted/empty config and
// the next startup dies on it. The write must be atomic (tmp + write + fsync
// + rename, 0600 — the nodes_store.persistLocked pattern), and any failure of
// the write pipeline must leave the previous file untouched and surface the
// error.
//
// Failure injection: <filename>.tmp is pre-created as a directory. Opening a
// directory with write flags fails on Windows and Linux alike, so the atomic
// pipeline errors before touching the target and the sentinel must survive.
// (The old direct-write code cannot fail here at all — it silently overwrites
// the sentinel; that is the RED.)
func TestGenerateValidatedConfig_WriteFailureKeepsPreviousFile(t *testing.T) {
	good := &models.ProxyConfig{
		Protocol: "vless", Server: "good.example.com", Port: 443, Name: "good",
		UUID: "00000000-0000-0000-0000-000000000000", Type: "tcp", Security: "none", Index: 0,
	}

	f := filepath.Join(t.TempDir(), "cfg.json")
	sentinel := []byte("SENTINEL-PREVIOUS-CONFIG")
	if err := os.WriteFile(f, sentinel, 0600); err != nil {
		t.Fatalf("seed previous config: %v", err)
	}
	if err := os.Mkdir(f+".tmp", 0700); err != nil {
		t.Fatalf("block atomic-write tmp path: %v", err)
	}

	g := NewConfigGenerator()
	if _, err := g.GenerateValidatedConfig([]*models.ProxyConfig{good}, 20000, f, "none"); err == nil {
		t.Error("expected the write failure to surface as an error, got nil")
	}

	data, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf("read config after failed write: %v", err)
	}
	if !bytes.Equal(data, sentinel) {
		t.Errorf("previous config destroyed by a failed write: got %d bytes (%s...), want sentinel",
			len(data), abbrev(string(data), 60))
	}
}

// TestWriteFileAtomic covers the shared helper used by BOTH write sites of
// GenerateValidatedConfig (validated :87 and keep-as-is :111 — the audit
// anchors). The keep-as-is site has no natural test trigger (probed: invalid
// loglevel and out-of-range ports still build; unknown protocols carry an
// outbound tag and get pruned), so its failure semantics are pinned here at
// the helper level instead.
func TestWriteFileAtomic(t *testing.T) {
	t.Run("happy path leaves no tmp residue", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "cfg.json")
		if err := writeFileAtomic(f, []byte("FRESH-CONFIG")); err != nil {
			t.Fatalf("write: %v", err)
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read back: %v", err)
		}
		if string(data) != "FRESH-CONFIG" {
			t.Errorf("content = %q, want FRESH-CONFIG", data)
		}
		if _, err := os.Lstat(f + ".tmp"); !os.IsNotExist(err) {
			t.Errorf("tmp residue after successful write: %v", err)
		}
	})

	t.Run("overwrite keeps old content on failure", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "cfg.json")
		sentinel := []byte("SENTINEL")
		if err := os.WriteFile(f, sentinel, 0600); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if err := os.Mkdir(f+".tmp", 0700); err != nil {
			t.Fatalf("block tmp: %v", err)
		}
		if err := writeFileAtomic(f, []byte("NEW-CONFIG")); err == nil {
			t.Error("expected error when the tmp path cannot be opened, got nil")
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read back: %v", err)
		}
		if !bytes.Equal(data, sentinel) {
			t.Errorf("content = %q, want sentinel untouched", data)
		}
	})
}

func abbrev(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
