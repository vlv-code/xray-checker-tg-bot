package telegram

import "os"

// writeFileSynced writes data to tmp durably: OpenFile + Write + Sync + Close,
// so a subsequent os.Rename(tmp, final) can never expose a zero-length or
// stale file after a crash (wave Q-I — the stores used bare os.WriteFile,
// which leaves the fsync to the OS and the durability window open between
// Write and Rename). Same tmp+fsync+rename shape as nodes/nodes_store.go
// persistLocked. The caller owns the rename.
func writeFileSynced(tmp string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
