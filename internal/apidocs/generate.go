package apidocs

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
)

//go:embed page.tmpl
var pageTemplate string

const siteURL = "https://y0f.github.io/asura/"

// SiteFiles renders the documentation site's generated files, by path.
func SiteFiles() (map[string][]byte, error) {
	spec, err := Load()
	if err != nil {
		return nil, err
	}
	document, err := spec.JSON()
	if err != nil {
		return nil, err
	}
	reference, err := spec.Render(Target{SpecURL: "assets/openapi.json"})
	if err != nil {
		return nil, err
	}
	if bytes.Contains(reference, []byte("{{")) || bytes.Contains(reference, []byte("{%")) {
		return nil, fmt.Errorf("Jekyll would evaluate Liquid syntax in the API reference")
	}
	return map[string][]byte{
		"_includes/api-reference.html": reference,
		"assets/openapi.json":          document,
	}, nil
}

type serverFiles struct {
	page, document []byte
}

func renderServerFiles() (serverFiles, error) {
	spec, err := Load()
	if err != nil {
		return serverFiles{}, err
	}
	document, err := spec.JSON()
	if err != nil {
		return serverFiles{}, err
	}
	reference, err := spec.Render(Target{Live: true, GuideURL: siteURL, SpecURL: "v1/openapi.json"})
	if err != nil {
		return serverFiles{}, err
	}
	tmpl, err := template.New("page").Parse(pageTemplate)
	if err != nil {
		return serverFiles{}, err
	}
	var page bytes.Buffer
	if err := tmpl.Execute(&page, template.HTML(reference)); err != nil {
		return serverFiles{}, err
	}
	return serverFiles{page.Bytes(), document}, nil
}
