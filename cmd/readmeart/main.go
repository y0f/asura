// Command readmeart draws the pictures in README.md. Check types and counts
// come from the code, so a picture cannot show something Asura does not have.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const outputDir = "assets/readme"

func main() {
	check := flag.Bool("check", false, "fail if the pictures are stale")
	flag.Parse()
	if err := run(".", *check); err != nil {
		fmt.Fprintln(os.Stderr, "readmeart:", err)
		os.Exit(1)
	}
}

func run(root string, check bool) error {
	files, err := drawAll()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, outputDir)
	if check {
		return checkFiles(dir, files)
	}
	return writeFiles(dir, files)
}

func writeFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, svg := range files {
		if err := os.WriteFile(filepath.Join(dir, name), svg, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func checkFiles(dir string, files map[string][]byte) error {
	var stale []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		existing, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !bytes.Equal(existing, files[name]) {
			stale = append(stale, name)
		}
	}
	if len(stale) != 0 {
		return fmt.Errorf("stale pictures: %s; run go run ./cmd/readmeart and commit the result", strings.Join(stale, ", "))
	}
	return nil
}
