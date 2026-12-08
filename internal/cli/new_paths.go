package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sglavoie/brainnotes/internal/vault"
)

// atomicWriteFile writes dest through a temp file in its own directory. It is
// the write behind both `bn new` and `bn init`, and `bn init` runs before a
// vault exists, so the location policy is consulted on the destination itself
// rather than on a vault root there is none of yet. That is also what stops
// `bn init` from creating a vault somewhere no later command could write to.
// The policy runs on its first line rather than at a caller, because `bn init`
// shares this helper to write the vault marker and there is no vault yet to
// route through. The replacement stays path-continuous: dest is only ever
// renamed onto, never unlinked first.
//
//bn:direct-write guarded by the GuardMutation on this function's first line
func atomicWriteFile(label, dest string, data []byte) error {
	if err := vault.GuardMutation("", dest); err != nil {
		return err
	}
	dir := filepath.Dir(dest)
	wantMode, err := destWriteMode(label, dest)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".new-*.tmp")
	if err != nil {
		return fmt.Errorf("%s: tempfile in %q: %w", label, dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("%s: write %q: %w", label, tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("%s: fsync %q: %w", label, tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("%s: close %q: %w", label, tmpPath, err)
	}
	if err := os.Chmod(tmpPath, wantMode); err != nil {
		cleanup()
		return fmt.Errorf("%s: chmod %q: %w", label, tmpPath, err)
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		cleanup()
		return fmt.Errorf("%s: rename %q -> %q: %w", label, tmpPath, dest, err)
	}
	return nil
}

// destWriteMode is the mode the temp file is chmod'ed to before it is renamed
// onto dest: an overwrite keeps the destination's own permission bits, and a
// fresh file gets 0644. A stat that fails for any reason other than "not there"
// is an error rather than a silent fall back to 0644, which would widen the
// permissions of a file the process merely could not read.
func destWriteMode(label, dest string) (os.FileMode, error) {
	info, err := os.Stat(dest)
	if err == nil {
		return info.Mode().Perm(), nil
	}
	if !os.IsNotExist(err) {
		return 0, fmt.Errorf("%s: stat %q: %w", label, dest, err)
	}
	return 0o644, nil
}
