// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"slices"
)

type position struct {
	patch, idx int
}

func (p position) after(q position) bool {
	if p.patch != q.patch {
		return p.patch > q.patch
	}
	return p.idx > q.idx
}

type foreignKey struct {
	table, target string
	cols          []string
	targetCols    []string
}

type tableDef struct {
	pos        position
	columns    []string
	primaryKey []string
	keys       [][]string
	fks        []foreignKey
}

type indexDef struct {
	pos   position
	table string
	cols  []string
}

func parseTableDef(stmt statement, pos position) (*tableDef, error) {
	body := stmt.body
	nameIdx := createdNameIndex(body)
	open := nextSignificant(body, nameIdx+1)
	if nameIdx < 0 || open >= len(body) || !body[open].isPunct("(") {
		return nil, fmt.Errorf("unsupported CREATE TABLE form")
	}
	closeIdx, err := matchParen(body, open)
	if err != nil {
		return nil, err
	}
	def := &tableDef{pos: pos}
	table := body[nameIdx].name()
	for _, item := range splitTopLevel(body[open+1 : closeIdx]) {
		item = trimTrivia(item)
		sig := significantIndexes(item)
		if len(sig) == 0 {
			continue
		}
		first := item[sig[0]]
		k := 0
		if first.is("CONSTRAINT") {
			if len(sig) < 3 {
				return nil, fmt.Errorf("table %s: incomplete constraint", table)
			}
			k = 2
		}
		switch kw := item[sig[k]]; {
		case kw.is("FOREIGN"):
			fk, err := parseForeignKey(item, sig[k:])
			if err != nil {
				return nil, fmt.Errorf("table %s: %w", table, err)
			}
			fk.table = table
			def.fks = append(def.fks, fk)
		case kw.is("PRIMARY"), kw.is("UNIQUE"):
			for _, s := range sig[k:] {
				if !item[s].isPunct("(") {
					continue
				}
				end, err := matchParen(item, s)
				if err != nil {
					return nil, err
				}
				cols := columnNames(item[s+1 : end])
				def.keys = append(def.keys, cols)
				if kw.is("PRIMARY") {
					def.primaryKey = cols
				}
				break
			}
		case kw.is("CHECK"):
		default:
			def.columns = append(def.columns, first.name())
			if hasKeyword(item, "PRIMARY") || hasKeyword(item, "UNIQUE") {
				def.keys = append(def.keys, []string{first.name()})
				if hasKeyword(item, "PRIMARY") {
					def.primaryKey = []string{first.name()}
				}
			}
			if hasKeyword(item, "REFERENCES") {
				fk, err := parseForeignKey(item, sig)
				if err != nil {
					return nil, fmt.Errorf("table %s: %w", table, err)
				}
				fk.table, fk.cols = table, []string{first.name()}
				def.fks = append(def.fks, fk)
			}
		}
	}
	return def, nil
}

func parseForeignKey(item []token, sig []int) (foreignKey, error) {
	var fk foreignKey
	for k, s := range sig {
		if item[s].is("FOREIGN") && k+2 < len(sig) && item[sig[k+2]].isPunct("(") {
			end, err := matchParen(item, sig[k+2])
			if err != nil {
				return fk, err
			}
			fk.cols = columnNames(item[sig[k+2]+1 : end])
		}
		if !item[s].is("REFERENCES") || k+1 >= len(sig) {
			continue
		}
		fk.target = item[sig[k+1]].name()
		if k+2 < len(sig) && item[sig[k+2]].isPunct("(") {
			end, err := matchParen(item, sig[k+2])
			if err != nil {
				return fk, err
			}
			fk.targetCols = columnNames(item[sig[k+2]+1 : end])
		}
		if fk.target == "" {
			break
		}
		return fk, nil
	}
	return fk, fmt.Errorf("unsupported foreign key: %s", render(item))
}

func columnNames(toks []token) []string {
	var names []string
	for _, part := range splitTopLevel(toks) {
		part = trimTrivia(part)
		if len(part) > 0 {
			names = append(names, part[0].name())
		}
	}
	return names
}

// parseUniqueIndex accepts only non-partial indexes over plain columns.
func parseUniqueIndex(stmt statement, pos position) (indexDef, bool) {
	if kw := stmt.keywords(2); len(kw) < 2 || !kw[1].is("UNIQUE") {
		return indexDef{}, false
	}
	if hasKeyword(stmt.body, "WHERE") {
		return indexDef{}, false
	}
	sig := significantIndexes(stmt.body)
	for k, s := range sig {
		if !stmt.body[s].is("ON") || k+2 >= len(sig) || !stmt.body[sig[k+2]].isPunct("(") {
			continue
		}
		end, err := matchParen(stmt.body, sig[k+2])
		if err != nil {
			return indexDef{}, false
		}
		var cols []string
		for _, part := range splitTopLevel(stmt.body[sig[k+2]+1 : end]) {
			tokens := significantIndexes(part)
			if len(tokens) < 1 || len(tokens) > 2 || part[tokens[0]].name() == "" {
				return indexDef{}, false
			}
			if len(tokens) == 2 && !part[tokens[1]].is("ASC") && !part[tokens[1]].is("DESC") {
				return indexDef{}, false
			}
			cols = append(cols, part[tokens[0]].name())
		}
		return indexDef{pos: pos, table: stmt.body[sig[k+1]].name(), cols: cols}, true
	}
	return indexDef{}, false
}

func sameColumns(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// viewSources excludes CTE names while retaining their underlying sources.
func viewSources(body []token) []string {
	sig := significantIndexes(body)
	ctes := make(map[string]bool)
	for k := 0; k+2 < len(sig); k++ {
		if body[sig[k+1]].is("AS") && body[sig[k+2]].isPunct("(") && body[sig[k]].name() != "" {
			ctes[body[sig[k]].name()] = true
		}
	}
	var (
		sources  []string
		seen     = make(map[string]bool)
		fromList = make(map[int]bool)
		depth    int
	)
	add := func(k int) {
		if k >= len(sig) {
			return
		}
		name := body[sig[k]].name()
		if name == "" || ctes[name] || seen[name] {
			return
		}
		seen[name] = true
		sources = append(sources, name)
	}
	for k, s := range sig {
		t := body[s]
		switch {
		case t.isPunct("("):
			depth++
		case t.isPunct(")"):
			delete(fromList, depth)
			depth--
		case t.is("FROM"):
			fromList[depth] = true
			add(k + 1)
		case t.is("JOIN"):
			add(k + 1)
		case t.isPunct(",") && fromList[depth]:
			add(k + 1)
		case isAnyKeyword(t, fromListEnd):
			delete(fromList, depth)
		}
	}
	return sources
}

var fromListEnd = []string{
	"WHERE", "GROUP", "ORDER", "LIMIT", "HAVING", "UNION", "EXCEPT",
	"INTERSECT", "WINDOW", "JOIN", "ON", "LEFT", "RIGHT", "INNER", "CROSS",
	"FULL", "NATURAL", "RETURNING", "INTO", "SET", "END", "THEN", "ELSE",
}
