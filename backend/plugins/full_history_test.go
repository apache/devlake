/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package plugins

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// fullHistoryListFile lists every Go subtask that processes the whole history of its scope on every run.
const fullHistoryListFile = "full_history_subtasks.txt"

// fullHistoryHelpers are the pluginhelper/api constructors whose subtasks read every input row of the scope
// on every run, however little changed since the last one. Their incremental counterparts are
// NewStatefulApiExtractor and NewStatefulDataConverter.
var fullHistoryHelpers = map[string]bool{
	"NewApiExtractor":  true,
	"NewDataConverter": true,
	"NewDataEnricher":  true,
}

// fullHistoryBaselineEntries is the number of "baseline" entries in fullHistoryListFile. The bucket is
// closed: a new full-history subtask has to be reviewed and listed as small or debt, so the test fails
// when there are more baseline entries than this, and asks for this number to be lowered when an
// entry was reviewed or removed, so that it only ever shrinks.
const fullHistoryBaselineEntries = 293

// fullHistoryCategories are the allowed values of the second column of fullHistoryListFile.
var fullHistoryCategories = map[string]string{
	"small":    "reviewed: the input stays small however old the scope gets (metadata, users, boards, ...)",
	"debt":     "reviewed: the input grows with the history of the scope; should become incremental",
	"baseline": "existed when this check was introduced and has not been reviewed yet",
}

// TestNoNewFullHistorySubtasks keeps the time a pipeline takes proportional to what changed since its last run.
//
// A subtask built on NewApiExtractor, NewDataConverter or NewDataEnricher reads all raw or tool layer rows of its
// scope on every run. On a scope with years of history that is the difference between seconds and hours per
// pipeline, and the cost grows with every run. This test fails when such a subtask is added without being
// listed in full_history_subtasks.txt, and when a listed subtask no longer needs to be listed, so that the
// list only ever shrinks.
//
// It is a static check: subtasks that loop over a dal cursor by hand are not detected.
func TestNoNewFullHistorySubtasks(t *testing.T) {
	found, err := findFullHistorySubtasks(".")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := readFullHistoryList(fullHistoryListFile)
	if err != nil {
		t.Fatal(err)
	}

	var unlisted, stale []string
	for key, where := range found {
		if _, ok := listed[key]; !ok {
			unlisted = append(unlisted, fmt.Sprintf("%s\t(%s)", key, where))
		}
	}
	for key := range listed {
		if _, ok := found[key]; !ok {
			stale = append(stale, key)
		}
	}
	sort.Strings(unlisted)
	sort.Strings(stale)

	if len(unlisted) > 0 {
		t.Errorf(`%d subtask(s) re-process the whole history of their scope on every run:

	%s

Please build them on api.NewStatefulApiExtractor or api.NewStatefulDataConverter so that a run only processes
the rows that changed since the previous run. If the input of the subtask stays small however old the scope gets,
add it to plugins/%s as "small <plugin>/<subtask name>  # reason" instead ("baseline" is closed to new entries).`,
			len(unlisted), strings.Join(unlisted, "\n\t"), fullHistoryListFile)
	}
	if len(stale) > 0 {
		t.Errorf(`%d entr(y/ies) of plugins/%s no longer match a full-history subtask (made incremental, renamed or removed). Please delete these lines:

	%s`, len(stale), fullHistoryListFile, strings.Join(stale, "\n\t"))
	}

	counts := map[string]int{}
	for _, category := range listed {
		counts[category]++
	}
	switch {
	case counts["baseline"] > fullHistoryBaselineEntries:
		t.Errorf(`plugins/%s has %d "baseline" entries, at most %d are allowed: baseline is closed.
Please review the new entries and list them as "small" (the input stays small however old the scope gets) or
"debt" (it grows with the history of the scope), or build the subtasks on api.NewStatefulApiExtractor or
api.NewStatefulDataConverter.`, fullHistoryListFile, counts["baseline"], fullHistoryBaselineEntries)
	case counts["baseline"] < fullHistoryBaselineEntries:
		t.Errorf(`plugins/%s has %d "baseline" entries: please lower fullHistoryBaselineEntries in %s from %d to %d.`,
			fullHistoryListFile, counts["baseline"], "full_history_test.go", fullHistoryBaselineEntries, counts["baseline"])
	}
	t.Logf("full-history subtasks: %d small, %d debt, %d baseline (not reviewed yet)", counts["small"], counts["debt"], counts["baseline"])
}

// findFullHistorySubtasks returns "<plugin>/<subtask name>" -> "file:line" for every function in the Go plugins below
// root that constructs one of fullHistoryHelpers. Functions that are a subtask's EntryPoint are reported by the
// subtask's name, other functions (shared helpers) by their own name.
func findFullHistorySubtasks(root string) (map[string]string, error) {
	type funcRef struct{ plugin, name string }
	subtaskNames := map[funcRef]string{}
	callers := map[funcRef]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "e2e" || d.Name() == "testdata" || d.Name() == "python" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		plugin := strings.Split(filepath.ToSlash(path), "/")[0]
		if plugin == path { // files directly in plugins/
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Body == nil || decl.Recv != nil {
					continue
				}
				ast.Inspect(decl.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if fullHistoryHelpers[calleeName(call.Fun)] {
						ref := funcRef{plugin, decl.Name.Name}
						if _, seen := callers[ref]; !seen {
							callers[ref] = fmt.Sprintf("%s:%d", filepath.ToSlash(path), fset.Position(call.Pos()).Line)
						}
					}
					return true
				})
			case *ast.GenDecl:
				ast.Inspect(decl, func(n ast.Node) bool {
					lit, ok := n.(*ast.CompositeLit)
					if !ok || calleeName(lit.Type) != "SubTaskMeta" {
						return true
					}
					var name, entryPoint string
					for _, elt := range lit.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						switch calleeName(kv.Key) {
						case "Name":
							if s, ok := kv.Value.(*ast.BasicLit); ok {
								name, _ = strconv.Unquote(s.Value)
							}
						case "EntryPoint":
							entryPoint = calleeName(kv.Value)
						}
					}
					if name != "" && entryPoint != "" {
						subtaskNames[funcRef{plugin, entryPoint}] = name
					}
					return false
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	for ref, where := range callers {
		name := ref.name
		if subtask, ok := subtaskNames[ref]; ok {
			name = subtask
		}
		result[ref.plugin+"/"+name] = where
	}
	return result, nil
}

// calleeName returns the bare identifier of expressions like foo, pkg.Foo, pkg.Foo[T] and pkg.Foo[T, U].
func calleeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.IndexExpr:
		return calleeName(e.X)
	case *ast.IndexListExpr:
		return calleeName(e.X)
	}
	return ""
}

// readFullHistoryList parses lines of the form "<category> <plugin>/<subtask name> [# comment]". Subtask names may
// contain spaces.
func readFullHistoryList(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	listed := map[string]string{}
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		category, key, ok := strings.Cut(line, " ")
		key = strings.TrimSpace(key)
		if !ok || !strings.Contains(key, "/") {
			return nil, fmt.Errorf("%s:%d: want \"<category> <plugin>/<subtask name>\", got %q", path, lineNo, scanner.Text())
		}
		if _, ok := fullHistoryCategories[category]; !ok {
			return nil, fmt.Errorf("%s:%d: unknown category %q, want one of small, debt, baseline", path, lineNo, category)
		}
		if _, dup := listed[key]; dup {
			return nil, fmt.Errorf("%s:%d: %s is listed twice", path, lineNo, key)
		}
		listed[key] = category
	}
	return listed, scanner.Err()
}
