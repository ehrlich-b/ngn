//go:build ngn_diag_sfnet && !ngn_candidate

package engine

// Stockfish 17 NNUE format and arithmetic adapted from the Stockfish developers
// (see Stockfish AUTHORS), distributed under GPL-3.0-or-later. References below
// are relative to Stockfish's sf_17 src directory.

type sf17Frame struct {
	words []int16
	psqt  [2][sf17PSQT]int32
}

type sf17Pending struct {
	delta  ngnn1Delta
	pieces [13]uint64
	valid  bool
	slot   int
}

type sf17Cache struct {
	words  []int16
	psqt   [sf17PSQT]int32
	pieces [13]uint64
}

type sf17Worker struct {
	net     *sf17Network
	frames  []sf17Frame
	pending []sf17Pending
	cache   [2][sf17Squares]sf17Cache
}

func (n *sf17Network) newWorker() *sf17Worker { return &sf17Worker{net: n} }

func (n *sf17Network) context(king int, side Color) ngnn3Context {
	// nnue/features/half_ka_v2_hm.h:77-118: share the mirrored bucket,
	// canonicalize files to e..h, and flip ranks for the black perspective.
	if king >= sf17Squares {
		king = 0
	}
	if side == Black {
		king ^= 56
	}
	mirror := uint8(0)
	if king&7 < 4 {
		mirror = 7
	}
	return ngnn3Context{bucket: n.kingMap[king], mirror: mirror}
}

func sf17Feature(c ngnn3Context, relative int) uint16 {
	// nnue/features/half_ka_v2_hm.cpp:30-45; half_ka_v2_hm.h:41-64.
	// The engine's relative index groups 6 friendly then 6 enemy pieces.
	// Stockfish interleaves them and shares a plane for the two kings.
	piece, square := relative/sf17Squares, relative%sf17Squares
	plane := (piece%6)*2 + piece/6
	if piece%6 == 5 {
		plane = 10
	}
	return uint16(int(c.bucket)*sf17Rows + plane*sf17Squares + (square ^ int(c.mirror)))
}

func (w *sf17Worker) prepare(pos *Position, move Move) ngnn1Delta {
	// nnue/features/half_ka_v2_hm.cpp:55-68,84-86. Reuse the engine's
	// move geometry, including capture squares, castle rooks and promotions.
	d := ngnn1MoveDelta(move)
	for p, side := range [...]Color{White, Black} {
		context := w.net.context(int(bitScanForward(pos.Board.pieces[GetPiece(King, side)])), side)
		if move.MovingPiece() == GetPiece(King, side) {
			next := w.net.context(int(move.Destination()), side)
			if next != context {
				d.refreshMask |= 1 << p
				d.contexts[p] = next
			}
		}
		for i := 0; i < d.removes; i++ {
			d.remove[p][i] = sf17Feature(context, int(d.remove[p][i]))
		}
		for i := 0; i < d.adds; i++ {
			d.add[p][i] = sf17Feature(context, int(d.add[p][i]))
		}
	}
	return d
}

func (w *sf17Worker) reserve(depth int) {
	for depth >= len(w.frames) {
		w.frames = append(w.frames, sf17Frame{})
		w.pending = append(w.pending, sf17Pending{})
	}
}

func (w *sf17Worker) frame(slot int) *sf17Frame {
	frame := &w.frames[slot]
	if frame.words == nil {
		frame.words = make([]int16, 2*w.net.width)
	}
	return frame
}

func (w *sf17Worker) reset(pos *Position) {
	w.reserve(0)
	w.pending[0] = sf17Pending{valid: true}
	root := w.frame(0)
	for p, side := range [...]Color{White, Black} {
		context := w.net.context(int(bitScanForward(pos.Board.pieces[GetPiece(King, side)])), side)
		w.refresh(root, p, context, pos.Board.pieces)
	}
}

func (w *sf17Worker) push(depth int, delta ngnn1Delta, pos *Position) {
	w.reserve(depth)
	step := &w.pending[depth]
	*step = sf17Pending{delta: delta, slot: depth}
	if delta.refreshMask != 0 {
		step.pieces = pos.Board.pieces
	}
}

func (w *sf17Worker) materialize(depth int) *sf17Frame {
	start := depth
	for !w.pending[start].valid {
		start--
	}
	src := w.frame(w.pending[start].slot)
	for ply := start + 1; ply <= depth; ply++ {
		step := &w.pending[ply]
		if step.delta.adds == 0 { // a null move shares an immutable parent
			step.slot = w.pending[ply-1].slot
		} else {
			dst := w.frame(ply)
			for p := range dst.psqt {
				if step.delta.refreshMask&(1<<p) != 0 {
					w.refresh(dst, p, step.delta.contexts[p], step.pieces)
					continue
				}
				words := w.perspective(dst, p)
				copy(words, w.perspective(src, p))
				dst.psqt[p] = src.psqt[p]
				for i := 0; i < step.delta.removes; i++ {
					w.update(words, &dst.psqt[p], step.delta.remove[p][i], false)
				}
				for i := 0; i < step.delta.adds; i++ {
					w.update(words, &dst.psqt[p], step.delta.add[p][i], true)
				}
			}
			src = dst
		}
		step.valid = true
	}
	return src
}

func (w *sf17Worker) perspective(f *sf17Frame, p int) []int16 {
	h := w.net.width
	return f.words[p*h : (p+1)*h]
}

func (w *sf17Worker) refresh(dst *sf17Frame, p int, context ngnn3Context, pieces [13]uint64) {
	// nnue/nnue_feature_transformer.h:704-852 and nnue/nnue_accumulator.h:35-90:
	// cached boards are independent of the search stack. Replay only differences.
	index := int(context.bucket) * 2
	if context.mirror != 0 {
		index++
	}
	entry := &w.cache[p][index]
	if entry.words == nil {
		entry.words = append([]int16(nil), w.net.bias...)
	}
	side := [...]Color{White, Black}[p]
	for piece := WhitePawn; piece <= BlackKing; piece++ {
		before, after := entry.pieces[piece], pieces[piece]
		for remove := before &^ after; remove != 0; remove &= remove - 1 {
			index := sf17Feature(context, ngnn1Feature(piece, Square(bitScanForward(remove)), side))
			w.update(entry.words, &entry.psqt, index, false)
		}
		for add := after &^ before; add != 0; add &= add - 1 {
			index := sf17Feature(context, ngnn1Feature(piece, Square(bitScanForward(add)), side))
			w.update(entry.words, &entry.psqt, index, true)
		}
	}
	entry.pieces = pieces
	copy(w.perspective(dst, p), entry.words)
	dst.psqt[p] = entry.psqt
}

func (w *sf17Worker) update(words []int16, psqt *[sf17PSQT]int32, index uint16, add bool) {
	// nnue/nnue_accumulator.h:31-40 and nnue/nnue_feature_transformer.h:466-505:
	// modular signed 16-bit feature lanes and signed 32-bit PSQT lanes.
	h := w.net.width
	start := int(index) * h
	row := w.net.weight[start : start+h]
	if add {
		if h%16 == 0 {
			ngnn16AddRow(words, row)
		} else {
			for i, value := range row {
				words[i] += value
			}
		}
		for b, value := range w.net.psqt[index] {
			psqt[b] += value
		}
	} else {
		if h%16 == 0 {
			ngnn16SubRow(words, row)
		} else {
			for i, value := range row {
				words[i] -= value
			}
		}
		for b, value := range w.net.psqt[index] {
			psqt[b] -= value
		}
	}
}

func (w *sf17Worker) raw(depth int, pos *Position) (int32, int32) {
	frame := w.materialize(depth)
	us, them := 0, 1
	if pos.Side == Black {
		us, them = 1, 0
	}
	// nnue/network.cpp:229-232, nnue/nnue_feature_transformer.h:325-340.
	pieces := PopCount(pos.Board.occupiedByColor[White] | pos.Board.occupiedByColor[Black])
	bucket := min(sf17PSQT-1, max(0, (pieces-1)/4))
	psqt := (frame.psqt[us][bucket] - frame.psqt[them][bucket]) / 2
	stack := &w.net.stacks[bucket]
	first := stack.firstBias
	half := w.net.width / 2
	for order, side := range [...]int{us, them} {
		words := w.perspective(frame, side)
		for j, a := range words[:half] {
			// nnue/nnue_feature_transformer.h:432-439: two clipped
			// halves multiplied within each perspective.
			x := int32(min(sf17ClipInput, max(0, a))) *
				int32(min(sf17ClipInput, max(0, words[j+half]))) / sf17PairDivisor
			if x != 0 {
				start := (order*half + j) * len(first)
				col := stack.firstWeight[start : start+len(first)]
				for i := range first {
					first[i] += x * int32(col[i])
				}
			}
		}
	}
	// nnue/nnue_architecture.h:116-129: square lanes followed by linear
	// lanes, then FC1+CReLU, FC2, and the extra FC0 lane as a skip.
	var combined [2 * sf17L2]int32
	for i, a := range first[:sf17L2] {
		// nnue/layers/sqr_clipped_relu.h:65-96; clipped_relu.h:157.
		combined[i] = int32(min(sf17ClipOutput, int64(a)*int64(a)>>(2*sf17WeightBits+7)))
		combined[i+sf17L2] = sf17CReLU(a)
	}
	last := stack.lastBias
	for j, bias := range stack.secondBias {
		for i, a := range combined {
			bias += a * int32(stack.second[j][i])
		}
		last += sf17CReLU(bias) * int32(stack.last[j])
	}
	return psqt, last + first[sf17L2]*(sf17SkipScale*sf17OutputDivisor)/(sf17ClipOutput*(1<<sf17WeightBits))
}

func sf17CReLU(x int32) int32 { return min(sf17ClipOutput, max(0, x>>sf17WeightBits)) }

func (w *sf17Worker) evaluate(depth int, pos *Position, scale float64, post bool) int {
	psqt, positional := w.raw(depth, pos)
	raw := float64(int64(psqt)+int64(positional)) / sf17OutputDivisor
	if post {
		raw = float64(sf17Post(pos, int(psqt/sf17OutputDivisor), int(positional/sf17OutputDivisor)))
	}
	return int(min(ngnn1ScoreLimit, max(-ngnn1ScoreLimit, raw*scale)))
}

func sf17Post(pos *Position, psqt, positional int) int {
	// evaluate.cpp:68-93: big-net blend and complexity, material,
	// hash grain, rule-50 damping and tablebase guard, with optimism zero.
	nnue := (125*psqt + 131*positional) / 128
	nnue -= nnue * max(psqt-positional, positional-psqt) / 17864
	// evaluate.cpp:83 and types.h:161-165; count both colors.
	material := 0
	for i, value := range [...]int{532, 781, 825, 1276, 2538} {
		material += value * PopCount(pos.Board.pieces[GetPiece(PieceType(i+1), White)]|
			pos.Board.pieces[GetPiece(PieceType(i+1), Black)])
	}
	v := nnue * (73921 + material) / 74715
	v = (v/16)*16 - 1 + sf17Grain(pos)
	v -= v * int(pos.HalfMoveClock) / 212
	// types.h:109,150-156.
	const limit = 32000 - 2*246 - 2
	return min(limit, max(-limit, v))
}

type sf17KeyTable struct {
	pieces [13][sf17Squares]uint8
	ep     [8]uint8
	castle [16]uint8
	side   uint8
}

var sf17Keys = makeSF17Keys()

func makeSF17Keys() sf17KeyTable {
	// position.cpp:115-130 and types.h:172-182, misc.h:158-177.
	// Only bit 1 is needed by the evaluation grain.
	state := uint64(1070372)
	draw := func() uint8 {
		state ^= state >> 12
		state ^= state << 25
		state ^= state >> 27
		return uint8(state*2685821657736338717) & 2
	}
	var table sf17KeyTable
	for piece := WhitePawn; piece <= BlackKing; piece++ {
		for sq := range table.pieces[piece] {
			table.pieces[piece][sq] = draw()
		}
	}
	for file := range table.ep {
		table.ep[file] = draw()
	}
	for rights := range table.castle {
		table.castle[rights] = draw()
	}
	table.side = draw()
	return table
}

func sf17Grain(pos *Position) int {
	// position.cpp:258-279,338-363; position.h:289-294; types.h:343-345.
	key := sf17Keys.castle[pos.Tag&CASTLING_FLAG]
	for square, piece := range pos.Board.mailbox {
		if validPiece(piece) {
			key ^= sf17Keys.pieces[piece][square]
		}
	}
	if pos.Side == Black {
		key ^= sf17Keys.side
	}
	if pos.EnPassant != NoSquare && canCaptureEnPassant(pos) {
		// The target and the double push origin must both be empty.
		direction := 8
		rank := 5
		if pos.Side == Black {
			direction, rank = -8, 2
		}
		sq := int(pos.EnPassant)
		if sq/8 == rank && pos.Board.mailbox[sq] == NoPiece && pos.Board.mailbox[sq+direction] == NoPiece &&
			pos.Board.mailbox[sq-direction] == GetPiece(Pawn, pos.Side.Other()) {
			key ^= sf17Keys.ep[sq%8]
		}
	}
	if clock := int(pos.HalfMoveClock); clock >= 14 {
		key ^= uint8(uint64((clock-14)/8)*6364136223846793005+1442695040888963407) & 2
	}
	return int(key)
}
