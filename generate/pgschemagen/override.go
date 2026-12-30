// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const overrideSuffix = ".diff"

// override is a hand-written correction to one translated patch. It works
// around a defect in the dqlite schema, so it is temporary: it records what to
// fix and stops generation once the defect is gone.
type override struct {
	reason     string
	removeWhen string
	// neededWhile is dqlite schema text that makes the override necessary.
	neededWhile []string
	hunks       []hunk
}

// parseOverride parses a unified diff preceded by header lines:
//
//	# Reason: why PostgreSQL needs the change.
//	# Remove-when: the dqlite schema change that makes it unnecessary.
//	# Needed-while: text in the dqlite schema.
//
// Indenting a line continues the previous header. Needed-while may be
// repeated. It is required if a hunk only adds lines, because such a hunk
// still applies after the dqlite schema is fixed.
func parseOverride(src string) (override, error) {
	var (
		o    override
		last *string
	)
	for strings.HasPrefix(src, "#") {
		var line string
		line, src, _ = strings.Cut(src, "\n")
		line = strings.TrimPrefix(line, "#")
		if strings.HasPrefix(line, "  ") && last != nil {
			*last += " " + strings.TrimSpace(line)
			continue
		}
		key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		value = strings.TrimSpace(value)
		if value == "" {
			return o, fmt.Errorf("empty or malformed header %q", key)
		}
		switch key {
		case "Reason":
			last = &o.reason
		case "Remove-when":
			last = &o.removeWhen
		case "Needed-while":
			o.neededWhile = append(o.neededWhile, "")
			last = &o.neededWhile[len(o.neededWhile)-1]
		default:
			return o, fmt.Errorf("unknown header %q", key)
		}
		if *last != "" {
			return o, fmt.Errorf("repeated header %q", key)
		}
		*last = value
	}
	if o.reason == "" || o.removeWhen == "" {
		return o, fmt.Errorf("missing Reason or Remove-when header")
	}
	var err error
	if o.hunks, err = parseDiff(src); err != nil {
		return o, err
	}
	if len(o.neededWhile) == 0 && slices.ContainsFunc(o.hunks, func(h hunk) bool { return !h.removes }) {
		return o, fmt.Errorf("a hunk only adds lines, so a Needed-while header is required")
	}
	return o, nil
}

// apply applies the override to a translated patch. sources are the dqlite
// patches of the namespace.
func (o override) apply(text string, sources []string) (string, error) {
	for _, needed := range o.neededWhile {
		if !slices.ContainsFunc(sources, func(src string) bool { return strings.Contains(src, needed) }) {
			return "", fmt.Errorf("%q is gone from the dqlite schema; remove this override if %s",
				needed, o.removeWhen)
		}
	}
	text, err := applyHunks(text, o.hunks)
	if err != nil {
		return "", fmt.Errorf("%w; the dqlite schema changed, so remove this override if %s, or update its diff",
			err, o.removeWhen)
	}
	return text, nil
}

// readOverrides reads the overrides in dir, which may not exist. They are
// keyed by the name of the patch they change.
func readOverrides(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	overrides := make(map[string]string)
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), overrideSuffix)
		if !ok {
			return nil, fmt.Errorf("unexpected file %s", filepath.Join(dir, entry.Name()))
		}
		if overrides[name], err = readRegular(dir, entry); err != nil {
			return nil, err
		}
	}
	return overrides, nil
}
