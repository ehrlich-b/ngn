//go:build ngn_evalcheck

package engine

import (
	"bytes"
	"strings"
	"testing"
)

func TestT50416EvalCheck(t *testing.T) {
	n, err := ReadNGNN1(bytes.NewReader(t50416TestFile()))
	if err != nil {
		t.Fatal(err)
	}
	for _, force := range []bool{false, true} {
		e := v4Worker(t, n, force)
		info := &SearchInfo{evaluator: e}
		var out bytes.Buffer
		info.rootSearch.startV2EvalCheck(&out)
		state := new(v2State)
		pos, err := ParseFEN(signedBoard + " w - - 0 1")
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Reset(pos); err != nil {
			t.Fatal(err)
		}
		state.checkedStaticEval(pos, info)
		if force {
			e.nnue.frames[0].values[0]++
		} else {
			e.nnue.frames[0].compact[0]++
		}
		info.checkV2Eval(state, pos, e.searchStaticEval(pos))
		info.rootSearch.reportV2EvalCheck(&out)
		if !strings.Contains(out.String(), "root=2/1") {
			t.Fatal(out.String())
		}
	}
}
