package config

import "testing"

func TestExpandEnv(t *testing.T) {
	t.Setenv("ASURA_TEST_VALUE", "expanded")
	for input, want := range map[string]string{
		"${ASURA_TEST_VALUE}":       "expanded",
		"a-$ASURA_TEST_VALUE-b":     "a-expanded-b",
		"${ASURA_TEST_UNSET}":       "",
		"pa$ASURA_TEST_UNSET":       "pa$ASURA_TEST_UNSET",
		"$2b$12$abcdefghijk":        "$2b$12$abcdefghijk",
		"cost $5, 100%$":            "cost $5, 100%$",
		"$$ASURA_TEST_VALUE":        "$ASURA_TEST_VALUE",
		"$${ASURA_TEST_VALUE}":      "${ASURA_TEST_VALUE}",
		"${ASURA_TEST_VALUE:-none}": "${ASURA_TEST_VALUE:-none}",
	} {
		if got := expandEnv(input); got != want {
			t.Errorf("expandEnv(%q) = %q, want %q", input, got, want)
		}
	}
}
