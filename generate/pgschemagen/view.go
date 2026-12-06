// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"slices"
	"strings"
)

// translateView accepts a deliberately limited SELECT of qualified columns
// over already-defined relations. More complex views require explicit support.
func (tr *translator) translateView(t []token) (string, error) {
	if len(t) < 8 || t[2].name() == "" || !starts(t[3:], "AS", "SELECT") {
		return "", fmt.Errorf("unsupported CREATE VIEW form")
	}
	name := t[2].name()
	if err := tr.addRelation(name, "view"); err != nil {
		return "", err
	}
	from := slices.IndexFunc(t[5:], func(tok token) bool { return tok.is("FROM") })
	if from < 0 {
		return "", fmt.Errorf("view %q requires FROM", name)
	}
	from += 5
	projections, err := splitTopLevel(t[5:from])
	if err != nil {
		return "", err
	}
	aliases := make(map[string][]column)
	first, _, next, err := tr.viewRelation(t, from+1, aliases)
	if err != nil {
		return "", err
	}
	var joins []string
	for next < len(t) {
		joinType := ""
		switch {
		case starts(t[next:], "JOIN"):
			joinType = "JOIN"
			next++
		case starts(t[next:], "LEFT", "JOIN"):
			joinType = "LEFT JOIN"
			next += 2
		default:
			return "", fmt.Errorf("unsupported view clause %q", render(t[next:]))
		}
		relation, joinedAlias, after, err := tr.viewRelation(t, next, aliases)
		if err != nil {
			return "", err
		}
		if after >= len(t) || !t[after].is("ON") {
			return "", fmt.Errorf("unsupported view join condition %q", render(t[after:]))
		}
		next = after + 1
		var conditions []string
		connected := false
		for {
			if next+6 >= len(t) || !t[next+3].isPunct("=") {
				return "", fmt.Errorf("unsupported view join condition %q", render(t[next:]))
			}
			left, leftCol, err := viewColumn(t[next:next+3], aliases)
			if err != nil {
				return "", err
			}
			right, rightCol, err := viewColumn(t[next+4:next+7], aliases)
			if err != nil {
				return "", err
			}
			if leftCol.pgType != rightCol.pgType {
				return "", fmt.Errorf("view %q joins incompatible types %s and %s", name, leftCol.pgType, rightCol.pgType)
			}
			connected = connected || (t[next].name() == joinedAlias) != (t[next+4].name() == joinedAlias)
			conditions = append(conditions, left+" = "+right)
			next += 7
			if next >= len(t) || !t[next].is("AND") {
				break
			}
			next++
		}
		if !connected {
			return "", fmt.Errorf("view %q join does not connect relation %q", name, joinedAlias)
		}
		joins = append(joins, joinType+" "+relation+" ON "+strings.Join(conditions, " AND "))
	}
	var output []column
	var selectList []string
	seen := make(map[string]bool)
	for _, projection := range projections {
		if len(projection) != 3 && (len(projection) != 5 || !projection[3].is("AS") || projection[4].name() == "") {
			return "", fmt.Errorf("unsupported view projection %q", render(projection))
		}
		expression, col, err := viewColumn(projection[:3], aliases)
		if err != nil {
			return "", err
		}
		if len(projection) == 5 {
			col.name = projection[4].name()
			expression += " AS " + quoteIdent(col.name)
		}
		if len(col.name) > 63 || seen[col.name] {
			return "", fmt.Errorf("duplicate or oversized view column %q", col.name)
		}
		seen[col.name] = true
		output = append(output, col)
		selectList = append(selectList, expression)
	}
	tr.views[name] = output
	return "CREATE VIEW " + quoteIdent(name) + " AS SELECT " + strings.Join(selectList, ", ") +
		" FROM " + first + " " + strings.Join(joins, " "), nil
}

func (tr *translator) viewRelation(t []token, pos int, aliases map[string][]column) (string, string, int, error) {
	if pos >= len(t) || t[pos].name() == "" {
		return "", "", pos, fmt.Errorf("view requires a relation")
	}
	name := t[pos].name()
	cols, ok := tr.tables[name]
	if !ok {
		cols, ok = tr.views[name]
	}
	if !ok {
		return "", "", pos, fmt.Errorf("view references unknown or forward relation %q", name)
	}
	pos++
	alias := name
	if pos < len(t) && t[pos].is("AS") {
		if pos+1 >= len(t) || t[pos+1].name() == "" {
			return "", "", pos, fmt.Errorf("invalid view relation alias")
		}
		alias = t[pos+1].name()
		pos += 2
	}
	if len(alias) > 63 || aliases[alias] != nil {
		return "", "", pos, fmt.Errorf("duplicate or oversized view alias %q", alias)
	}
	aliases[alias] = cols
	return quoteIdent(name) + " AS " + quoteIdent(alias), alias, pos, nil
}

func viewColumn(t []token, aliases map[string][]column) (string, column, error) {
	if len(t) != 3 || t[0].name() == "" || !t[1].isPunct(".") || t[2].name() == "" {
		return "", column{}, fmt.Errorf("unsupported view column %q", render(t))
	}
	alias, name := t[0].name(), t[2].name()
	cols, ok := aliases[alias]
	if !ok {
		return "", column{}, fmt.Errorf("view references unknown alias %q", alias)
	}
	index := slices.IndexFunc(cols, func(col column) bool { return col.name == name })
	if index < 0 {
		return "", column{}, fmt.Errorf("view references unknown column %q.%q", alias, name)
	}
	return quoteIdent(alias) + "." + quoteIdent(name), cols[index], nil
}
