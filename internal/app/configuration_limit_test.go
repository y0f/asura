package app

import (
	"io"
	"strings"
	"testing"
)

func TestConfigurationByteLimitIsEnforcedBeforeParsing(t *testing.T) {
	// A reader producing only whitespace avoids constructing a giant JSON
	// object while still exercising the actual read boundary.
	reader := io.LimitReader(configurationWhitespace{}, MaxConfigurationBytes+1)
	if _, err := decodeConfiguration(reader); err == nil || !strings.Contains(err.Error(), "32 MiB") {
		t.Fatalf("oversized upload accepted: %v", err)
	}
}

type configurationWhitespace struct{}

func (configurationWhitespace) Read(buffer []byte) (int, error) {
	for i := range buffer {
		buffer[i] = ' '
	}
	return len(buffer), nil
}
