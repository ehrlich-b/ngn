package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/ehrlich-b/ngn/engine"
	"github.com/ehrlich-b/ngn/internal/datagen"
	"github.com/ehrlich-b/ngn/internal/ngnp"
)

type rescoredRecord struct {
	Score int    `json:"white_score"`
	Mate  bool   `json:"mate"`
	Nodes uint64 `json:"nodes"`
}

func rescore(input io.Reader, output io.Writer, s datagen.Settings) error {
	var network *engine.NGNN1Network
	if s.NetPath != "" {
		file, err := os.Open(s.NetPath)
		if err != nil {
			return fmt.Errorf("load -net: %w", err)
		}
		defer file.Close()
		network, err = engine.ReadNGNN1(file)
		if err != nil {
			return fmt.Errorf("load -net: %w", err)
		}
	}
	searcher, err := engine.NewSearchEngineWithHash(s.HashMB)
	if err != nil {
		return err
	}
	if network == nil {
		err = searcher.SelectHCEEvaluator()
	} else {
		err = searcher.SelectNGNN1Evaluator(network)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	return ngnp.Iterate(input, func(record ngnp.Record) error {
		pos, err := record.Position()
		if err != nil {
			return err
		}
		searcher.NewGame()
		searcher.SetMaxNodes(s.Nodes)
		info := searcher.Search(pos, engine.MaximumDepth)
		if info.Nodes > s.Nodes || info.EffectiveThreads != 1 ||
			info.BestScore <= -engine.INFINITY || info.BestScore >= engine.INFINITY ||
			(info.BestMove == engine.EmptyMove && len(engine.GenerateLegalMoves(pos)) != 0) {
			return fmt.Errorf("invalid rescore: score=%d nodes=%d cap=%d threads=%d", info.BestScore, info.Nodes, s.Nodes, info.EffectiveThreads)
		}
		score := info.BestScore
		if pos.Turn() == engine.Black {
			score = -score
		}
		return encoder.Encode(rescoredRecord{Score: score, Mate: score >= engine.MATE_IN_MAX || score <= -engine.MATE_IN_MAX, Nodes: info.Nodes})
	})
}
