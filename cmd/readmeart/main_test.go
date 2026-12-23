package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/validate"
)

func TestCommittedPicturesAreCurrent(t *testing.T) {
	if err := run("../..", true); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeStatesTheCurrentCounts(t *testing.T) {
	channels, err := countChannels()
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, claim := range []string{
		fmt.Sprintf("[%d types]", len(validate.ValidMonitorTypes)),
		fmt.Sprintf("[%d channels]", channels),
	} {
		if !strings.Contains(string(readme), claim) {
			t.Errorf("README.md does not say %s", claim)
		}
	}
}

func TestCheckReportsStalePictures(t *testing.T) {
	root := t.TempDir()
	if err := run(root, true); err == nil {
		t.Fatal("missing pictures passed the check")
	}
	if err := run(root, false); err != nil {
		t.Fatal(err)
	}
	if err := run(root, true); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, outputDir, "benchmark.svg")
	if err := os.WriteFile(file, []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(root, true); err == nil || !strings.Contains(err.Error(), "stale pictures: benchmark.svg;") {
		t.Fatalf("got %v, want benchmark.svg reported as stale", err)
	}
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != "edited" {
		t.Fatal("check changed a picture")
	}
}

func TestPicturesAreWellFormed(t *testing.T) {
	files, err := drawAll()
	if err != nil {
		t.Fatal(err)
	}
	for name, svg := range files {
		decoder := xml.NewDecoder(bytes.NewReader(svg))
		for {
			_, err := decoder.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
}

func TestBenchmarkHasOneThousandSquaresBeforeTheFade(t *testing.T) {
	fullColumn := func(column int) bool {
		for row := range squareRows {
			if !inked(column, row, squareColumns, squareFade) {
				return false
			}
		}
		return true
	}
	full := 0
	for full < squareColumns && fullColumn(full) {
		full++
	}
	if squares := full * squareRows; squares != 1000 {
		t.Fatalf("%d squares in the full columns, want 1000", squares)
	}
}

func TestEveryCheckTypeNeedsOneGroup(t *testing.T) {
	valid := map[string]bool{"http": true, "dns": true}
	for _, tc := range []struct {
		name, want string
		types      []string
	}{
		{"complete", "", []string{"http", "dns"}},
		{"new type", "add to a group in cmd/readmeart: dns", []string{"http"}},
		{"removed type", `"tcp"`, []string{"http", "dns", "tcp"}},
		{"repeated type", `"http"`, []string{"http", "dns", "http"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateGroups([]checkGroup{{"All", tc.types}}, valid)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestUnknownCharacterIsAnError(t *testing.T) {
	faces, err := loadFaces()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := faces["regular"].shape("snmp_v3"); err == nil {
		t.Fatal("a character without an outline was accepted")
	}
}
