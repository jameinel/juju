// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"fmt"
	"slices"
	"strings"
)

type dependencyObject struct {
	kind string
	pos  position
}

// validatePatches checks translated and overridden SQL without changing it.
// Positions include individual statements, not just patch boundaries.
func validatePatches(patches []patch) error {
	var (
		statements = make([][]statement, len(patches))
		objects    = make(map[string]dependencyObject)
		tables     = make(map[string]*tableDef)
		indexes    []indexDef
	)
	fail := func(pos position, err error) error {
		return fmt.Errorf("patch %s statement %d: %w", patches[pos.patch].name, pos.idx+1, err)
	}
	for p := range patches {
		toks, err := lex(patches[p].text)
		if err != nil {
			return fail(position{patch: p}, err)
		}
		statements[p] = splitStatements(toks, false)
		for i, stmt := range statements[p] {
			pos := position{patch: p, idx: i}
			for _, kind := range []string{"TABLE", "VIEW", "FUNCTION", "SEQUENCE"} {
				if !stmt.isCreate(kind) {
					continue
				}
				name := createdName(stmt)
				if _, exists := objects[name]; exists {
					return fail(pos, fmt.Errorf("duplicate %s %q", strings.ToLower(kind), name))
				}
				objects[name] = dependencyObject{kind: kind, pos: pos}
			}
			if stmt.isCreate("TABLE") {
				def, err := parseTableDef(stmt, pos)
				if err != nil {
					return fail(pos, err)
				}
				tables[createdName(stmt)] = def
			}
			if table, def, ok := addedColumn(stmt.body); ok {
				if tables[table] == nil {
					return fail(pos, fmt.Errorf("column added to %q, which is not defined earlier", table))
				}
				tables[table].columns = append(tables[table].columns, stmt.body[def].name())
			}
			if stmt.isCreate("INDEX") {
				if index, ok := parseUniqueIndex(stmt, pos); ok {
					indexes = append(indexes, index)
				}
			}
		}
	}
	require := func(pos position, owner, target string, kinds ...string) error {
		obj, exists := objects[target]
		if !exists {
			return fmt.Errorf("%s: dangling reference to %q", owner, target)
		}
		if !slices.Contains(kinds, obj.kind) {
			return fmt.Errorf("%s: %q is a %s, not %s", owner, target, obj.kind, strings.Join(kinds, "/"))
		}
		if obj.pos.after(pos) || obj.pos == pos {
			return fmt.Errorf("%s: dependency %q is not defined earlier (forward reference or cycle)", owner, target)
		}
		return nil
	}
	for p, stmts := range statements {
		for i, stmt := range stmts {
			pos := position{patch: p, idx: i}
			name := createdName(stmt)
			switch {
			case stmt.isCreate("TABLE"):
				for _, fk := range tables[name].fks {
					if err := validateForeignKey(fk, tables, indexes); err != nil {
						return fail(pos, err)
					}
				}
			case stmt.isCreate("VIEW"):
				for _, source := range viewSources(stmt.body) {
					if err := require(pos, "view "+name, source, "TABLE", "VIEW"); err != nil {
						return fail(pos, err)
					}
				}
			case stmt.isCreate("FUNCTION"):
				body, err := functionBody(stmt)
				if err != nil {
					return fail(pos, err)
				}
				for _, source := range functionSources(body) {
					if err := require(pos, "function "+name, source, "TABLE", "VIEW"); err != nil {
						return fail(pos, err)
					}
				}
				for k, tok := range body {
					next := nextSignificant(body, k+1)
					if tok.name() == "" || next >= len(body) || !body[next].isPunct("(") {
						continue
					}
					previous := prevSignificant(body, k)
					if previous >= 0 && (body[previous].is("INTO") || body[previous].is("FROM")) {
						continue
					}
					if slices.Contains(functionBuiltins, tok.name()) {
						continue
					}
					if err := require(pos, "function "+name, tok.name(), "FUNCTION"); err != nil {
						return fail(pos, err)
					}
				}
			case stmt.isCreate("TRIGGER"):
				for _, clause := range []string{"ON", "FUNCTION"} {
					target, err := nameAfter(stmt.body, clause)
					if err != nil {
						return fail(pos, fmt.Errorf("trigger %s: %w", name, err))
					}
					kinds := []string{"TABLE", "VIEW"}
					if clause == "FUNCTION" {
						kinds = []string{"FUNCTION"}
					}
					if err := require(pos, "trigger "+name, target, kinds...); err != nil {
						return fail(pos, err)
					}
				}
			case stmt.isCreate("INDEX"):
				target, err := nameAfter(stmt.body, "ON")
				if err != nil {
					return fail(pos, err)
				}
				if err := require(pos, "index "+name, target, "TABLE"); err != nil {
					return fail(pos, err)
				}
			case stmt.isCreate("SEQUENCE"):
				if hasKeyword(stmt.body, "OWNED") {
					target, err := nameAfter(stmt.body, "BY")
					if err != nil {
						return fail(pos, err)
					}
					if err := require(pos, "sequence "+name, target, "TABLE"); err != nil {
						return fail(pos, err)
					}
				}
			}
		}
	}
	return nil
}

// These are the SQL constructs and built-ins emitted in translated trigger
// bodies. Other calls must resolve to a function defined by an earlier patch.
var functionBuiltins = []string{
	"if", "exists", "in", "values", "not", "and", "or", "case", "cast", "conflict",
	"coalesce", "concat", "nullif", "now", "count", "min", "max", "greatest", "least",
	"abs", "length", "octet_length", "lower", "upper", "substr", "substring",
	"replace", "format", "to_char", "quote_ident", "current_schema",
	"pg_advisory_xact_lock", "hashtext", "hashtextextended",
	"pg_get_serial_sequence", "nextval", "setval",
}

func validateForeignKey(fk foreignKey, tables map[string]*tableDef, indexes []indexDef) error {
	owner, target := tables[fk.table], tables[fk.target]
	if target == nil {
		return fmt.Errorf("foreign key of %s: dangling reference to %q", fk.table, fk.target)
	}
	if target.pos.after(owner.pos) {
		return fmt.Errorf("foreign key of %s: dependency %q is not defined earlier (forward reference or cycle)", fk.table, fk.target)
	}
	cols := fk.targetCols
	if len(cols) == 0 {
		cols = target.primaryKey
	}
	if len(cols) == 0 || len(cols) != len(fk.cols) {
		return fmt.Errorf("foreign key of %s: missing or mismatched target key on %s", fk.table, fk.target)
	}
	for _, col := range fk.cols {
		if !slices.Contains(owner.columns, col) {
			return fmt.Errorf("foreign key of %s: missing source column %q", fk.table, col)
		}
	}
	for _, col := range cols {
		if !slices.Contains(target.columns, col) {
			return fmt.Errorf("foreign key of %s: missing target column %s.%s", fk.table, fk.target, col)
		}
	}
	for _, key := range target.keys {
		if sameColumns(key, cols) {
			return nil
		}
	}
	for _, index := range indexes {
		if index.table == fk.target && sameColumns(index.cols, cols) && !index.pos.after(owner.pos) {
			return nil
		}
	}
	return fmt.Errorf("foreign key of %s: no earlier unique key on %s (%s)",
		fk.table, fk.target, strings.Join(cols, ", "))
}

func functionBody(stmt statement) ([]token, error) {
	for _, tok := range stmt.body {
		if tok.kind != tokDollarString {
			continue
		}
		end := strings.Index(tok.text[1:], "$") + 2
		return lex(tok.text[end : len(tok.text)-end])
	}
	return nil, fmt.Errorf("function %s: expected a dollar-quoted body", createdName(stmt))
}

func functionSources(body []token) []string {
	sources := viewSources(body)
	sig := significantIndexes(body)
	for k, s := range sig {
		next := k + 1
		switch {
		case body[s].is("UPDATE"):
		case body[s].is("INSERT") && next < len(sig) && body[sig[next]].is("INTO"):
			next++
		default:
			continue
		}
		if next < len(sig) && body[sig[next]].name() != "" {
			sources = append(sources, body[sig[next]].name())
		}
	}
	return sources
}

func nameAfter(body []token, keyword string) (string, error) {
	for i, tok := range body {
		if !tok.is(keyword) {
			continue
		}
		next := nextSignificant(body, i+1)
		if next < len(body) && body[next].name() != "" {
			return body[next].name(), nil
		}
		break
	}
	return "", fmt.Errorf("missing identifier after %s", keyword)
}
