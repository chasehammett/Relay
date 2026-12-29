// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package fileio writes files so that a reader, a crash or a second writer
// never sees half of one.
package fileio

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// WriteAtomic writes b to path through a temporary file of its own in the
// same folder, synced and then renamed over path. The folder is created
// if it is missing. Two writers never share a temporary file, so the last
// rename wins and neither fails.
func WriteAtomic(path string, b []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Hidden and ending in .tmp, so listings that skip either never show it.
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a no-op once renamed
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// WriteJSON writes v as indented JSON with a final newline, atomically.
func WriteJSON(path string, v any, perm os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(b, '\n'), perm)
}

// WriteIfChanged is WriteAtomic that leaves an identical file alone, so its
// modification time and anyone watching it see no change.
func WriteIfChanged(path string, b []byte, perm os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return WriteAtomic(path, b, perm)
}
