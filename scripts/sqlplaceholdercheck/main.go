// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// sqlplaceholdercheck checks statically visible raw SQL at Go call sites.
// It is a sanity check, not a substitute for testing against the database.
// Dynamic query expressions and indirect callers may be missed. For an
// intentional exception, place "// sqlplaceholdercheck:ignore <reason>"
// immediately before the call.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var statementStart = regexp.MustCompile(`(?i)^\s*(select|insert|update|delete|replace|with|pragma|create|alter|drop|explain)\b`)

func main() {
	paths := os.Args[1:]
	if len(paths) == 0 {
		paths = []string{"."}
	}
	found := false
	for _, root := range paths {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if path != root && (strings.HasPrefix(entry.Name(), ".") ||
					entry.Name() == "_deps" || entry.Name() == "vendor") {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".go" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			findings, err := checkFile(path, data)
			if err != nil {
				return err
			}
			for _, finding := range findings {
				fmt.Println(finding)
				found = true
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	if found {
		os.Exit(1)
	}
}

func checkFile(path string, data []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, data, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	sqlairNames := make(map[string]bool)
	for _, imp := range file.Imports {
		name, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if name == "github.com/canonical/sqlair" {
			alias := "sqlair"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			sqlairNames[alias] = true
		}
	}
	lines := strings.Split(string(data), "\n")
	var findings []string
	assignments := make(map[*ast.Object]int)
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, expr := range node.Lhs {
				if id, ok := expr.(*ast.Ident); ok && id.Obj != nil {
					assignments[id.Obj]++
				}
			}
		case *ast.ValueSpec:
			if len(node.Values) != 0 {
				for _, id := range node.Names {
					if id.Obj != nil {
						assignments[id.Obj]++
					}
				}
			}
		case *ast.IncDecStmt:
			if id, ok := node.X.(*ast.Ident); ok && id.Obj != nil {
				assignments[id.Obj]++
			}
		}
		return true
	})
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if receiver, ok := sel.X.(*ast.Ident); ok && sqlairNames[receiver.Name] {
				return true
			}
		}
		for _, arg := range call.Args {
			query, ok := staticString(arg, assignments, make(map[*ast.Object]bool))
			if !ok || !isStatement(query) {
				continue
			}
			line := fset.Position(call.Pos()).Line
			if ignored(lines, line) {
				continue
			}
			for _, message := range checkSQL(query) {
				findings = append(findings, fmt.Sprintf("%s: %s", fset.Position(arg.Pos()), message))
			}
		}
		return true
	})
	return findings, nil
}

func ignored(lines []string, line int) bool {
	if line < 2 {
		return false
	}
	text := strings.TrimSpace(lines[line-2])
	const prefix = "// sqlplaceholdercheck:ignore "
	return strings.HasPrefix(text, prefix) && strings.TrimSpace(strings.TrimPrefix(text, prefix)) != ""
}

func isStatement(query string) bool {
	for {
		query = strings.TrimSpace(query)
		switch {
		case strings.HasPrefix(query, "--"):
			if end := strings.IndexByte(query, '\n'); end >= 0 {
				query = query[end+1:]
			} else {
				return false
			}
		case strings.HasPrefix(query, "/*"):
			if end := strings.Index(query[2:], "*/"); end >= 0 {
				query = query[end+4:]
			} else {
				return false
			}
		default:
			return statementStart.MatchString(query)
		}
	}
}

func staticString(expr ast.Expr, assignments map[*ast.Object]int, visiting map[*ast.Object]bool) (string, bool) {
	switch expr := expr.(type) {
	case *ast.BasicLit:
		if expr.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(expr.Value)
		return value, err == nil
	case *ast.BinaryExpr:
		if expr.Op != token.ADD {
			return "", false
		}
		left, leftOK := staticString(expr.X, assignments, visiting)
		right, rightOK := staticString(expr.Y, assignments, visiting)
		return left + right, leftOK && rightOK
	case *ast.ParenExpr:
		return staticString(expr.X, assignments, visiting)
	case *ast.Ident:
		obj := expr.Obj
		if obj == nil || assignments[obj] != 1 || visiting[obj] {
			return "", false
		}
		visiting[obj] = true
		defer delete(visiting, obj)
		switch decl := obj.Decl.(type) {
		case *ast.AssignStmt:
			if len(decl.Lhs) == len(decl.Rhs) {
				for i, lhs := range decl.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Obj == obj {
						return staticString(decl.Rhs[i], assignments, visiting)
					}
				}
			}
		case *ast.ValueSpec:
			if len(decl.Names) == len(decl.Values) {
				for i, id := range decl.Names {
					if id.Obj == obj {
						return staticString(decl.Values[i], assignments, visiting)
					}
				}
			}
		}
		return "", false
	default:
		return "", false
	}
}

func checkSQL(query string) []string {
	var findings []string
	seen := make(map[string]bool)
	next := 1
	for i := 0; i < len(query); i++ {
		switch query[i] {
		case '\'', '"', '`', '[':
			quote := query[i]
			if quote == '[' {
				quote = ']'
			}
			for i++; i < len(query); i++ {
				if query[i] == quote {
					if quote != ']' && i+1 < len(query) && query[i+1] == quote {
						i++
						continue
					}
					break
				}
			}
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				i += 2
				for i < len(query) && query[i] != '\n' {
					i++
				}
			}
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				i += 2
				for i+1 < len(query) && !(query[i] == '*' && query[i+1] == '/') {
					i++
				}
				i++
			}
		case '?':
			findings = append(findings, "anonymous SQL placeholder; use first-appearance-ordered $N")
		case '$':
			end := i + 1
			for end < len(query) && query[end] >= '0' && query[end] <= '9' {
				end++
			}
			if end == i+1 {
				continue
			}
			name := query[i:end]
			if !seen[name] {
				want := fmt.Sprintf("$%d", next)
				if name != want {
					findings = append(findings, fmt.Sprintf("first appearance of %s; expected %s", name, want))
				}
				seen[name] = true
				next++
			}
			i = end - 1
		}
	}
	return findings
}
