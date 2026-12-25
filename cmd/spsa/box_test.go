package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ehrlich-b/ngn/engine"
)

const boxTestSelection = "V2_CorrMinor,V2_RFPMul"

func boxTestParams(t *testing.T, values ...string) ([]*pvar, *pvar) {
	t.Helper()
	var boxes boxFlags
	for _, value := range values {
		if err := boxes.Set(value); err != nil {
			t.Fatal(err)
		}
	}
	params, err := tuningParams(engine.TunableSearchParams, boxTestSelection, boxes)
	if err != nil {
		t.Fatal(err)
	}
	configureSchedule(params, 1200, 120, .05)
	for _, p := range params {
		if p.name == "V2_CorrMinor" {
			if p.theta != 48 {
				t.Fatalf("initial theta = %g, want registry default 48", p.theta)
			}
			return params, p
		}
	}
	t.Fatal("missing V2_CorrMinor")
	return nil, nil
}

func TestBoxClamp(t *testing.T) {
	for _, tc := range []struct {
		name    string
		boxes   []string
		outside bool
	}{
		{"boxed", []string{"V2_CorrMinor=24:96"}, false},
		{"unboxed", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params, corr := boxTestParams(t, tc.boxes...)
			configureSchedule(params, 1200, 120, .2)
			index := 0
			for params[index] != corr {
				index++
			}
			var perturbations [][2]int
			rng, _ := newCampaignRNG(7)
			err := runCampaign(params, 1, 50, 120, rng, 1, 1, 1,
				func(plus, minus [][]int, _ []int) []float64 {
					a, b := plus[0][index], minus[0][index]
					perturbations = append(perturbations, [2]int{a, b})
					if a < b {
						return []float64{1}
					}
					return []float64{-1}
				}, func(int) error {
					if !tc.outside && (corr.theta < 24 || corr.theta > 96) {
						t.Fatalf("theta escaped box: %g", corr.theta)
					}
					return nil
				})
			if err != nil || len(perturbations) != 50 {
				t.Fatalf("batches=%d err=%v", len(perturbations), err)
			}
			outside := false
			for _, pair := range perturbations {
				for _, value := range pair {
					outside = outside || value < 24 || value > 96
				}
			}
			t.Logf("(plus, minus) = %v, final theta = %g", perturbations, corr.theta)
			if !tc.outside && corr.theta != 24 {
				t.Fatalf("expected downward updates to reach the lower clamp, got %g", corr.theta)
			}
			if outside != tc.outside {
				t.Fatalf("saw perturbation outside [24,96]: %t, want %t", outside, tc.outside)
			}
		})
	}
}

func TestBoxSize(t *testing.T) {
	params, boxed := boxTestParams(t, "V2_CorrMinor=24:96", "V2_RFPMul=10:100")
	for _, p := range params {
		if p.name == "V2_RFPMul" && (p.theta != 52 || p.min != 10 || p.max != 100) {
			t.Fatalf("second box changed the default or failed to apply: %+v", p)
		}
	}
	_, unboxed := boxTestParams(t)
	t.Logf("boxed cEnd = %g, unboxed cEnd = %g", boxed.cEnd, unboxed.cEnd)
	if boxed.cEnd != 3.6 || unboxed.cEnd != 51.2 {
		t.Fatal("unexpected perturbation sizes")
	}
}

func TestBoxResume(t *testing.T) {
	dir := t.TempDir()
	enginePath := filepath.Join(dir, "engine")
	if err := os.WriteFile(enginePath, []byte("synthetic engine identity"), 0o600); err != nil {
		t.Fatal(err)
	}
	makeFixture := func(box string) ([]*pvar, campaignRecipe) {
		t.Helper()
		params, _ := boxTestParams(t, box)
		recipe, err := makeRecipe(enginePath, [][]string{{"e2e4"}}, params,
			1200, 1, false, 10000, 100, defaultMaxMoves, .05, .1, 1, 7, false)
		if err != nil {
			t.Fatal(err)
		}
		return params, recipe
	}
	path := filepath.Join(dir, "history.jsonl")
	params, recipe := makeFixture("V2_CorrMinor=24:96")
	rng, source := newCampaignRNG(7)
	if err := runCampaign(params, 1, 1, 120, rng, 1, 1, 1,
		func(_, _ [][]int, _ []int) []float64 { return []float64{0} },
		func(iter int) error { return writeCheckpoint(path, iter, params, 50, recipe, source.draws) }); err != nil {
		t.Fatal(err)
	}
	params, same := makeFixture("V2_CorrMinor=24:96")
	saved, err := loadCheckpoint(path, params, same)
	if err != nil || saved.iter != 1 {
		t.Fatalf("same box: iter=%d err=%v", saved.iter, err)
	}
	params, changed := makeFixture("V2_CorrMinor=24:100")
	_, err = loadCheckpoint(path, params, changed)
	if err == nil || !strings.Contains(err.Error(), "recipe mismatch") {
		t.Fatalf("changed box: expected recipe mismatch, got %v", err)
	}
	t.Logf("same box resumed at iteration %d, changed box: %v", saved.iter, err)
}

func TestBoxRejections(t *testing.T) {
	for _, tc := range []struct {
		name, selection, message string
		boxes                    []string
	}{
		{"unselected", "V2_RFPMul", "requires selecting V2_CorrMinor in -params", []string{"V2_CorrMinor=24:96"}},
		{"unknown", "", "unknown", []string{"Missing=24:96"}},
		{"duplicate", boxTestSelection, "duplicate -box", []string{"V2_CorrMinor=24:96", "V2_CorrMinor=24:100"}},
		{"reversed", boxTestSelection, "MIN <= MAX", []string{"V2_CorrMinor=96:24"}},
		{"outside registry", boxTestSelection, "registry range", []string{"V2_CorrMinor=-1:96"}},
		{"excludes default", boxTestSelection, "registry default 48", []string{"V2_CorrMinor=49:96"}},
		{"too few steps", boxTestSelection, "fewer than 20 steps", []string{"V2_CorrMinor=40:59"}},
		{"malformed", boxTestSelection, "NAME=MIN:MAX", []string{"V2_CorrMinor=24:wide"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var boxes boxFlags
			var err error
			for _, value := range tc.boxes {
				if err = boxes.Set(value); err != nil {
					break
				}
			}
			if err == nil {
				_, err = tuningParams(engine.TunableSearchParams, tc.selection, boxes)
			}
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("wanted %q, got %v", tc.message, err)
			}
			t.Log(err)
		})
	}
}
