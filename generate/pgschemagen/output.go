// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/juju/utils/v4"
)

// syncOutput makes the sql directories below dir match out. It inspects every
// existing file first, and changes nothing if one was not generated. In check
// mode it reports the first difference and never writes.
func syncOutput(dir string, out output, check bool) error {
	subdirs := make(map[string]bool)
	for name := range out {
		subdirs[path.Dir(name)] = true
	}
	var stale []string
	existing := make(map[string]string)
	for _, sub := range slices.Sorted(maps.Keys(subdirs)) {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, entry := range entries {
			name := path.Join(sub, entry.Name())
			data, err := readRegular(filepath.Join(dir, sub), entry)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(data, generatedHeader) {
				return fmt.Errorf("refusing to overwrite or remove %s: not a generated file", name)
			}
			existing[name] = data
			if _, ok := out[name]; !ok {
				stale = append(stale, name)
			}
		}
	}

	if check && len(stale) > 0 {
		return fmt.Errorf("%s is no longer generated; run go generate ./domain/schema", stale[0])
	}
	for _, name := range slices.Sorted(maps.Keys(out)) {
		if text, ok := existing[name]; ok && text == out[name] {
			continue
		}
		if check {
			return fmt.Errorf("%s is missing or out of date; run go generate ./domain/schema", name)
		}
		filename := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
			return err
		}
		if err := utils.AtomicWriteFile(filename, []byte(out[name]), 0o644); err != nil {
			return err
		}
	}
	for _, name := range stale {
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			return err
		}
	}
	return nil
}

// readRegular reads a directory entry, refusing directories and links.
func readRegular(dir string, entry fs.DirEntry) (string, error) {
	filename := filepath.Join(dir, entry.Name())
	if !entry.Type().IsRegular() {
		return "", fmt.Errorf("unexpected non-regular file %s", filename)
	}
	data, err := os.ReadFile(filename)
	return string(data), err
}
