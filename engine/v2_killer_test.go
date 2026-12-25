package engine

import (
	"io"
	"slices"
	"testing"
)

func TestV2QuietPickerKillerBonus(t *testing.T) {
	pos, err := ParseFEN("7k/8/8/8/8/8/8/K7 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	state := new(v2State)
	var moves []Move
	history := []int16{1000, 6500, 10000}
	for i, name := range []string{"a1a2", "a1b1", "a1b2"} {
		move, err := ParseAlgebraicMove(name, pos)
		if err != nil {
			t.Fatal(err)
		}
		moves = append(moves, move)
		state.hist.main[pos.Turn()][move.Source()][move.Destination()][0] = history[i]
	}
	control := []Move{moves[2], moves[1], moves[0]}
	for _, arm := range []struct {
		name                     string
		killer, counter, futSkip int
		want                     []Move
	}{
		{"legacy", 1 << 20, 1 << 19, 0, []Move{moves[0], moves[2], moves[1]}},
		{"K0", 0, 0, 0, control},
		{"K1", 8000, 4000, 0, []Move{moves[2], moves[0], moves[1]}},
		{"K2", 4000, 0, 0, control},
		{"KF", 1 << 20, 1 << 19, 1, []Move{moves[0], moves[2], moves[1]}},
	} {
		t.Run(arm.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2KillerBonus, arm.killer)
			setSearchOptionForTest(t, &v2CounterBonus, arm.counter)
			setSearchOptionForTest(t, &v2KillerFutSkip, arm.futSkip)
			for _, probe := range []struct {
				killer Move
				want   []Move
			}{{moves[0], arm.want}, {EmptyMove, control}} {
				var picker v2Picker
				state.pickerInit(&picker, &v2Frame{killerStore: probe.killer}, EmptyMove)
				var got []Move
				for move := state.next(&picker, pos, 0, false, nil, 0, s2LMPSkips); move != EmptyMove; move = state.next(&picker, pos, 0, false, nil, 0, s2LMPSkips) {
					got = append(got, move)
				}
				if !slices.Equal(got, probe.want) {
					t.Fatalf("killer %v: got %v, want %v", probe.killer, got, probe.want)
				}
				t.Logf("killer %v: %v", probe.killer, got)
			}
		})
	}
}

func TestV2KillerBonusClampsUCI(t *testing.T) {
	setSearchOptionForTest(t, &v2KillerBonus, 0)
	uci := NewUCIEngine()
	uci.handleCommand("setoption name V2_KillerBonus value 1048577", io.Discard)
	if v2KillerBonus != 1048576 {
		t.Fatalf("V2_KillerBonus = %d, want clamped value 1048576", v2KillerBonus)
	}
	t.Logf("V2_KillerBonus 1048577 clamped to %d", v2KillerBonus)
}

func TestV2KillerAndCounterBonusDefaults(t *testing.T) {
	for _, name := range []string{"V2_KillerBonus", "V2_CounterBonus"} {
		index := slices.IndexFunc(TunableSearchParams, func(param TunableParam) bool {
			return param.Name == name
		})
		if index < 0 {
			t.Errorf("missing tunable %s", name)
			continue
		}
		param := TunableSearchParams[index]
		if *param.Ptr != 0 || param.Def != 0 {
			t.Errorf("%s runtime = %d, registered default = %d, want both 0", name, *param.Ptr, param.Def)
		}
	}
}
