package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/ehrlich-b/ngn/engine"
	"github.com/ehrlich-b/ngn/internal/datagen"
	"github.com/ehrlich-b/ngn/internal/ngnp"
)

func TestSettingsReadback(t *testing.T) {
	s := datagen.Defaults()
	got := settingsReadback(s)
	if got.Generator != s || len(got.Search) != len(engine.TunableSearchParams) {
		t.Fatalf("incomplete readback: %+v", got)
	}
	for _, option := range engine.TunableSearchParams {
		if got.Search[option.Name] != *option.Ptr {
			t.Errorf("%s: got %d, want %d", option.Name, got.Search[option.Name], *option.Ptr)
		}
	}
}

func TestRescoreWhitePerspective(t *testing.T) {
	s := datagen.Defaults()
	s.Nodes, s.HashMB = 1000, 1
	for _, stm := range []string{"w", "b"} {
		t.Run(stm, func(t *testing.T) {
			pos, err := engine.ParseFEN("7k/8/8/8/8/8/4Q3/4K3 " + stm + " - - 0 1")
			if err != nil {
				t.Fatal(err)
			}
			record, err := ngnp.FromPosition(pos, 0, ngnp.Win, 20, 0)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := ngnp.Encode(record)
			if err != nil {
				t.Fatal(err)
			}
			var result bytes.Buffer
			if err := rescore(bytes.NewReader(raw[:]), &result, s); err != nil {
				t.Fatal(err)
			}
			var score rescoredRecord
			if err := json.Unmarshal(result.Bytes(), &score); err != nil {
				t.Fatal(err)
			}
			if score.Score <= 0 || score.Nodes == 0 || score.Nodes > s.Nodes {
				t.Fatalf("expected a positive White score within the node cap: %+v", score)
			}
		})
	}
}
