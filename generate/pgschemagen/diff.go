// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// hunk is one change of a unified diff.
type hunk struct {
	oldStart           int
	oldLines, newLines []string
	removes            bool
}

// applyHunks matches hunks by content, so line offsets may drift. Every hunk
// must match exactly one place after the previous hunk.
func applyHunks(src string, hunks []hunk) (string, error) {
	lines := splitLines(src)
	var out []string
	next := 0
	for n, h := range hunks {
		at := -1
		for i := next; i+len(h.oldLines) <= len(lines); i++ {
			if !slices.Equal(lines[i:i+len(h.oldLines)], h.oldLines) {
				continue
			}
			if at >= 0 {
				return "", fmt.Errorf("hunk %d (line %d) matches more than one place", n+1, h.oldStart)
			}
			at = i
		}
		if at < 0 {
			return "", fmt.Errorf("hunk %d (line %d) does not apply", n+1, h.oldStart)
		}
		out = append(out, lines[next:at]...)
		out = append(out, h.newLines...)
		next = at + len(h.oldLines)
	}
	return strings.Join(append(out, lines[next:]...), ""), nil
}

// parseDiff parses the hunks of a single-file unified diff. It rejects hunks
// without source lines, because their position cannot be verified, and hunks
// that change nothing.
func parseDiff(diff string) ([]hunk, error) {
	lines := splitLines(diff)
	i := 0
	if len(lines) > 1 && strings.HasPrefix(lines[0], "--- ") && strings.HasPrefix(lines[1], "+++ ") {
		i = 2
	}
	var hunks []hunk
	oldEnd := 0
	for i < len(lines) {
		fields := strings.Fields(lines[i])
		if len(fields) < 4 || fields[0] != "@@" || fields[3] != "@@" ||
			!strings.HasPrefix(fields[1], "-") || !strings.HasPrefix(fields[2], "+") {
			return nil, fmt.Errorf("malformed hunk header %q", strings.TrimSpace(lines[i]))
		}
		oldStart, oldCount, err := parseRange(fields[1][1:])
		if err != nil {
			return nil, err
		}
		_, newCount, err := parseRange(fields[2][1:])
		if err != nil {
			return nil, err
		}
		h := hunk{oldStart: oldStart}
		if oldCount == 0 {
			return nil, fmt.Errorf("hunk at line %d has no source lines", oldStart)
		}
		if oldStart < oldEnd {
			return nil, fmt.Errorf("hunk at line %d overlaps the previous hunk or is out of order", oldStart)
		}
		i++
		for i < len(lines) && (len(h.oldLines) < oldCount || len(h.newLines) < newCount) {
			op, text := lines[i][0], lines[i][1:]
			i++
			if i < len(lines) && strings.HasPrefix(lines[i], `\ No newline at end of file`) {
				text = strings.TrimSuffix(text, "\n")
				i++
			}
			switch op {
			case ' ':
				h.oldLines = append(h.oldLines, text)
				h.newLines = append(h.newLines, text)
			case '-':
				h.oldLines = append(h.oldLines, text)
				h.removes = true
			case '+':
				h.newLines = append(h.newLines, text)
			default:
				return nil, fmt.Errorf("unexpected line in hunk at line %d: %q", oldStart, string(op)+text)
			}
		}
		if len(h.oldLines) != oldCount || len(h.newLines) != newCount {
			return nil, fmt.Errorf("hunk at line %d does not match its line counts", oldStart)
		}
		if slices.Equal(h.oldLines, h.newLines) {
			return nil, fmt.Errorf("hunk at line %d makes no change", oldStart)
		}
		hunks = append(hunks, h)
		oldEnd = oldStart + oldCount
	}
	if len(hunks) == 0 {
		return nil, fmt.Errorf("diff has no hunks")
	}
	return hunks, nil
}

func parseRange(s string) (start, count int, err error) {
	first, second, hasCount := strings.Cut(s, ",")
	count = 1
	start, err = strconv.Atoi(first)
	if err == nil && hasCount {
		count, err = strconv.Atoi(second)
	}
	if err != nil || start < 0 || count < 0 {
		return 0, 0, fmt.Errorf("invalid diff range %q", s)
	}
	return start, count, nil
}

// splitLines splits s into lines that keep their newlines.
func splitLines(s string) []string {
	return slices.Collect(strings.Lines(s))
}
