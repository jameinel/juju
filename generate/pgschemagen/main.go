// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	coreschema "github.com/juju/juju/core/database/schema"
	"github.com/juju/juju/domain/schema"
)

func main() {
	dqliteDir := flag.String("dqlite", "./dqlite", "directory of the dqlite schema")
	destDir := flag.String("dest", "./postgresql", "directory of the PostgreSQL schema")
	check := flag.Bool("check", false, "report out of date files instead of writing them")
	raw := flag.String("raw", "", "print the translation of `namespace/patch` without its override, and exit")
	flag.Parse()

	namespaces, err := loadNamespaces(*dqliteDir)
	if err == nil {
		if *raw != "" {
			err = printRaw(os.Stdout, namespaces, *raw)
		} else {
			err = run(namespaces, *destDir, *check)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pgschemagen:", err)
		os.Exit(1)
	}
}

// run generates all namespaces before writing or checking any file, so a
// translation failure leaves destDir unchanged.
func run(namespaces []namespace, destDir string, check bool) error {
	out := make(output)
	for _, ns := range namespaces {
		overrides, err := readOverrides(filepath.Join(destDir, ns.name, "overrides"))
		if err != nil {
			return err
		}
		files, err := generate(ns, overrides)
		if err != nil {
			return err
		}
		maps.Copy(out, files)
	}
	return syncOutput(destDir, out, check)
}

// printRaw prints a translated patch as an override's diff sees it.
func printRaw(w io.Writer, namespaces []namespace, target string) error {
	for _, ns := range namespaces {
		name, ok := strings.CutPrefix(target, ns.name+"/")
		if !ok {
			continue
		}
		patches, err := translate(ns)
		if err != nil {
			return err
		}
		for _, p := range patches {
			if p.name == name {
				_, err := io.WriteString(w, p.text)
				return err
			}
		}
	}
	return fmt.Errorf("no patch named %s", target)
}

// loadNamespaces returns the current dqlite schemas. The patches come from the
// schema constructors; the files in dqliteDir only provide their names.
func loadNamespaces(dqliteDir string) ([]namespace, error) {
	namespaces := []namespace{{name: "controller"}, {name: "model"}}
	for i, ddl := range []*coreschema.Schema{schema.ControllerDDL(), schema.ModelDDL()} {
		ns := &namespaces[i]
		for _, p := range ddl.Patches() {
			ns.patches = append(ns.patches, coreschema.Stmt(p))
		}
		var err error
		ns.sqlFiles, ns.postFiles, err = readSQLFiles(filepath.Join(dqliteDir, ns.name, "sql"))
		if err != nil {
			return nil, err
		}
	}
	return namespaces, nil
}
