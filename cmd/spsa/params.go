package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ehrlich-b/ngn/engine"
)

type boxBounds struct{ min, max int }

type boxFlags map[string]boxBounds

func (b *boxFlags) String() string { return fmt.Sprint(*b) }

func (b *boxFlags) Set(value string) error {
	name, bounds, hasName := strings.Cut(value, "=")
	lower, upper, hasBounds := strings.Cut(bounds, ":")
	name = strings.TrimSpace(name)
	minimum, minErr := strconv.Atoi(strings.TrimSpace(lower))
	maximum, maxErr := strconv.Atoi(strings.TrimSpace(upper))
	if !hasName || !hasBounds || name == "" || minErr != nil || maxErr != nil {
		return fmt.Errorf("use -box NAME=MIN:MAX with integer bounds")
	}
	if _, exists := (*b)[name]; exists {
		return fmt.Errorf("duplicate -box for %s; supply one box per parameter", name)
	}
	if minimum > maximum {
		return fmt.Errorf("-box %s requires MIN <= MAX", name)
	}
	if *b == nil {
		*b = make(boxFlags)
	}
	(*b)[name] = boxBounds{minimum, maximum}
	return nil
}

// tuningParams rejects ranges too coarse for continuous SPSA perturbations.
// Discrete flags remain fixed engine options and need separate A/B tests.
func tuningParams(registry []engine.TunableParam, names string, boxes boxFlags) ([]*pvar, error) {
	selected := make(map[string]bool)
	if names != "" {
		for _, name := range strings.Split(names, ",") {
			name = strings.TrimSpace(name)
			if name == "" || selected[name] {
				return nil, fmt.Errorf("empty or duplicate parameter %q in -params", name)
			}
			selected[name] = true
		}
	}
	for name := range boxes {
		if !slices.ContainsFunc(registry, func(tp engine.TunableParam) bool { return tp.Name == name }) {
			return nil, fmt.Errorf("-box %s is unknown; use a name from the search parameter registry", name)
		}
		if names != "" && !selected[name] {
			return nil, fmt.Errorf("-box %s requires selecting %s in -params", name, name)
		}
	}

	var params []*pvar
	for _, tp := range registry {
		if names != "" && !selected[tp.Name] {
			continue
		}
		if tp.Max < tp.Min || float64(tp.Max)-float64(tp.Min) < 20 {
			return nil, fmt.Errorf("parameter %s range [%d,%d] has fewer than 20 steps; use -params to select wider ranges and test discrete options separately", tp.Name, tp.Min, tp.Max)
		}
		minimum, maximum := tp.Min, tp.Max
		if box, ok := boxes[tp.Name]; ok {
			minimum, maximum = box.min, box.max
			switch {
			case minimum < tp.Min || maximum > tp.Max:
				return nil, fmt.Errorf("-box %s must stay within registry range [%d,%d]", tp.Name, tp.Min, tp.Max)
			case tp.Def < minimum || tp.Def > maximum:
				return nil, fmt.Errorf("-box %s must contain the registry default %d", tp.Name, tp.Def)
			case float64(maximum)-float64(minimum) < 20:
				return nil, fmt.Errorf("-box %s has fewer than 20 steps; widen the bounds", tp.Name)
			}
		}
		params = append(params, &pvar{name: tp.Name, theta: float64(tp.Def), min: float64(minimum), max: float64(maximum)})
		delete(selected, tp.Name)
	}
	if len(selected) != 0 {
		return nil, fmt.Errorf("unknown parameter in -params: %s", names)
	}
	if len(params) == 0 {
		return nil, fmt.Errorf("no tunable params selected")
	}
	return params, nil
}
