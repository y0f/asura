package views

import (
	"maps"
	"slices"
	"testing"

	"github.com/y0f/asura/v4/internal/assertion"
)

func TestConditionTypesMatchTheOperators(t *testing.T) {
	var offered []string
	for _, kind := range conditionTypes {
		offered = append(offered, kind.Value)
	}
	slices.Sort(offered)
	if known := slices.Sorted(maps.Keys(assertion.Operators)); !slices.Equal(offered, known) {
		t.Errorf("the form offers %q, conditions can be %q", offered, known)
	}
}
