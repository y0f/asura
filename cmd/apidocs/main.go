// Command apidocs writes the documentation site's API reference and OpenAPI
// document. Run it from the repository root before building the site.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/y0f/asura/v4/internal/apidocs"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "apidocs:", err)
		os.Exit(1)
	}
}

func run() error {
	files, err := apidocs.SiteFiles()
	if err != nil {
		return err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join("docs", filepath.FromSlash(name)), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}
