// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"slices"
	"strings"
)

func translateChecks(table string, checks [][]token, columns []column, names map[string]bool) ([]string, error) {
	type check struct {
		name, expression string
	}
	translated := make([]check, 0, len(checks))
	for _, item := range checks {
		name := ""
		if starts(item, "CONSTRAINT") {
			if len(item) < 3 || item[1].name() == "" {
				return nil, fmt.Errorf("invalid check constraint name")
			}
			name = shortIdent(item[1].name())
			item = item[2:]
			if names[name] {
				return nil, fmt.Errorf("duplicate constraint %q on table %q", name, table)
			}
			names[name] = true
		}
		if len(item) < 4 || !item[0].is("CHECK") || !item[1].isPunct("(") {
			return nil, fmt.Errorf("unsupported check constraint %q", render(item))
		}
		end, err := matchParen(item, 1)
		if err != nil {
			return nil, err
		}
		if end != len(item)-1 {
			return nil, fmt.Errorf("unsupported check constraint clause %q", render(item[end+1:]))
		}
		expression, err := translateCheckExpression(item[2:end], columns)
		if err != nil {
			return nil, fmt.Errorf("check constraint on %q: %w", table, err)
		}
		translated = append(translated, check{name, expression})
	}
	var result []string
	next := 1
	for _, item := range translated {
		name := item.name
		if name == "" {
			for {
				name = shortIdent(fmt.Sprintf("%s_check_%d", table, next))
				next++
				if !names[name] {
					names[name] = true
					break
				}
			}
		}
		result = append(result, "CONSTRAINT "+quoteIdent(name)+" CHECK ("+item.expression+")")
	}
	return result, nil
}

// translateCheckExpression accepts only the boolean forms used by the source
// schema. Parentheses are retained so SQLite's AND/OR precedence is preserved.
func translateCheckExpression(t []token, columns []column) (string, error) {
	if len(t) == 0 {
		return "", fmt.Errorf("empty check expression")
	}
	for _, op := range []string{"OR", "AND"} {
		depth, start := 0, 0
		var parts []string
		for i, tok := range t {
			switch {
			case tok.isPunct("("):
				depth++
			case tok.isPunct(")"):
				depth--
			case depth == 0 && tok.is(op):
				part, err := translateCheckExpression(t[start:i], columns)
				if err != nil {
					return "", err
				}
				parts = append(parts, part)
				start = i + 1
			}
		}
		if len(parts) != 0 {
			part, err := translateCheckExpression(t[start:], columns)
			if err != nil {
				return "", err
			}
			parts = append(parts, part)
			return "(" + strings.Join(parts, " "+op+" ") + ")", nil
		}
	}
	if t[0].isPunct("(") {
		end, err := matchParen(t, 0)
		if err != nil {
			return "", err
		}
		if end != len(t)-1 {
			return "", fmt.Errorf("unsupported check expression %q", render(t))
		}
		part, err := translateCheckExpression(t[1:end], columns)
		if err != nil {
			return "", err
		}
		return "(" + part + ")", nil
	}
	name := t[0].name()
	index := slices.IndexFunc(columns, func(col column) bool { return col.name == name })
	if name == "" || index < 0 {
		return "", fmt.Errorf("check refers to unknown column %q", t[0].text)
	}
	col := columns[index]
	lhs := quoteIdent(name)
	switch {
	case len(t) == 1 && col.pgType == "BOOLEAN":
		return lhs, nil
	case len(t) == 3 && starts(t[1:], "IS", "NULL"):
		return lhs + " IS NULL", nil
	case len(t) == 4 && starts(t[1:], "IS", "NOT", "NULL"):
		return lhs + " IS NOT NULL", nil
	case len(t) >= 3 && t[1].kind == tokPunct:
		switch t[1].text {
		case "=", "!=", "<>", "<", "<=", ">", ">=":
			if col.pgType != "TEXT" && col.pgType != "BIGINT" && col.pgType != "BOOLEAN" {
				return "", fmt.Errorf("check comparison for %s is not implemented", col.pgType)
			}
			if col.pgType == "TEXT" && t[1].text != "=" && t[1].text != "!=" && t[1].text != "<>" {
				return "", fmt.Errorf("ordered text comparison in check is not implemented")
			}
			value, err := scalar(t[2:], col.pgType)
			if err != nil {
				return "", err
			}
			return lhs + " " + t[1].text + " " + value, nil
		}
	}
	return "", fmt.Errorf("unsupported check expression %q", render(t))
}
